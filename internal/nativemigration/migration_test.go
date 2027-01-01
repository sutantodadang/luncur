package nativemigration

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/render"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
	ktesting "k8s.io/client-go/testing"
)

func fixture(t *testing.T) (Request, *appsv1.Deployment, *corev1.Service, *autoscalingv2.HorizontalPodAutoscaler, *corev1.Secret) {
	t.Helper()
	req := Request{SourceNamespace: "luncur-source", TargetNamespace: "native-target", Name: "web"}
	in := render.Input{AppName: req.Name, Namespace: req.SourceNamespace, Image: "registry.example.com/web@sha256:" + strings.Repeat("a", 64), Host: "web.example.com", Port: 8080, Replicas: 2, CPUMilli: 100, MemoryMB: 128, HealthPath: "/health", PreStopSleep: 5, Spread: true, Security: "restricted", PriorityClass: render.PriorityClassApp, AutoMin: 2, AutoMax: 5, AutoCPU: 60}
	result, err := render.Render(in, map[string]string{"TOKEN": "DO-NOT-LOG-SECRET"})
	if err != nil {
		t.Fatal(err)
	}
	d, svc, hpa, secret := &appsv1.Deployment{}, &corev1.Service{}, &autoscalingv2.HorizontalPodAutoscaler{}, &corev1.Secret{}
	for _, o := range result.Objects {
		var obj any
		switch o.Kind {
		case "Deployment":
			obj = d
		case "Service":
			obj = svc
		case "HorizontalPodAutoscaler":
			obj = hpa
		case "Secret":
			obj = secret
		default:
			continue
		}
		if err = json.Unmarshal(o.JSON, obj); err != nil {
			t.Fatal(err)
		}
	}
	d.UID, d.Generation, d.ResourceVersion = "deployment-1", 1, "10"
	d.Spec.Replicas = &in.Replicas
	svc.UID, svc.ResourceVersion = "svc-1", "11"
	hpa.UID, hpa.Generation, hpa.ResourceVersion = "hpa-1", 1, "12"
	secret.UID, secret.ResourceVersion = "secret-1", "13"
	secret.Data = map[string][]byte{"TOKEN": []byte("DO-NOT-LOG-SECRET")}
	secret.StringData = nil
	// Typical Kubernetes defaults, not all present in the raw legacy renderer.
	d.Spec.Template.Spec.RestartPolicy = corev1.RestartPolicyAlways
	d.Spec.Template.Spec.DNSPolicy = corev1.DNSClusterFirst
	d.Spec.Template.Spec.SchedulerName = corev1.DefaultSchedulerName
	links := true
	d.Spec.Template.Spec.EnableServiceLinks = &links
	d.Spec.Template.Spec.Containers[0].TerminationMessagePath = "/dev/termination-log"
	d.Spec.Template.Spec.Containers[0].TerminationMessagePolicy = corev1.TerminationMessageReadFile
	return req, d, svc, hpa, secret
}

func TestMigrationTranslateLegacy(t *testing.T) {
	req, d, svc, hpa, _ := fixture(t)
	p := translate(req, d, svc, hpa)
	if len(p.Blockers) != 0 {
		t.Fatalf("blockers: %v", p.Blockers)
	}
	s := p.Desired
	if s.Port != 8080 || s.ServicePort != 80 || s.HealthPath != "/health" || s.PreStopSleep != 5 || !s.Spread || s.Scaling == nil || s.Scaling.MaxReplicas != 5 || len(s.SecretRefs) != 1 || *s.Replicas != 2 {
		t.Fatalf("translation: %+v", s)
	}
	t.Run("rollout restart annotation allowed", func(t *testing.T) {
		copy := d.DeepCopy()
		copy.Spec.Template.Annotations = map[string]string{"luncur.dev/deploy": "abc", "kubectl.kubernetes.io/restartedAt": "2027-01-01T00:00:00Z"}
		p := translate(req, copy, svc, hpa)
		if len(p.Blockers) != 0 {
			t.Fatalf("restart annotation blocked migration: %v", p.Blockers)
		}
		copy.Spec.Template.Annotations["example.com/custom"] = "x"
		if p = translate(req, copy, svc, hpa); len(p.Blockers) == 0 {
			t.Fatal("custom pod annotation accepted")
		}
	})
	for _, tc := range []struct {
		name   string
		change func(*appsv1.Deployment)
	}{
		{"inline secret", func(d *appsv1.Deployment) {
			d.Spec.Template.Spec.Containers[0].Env = []corev1.EnvVar{{Name: "TOKEN", Value: "DO-NOT-LOG-SECRET"}}
		}},
		{"volume", func(d *appsv1.Deployment) { d.Spec.Template.Spec.Volumes = []corev1.Volume{{Name: "db"}} }},
		{"sidecar", func(d *appsv1.Deployment) {
			d.Spec.Template.Spec.Containers = append(d.Spec.Template.Spec.Containers, corev1.Container{Name: "sidecar"})
		}},
		{"custom probe", func(d *appsv1.Deployment) { d.Spec.Template.Spec.Containers[0].ReadinessProbe.TimeoutSeconds = 17 }},
		{"mutable tag", func(d *appsv1.Deployment) {
			d.Spec.Template.Spec.Containers[0].Image = "registry.example.com/web:latest"
		}},
		{"privileged", func(d *appsv1.Deployment) {
			v := true
			d.Spec.Template.Spec.Containers[0].SecurityContext.Privileged = &v
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := d.DeepCopy()
			tc.change(copy)
			p := translate(req, copy, svc, hpa)
			if len(p.Blockers) == 0 {
				t.Fatal("unsupported config accepted")
			}
			raw, _ := json.Marshal(p)
			if strings.Contains(string(raw), "DO-NOT-LOG-SECRET") {
				t.Fatal("secret leaked")
			}
		})
	}
}

func fakeService(t *testing.T) (Service, Request, *kubefake.Clientset, *fake.FakeDynamicClient) {
	t.Helper()
	req, d, svc, hpa, secret := fixture(t)
	targetSecret := secret.DeepCopy()
	targetSecret.Namespace, targetSecret.UID, targetSecret.ResourceVersion = req.TargetNamespace, "secret-2", "14"
	kube := kubefake.NewSimpleClientset(d, svc, hpa, secret, targetSecret,
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: req.SourceNamespace, UID: "ns-source"}},
		&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: req.TargetNamespace, UID: "ns-target", Labels: map[string]string{"pod-security.kubernetes.io/enforce": "restricted"}}})
	dyn := fake.NewSimpleDynamicClient(runtime.NewScheme())
	// Fake doesn't emulate API-server UID/generation/defaulting. Supply
	// persisted identity and assert dry-run is not sent to the tracker.
	dyn.PrependReactor("create", "applications", func(action ktesting.Action) (bool, runtime.Object, error) {
		a := action.(ktesting.CreateActionImpl)
		obj := a.GetObject().(*unstructured.Unstructured)
		obj.SetUID("native-app-uid")
		obj.SetGeneration(1)
		obj.SetResourceVersion("20")
		if len(a.GetCreateOptions().DryRun) > 0 {
			return true, obj, nil
		}
		return false, nil, nil
	})
	return Service{Kube: kube, Dynamic: dyn}, req, kube, dyn
}

func TestMigrationPlanApplyRollback(t *testing.T) {
	s, req, kube, dyn := fakeService(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, req)
	if err != nil || len(p.Blockers) != 0 {
		t.Fatalf("plan: %v %+v", err, p.Blockers)
	}
	raw, _ := json.Marshal(p)
	if strings.Contains(string(raw), "DO-NOT-LOG-SECRET") {
		t.Fatal("secret leaked")
	}
	for _, a := range kube.Actions() {
		if a.GetVerb() != "get" && a.GetVerb() != "list" {
			t.Fatalf("plan mutated source: %+v", a)
		}
	}
	if _, err = s.Apply(ctx, req, strings.Repeat("b", 64), false); err == nil {
		t.Fatal("stale review accepted")
	}
	if _, err = s.Apply(ctx, req, p.ID, true); err != nil {
		t.Fatal(err)
	}
	r := dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace)
	if _, err = r.Get(ctx, req.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("dry-run persisted object")
	}
	st, err := s.Apply(ctx, req, p.ID, false)
	if err != nil || !st.Staged || st.Replicas != 0 {
		t.Fatalf("apply: %+v %v", st, err)
	}
	app, err := r.Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, found, _ := unstructured.NestedFieldNoCopy(app.Object, "spec", "scaling"); found {
		t.Fatal("staged HPA would run pods")
	}
	if _, found, _ := unstructured.NestedFieldNoCopy(app.Object, "spec", "route"); found {
		t.Fatal("staged route would change traffic")
	}
	if _, err = s.Apply(ctx, req, p.ID, false); err == nil {
		t.Fatal("existing Application overwritten")
	}
	if err = s.Rollback(ctx, req.TargetNamespace, req.Name, "wrong"); err == nil {
		t.Fatal("wrong UID accepted")
	}
	if err = s.Rollback(ctx, req.TargetNamespace, req.Name, st.UID); err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, a := range dyn.Actions() {
		if a.GetVerb() == "delete" {
			d := a.(ktesting.DeleteAction).GetDeleteOptions()
			if a.GetNamespace() != req.TargetNamespace || d.Preconditions == nil || *d.Preconditions.UID != types.UID(st.UID) || *d.Preconditions.ResourceVersion != "20" {
				t.Fatalf("unsafe delete: %+v", a)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("no rollback delete")
	}
	for _, a := range kube.Actions() {
		if a.GetVerb() != "get" && a.GetVerb() != "list" {
			t.Fatalf("source/config mutated: %+v", a)
		}
	}
}

func TestMigrationConfigurationDriftAndEditedRollback(t *testing.T) {
	s, req, kube, dyn := fakeService(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, req)
	if err != nil || len(p.Blockers) > 0 {
		t.Fatalf("plan: %v %+v", err, p.Blockers)
	}
	secretName := p.Desired.SecretRefs[0]
	sec, err := kube.CoreV1().Secrets(req.TargetNamespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sec.Data["TOKEN"] = []byte("NEW-SECRET")
	sec.ResourceVersion = "15"
	if _, err = kube.CoreV1().Secrets(req.TargetNamespace).Update(ctx, sec, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	p2, err := s.Plan(ctx, req)
	if err != nil || len(p2.Blockers) == 0 || p2.ID == p.ID {
		t.Fatalf("drift not detected: %v %+v", err, p2)
	}
	if _, err = s.Apply(ctx, req, p.ID, false); err == nil {
		t.Fatal("changed credentials accepted")
	}
	sec.Data["TOKEN"] = []byte("DO-NOT-LOG-SECRET")
	sec.ResourceVersion = "16"
	if _, err = kube.CoreV1().Secrets(req.TargetNamespace).Update(ctx, sec, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	p, err = s.Plan(ctx, req)
	if err != nil || len(p.Blockers) > 0 {
		t.Fatalf("plan: %v %+v", err, p.Blockers)
	}
	st, err := s.Apply(ctx, req, p.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	r := dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace)
	a, err := r.Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_ = unstructured.SetNestedField(a.Object, int64(1), "spec", "replicas")
	a.SetGeneration(2)
	if _, err = r.Update(ctx, a, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = s.Rollback(ctx, req.TargetNamespace, req.Name, st.UID); err == nil {
		t.Fatal("active Application deleted")
	}
}

func TestMigrationActivationGuards(t *testing.T) {
	s, req, kube, dyn := fakeService(t)
	ctx := context.Background()
	p, err := s.Plan(ctx, req)
	if err != nil || len(p.Blockers) > 0 {
		t.Fatalf("plan: %v %v", err, p.Blockers)
	}
	st, err := s.Apply(ctx, req, p.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Activate(ctx, p, st.UID, true, false); err == nil {
		t.Fatal("activation accepted live legacy workload")
	}
	dep, err := kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	zero := int32(0)
	dep.Spec.Replicas = &zero
	dep.Generation++
	if _, err = kube.AppsV1().Deployments(req.SourceNamespace).Update(ctx, dep, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = kube.AutoscalingV2().HorizontalPodAutoscalers(req.SourceNamespace).Delete(ctx, req.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "legacy-pod", Namespace: req.SourceNamespace, Labels: map[string]string{"app.kubernetes.io/name": req.Name}}}
	if _, err = kube.CoreV1().Pods(req.SourceNamespace).Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Activate(ctx, p, st.UID, true, false); err == nil {
		t.Fatal("activation accepted while legacy Pod exists")
	}
	if err = kube.CoreV1().Pods(req.SourceNamespace).Delete(ctx, pod.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	tampered := p
	tampered.Desired.Image = "registry.example.com/evil@sha256:" + strings.Repeat("b", 64)
	if _, err = s.Activate(ctx, tampered, st.UID, true, false); err == nil {
		t.Fatal("tampered plan accepted")
	}
	// The fake patch tracker doesn't honor dry-run. Simulate an API server
	// response without ever mutating the tracker on the first PATCH.
	var preflight bool
	dyn.PrependReactor("patch", "applications", func(action ktesting.Action) (bool, runtime.Object, error) {
		a := action.(ktesting.PatchActionImpl)
		if len(a.GetPatchOptions().DryRun) == 0 {
			return false, nil, nil
		}
		preflight = true
		live, e := dyn.Tracker().Get(native.ApplicationGVR, req.TargetNamespace, req.Name)
		if e != nil {
			return true, nil, e
		}
		obj := live.(*unstructured.Unstructured).DeepCopy()
		var operations []struct {
			Path  string
			Value json.RawMessage
		}
		if e = json.Unmarshal(a.GetPatch(), &operations); e != nil {
			return true, nil, e
		}
		for _, op := range operations {
			if op.Path == "/spec" {
				var spec map[string]any
				if e = json.Unmarshal(op.Value, &spec); e != nil {
					return true, nil, e
				}
				// Fake decoding via unstructured JSON normalizes ints like API server.
				raw, _ := json.Marshal(map[string]any{"apiVersion": native.APIVersion, "kind": native.Kind, "spec": spec})
				tmp := &unstructured.Unstructured{}
				if e = tmp.UnmarshalJSON(raw); e != nil {
					return true, nil, e
				}
				obj.Object["spec"] = tmp.Object["spec"]
			}
		}
		an := obj.GetAnnotations()
		an["luncur.dev/migration-staged"] = "false"
		obj.SetAnnotations(an)
		obj.SetGeneration(2)
		return true, obj, nil
	})
	proposed, err := s.Activate(ctx, p, st.UID, true, false)
	if err != nil || proposed.Replicas != 2 || proposed.Staged || !preflight {
		t.Fatalf("preflight: %+v %v", proposed, err)
	}
	if after, err := s.Status(ctx, req.TargetNamespace, req.Name); err != nil || !after.Staged {
		t.Fatalf("dry-run persisted: %+v %v", after, err)
	}
}

func TestMigrationRestoredPVC(t *testing.T) {
	s, req, kube, _ := fakeService(t)
	ctx := context.Background()
	d, err := kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	one := int32(1)
	d.Spec.Replicas = &one
	d.Spec.Strategy = appsv1.DeploymentStrategy{Type: appsv1.RecreateDeploymentStrategyType}
	d.Spec.Template.Spec.Volumes = []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "web-data"}}}}
	d.Spec.Template.Spec.Containers[0].VolumeMounts = []corev1.VolumeMount{{Name: "data", MountPath: "/data"}}
	if _, err = kube.AppsV1().Deployments(req.SourceNamespace).Update(ctx, d, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = kube.AutoscalingV2().HorizontalPodAutoscalers(req.SourceNamespace).Delete(ctx, req.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	old := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Name: "web-data", Namespace: req.SourceNamespace, UID: "old-pvc", ResourceVersion: "4"}, Spec: corev1.PersistentVolumeClaimSpec{VolumeName: "old-pv", AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}}}, Status: corev1.PersistentVolumeClaimStatus{Phase: corev1.ClaimBound, Capacity: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}}}
	target := old.DeepCopy()
	target.Namespace, target.UID, target.Spec.VolumeName = req.TargetNamespace, "target-pvc", "target-pv"
	for _, pvc := range []*corev1.PersistentVolumeClaim{old, target} {
		if _, err = kube.CoreV1().PersistentVolumeClaims(pvc.Namespace).Create(ctx, pvc, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	p, err := s.Plan(ctx, req)
	if err != nil || len(p.Blockers) == 0 {
		t.Fatal("volume plan accepted without explicit attestation")
	}
	req.RestoredVolumes = true
	p, err = s.Plan(ctx, req)
	if err != nil || len(p.Blockers) > 0 || len(p.VolumeClaims) != 1 || len(p.Desired.VolumeMounts) != 1 {
		t.Fatalf("PVC plan: %v %+v", err, p)
	}
	target.Status.Capacity[corev1.ResourceStorage] = resource.MustParse("512Mi")
	target.ResourceVersion = "5"
	if _, err = kube.CoreV1().PersistentVolumeClaims(req.TargetNamespace).Update(ctx, target, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	bad, err := s.Plan(ctx, req)
	if err != nil || len(bad.Blockers) == 0 {
		t.Fatal("undersized restore accepted")
	}
	target.Status.Capacity[corev1.ResourceStorage] = resource.MustParse("2Gi")
	target.ResourceVersion = "6"
	if _, err = kube.CoreV1().PersistentVolumeClaims(req.TargetNamespace).Update(ctx, target, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	p, err = s.Plan(ctx, req)
	if err != nil || len(p.Blockers) > 0 {
		t.Fatalf("PVC plan: %v %+v", err, p.Blockers)
	}
	st, err := s.Apply(ctx, req, p.ID, false)
	if err != nil || !st.Staged {
		t.Fatalf("stage: %v %+v", err, st)
	}
	if _, err = s.Activate(ctx, p, st.UID, true, false); err == nil || !strings.Contains(err.Error(), "verify final PVC") {
		t.Fatalf("missing final restore confirmation: %v", err)
	}
	if err = s.Rollback(ctx, req.TargetNamespace, req.Name, st.UID); err != nil {
		t.Fatal(err)
	}
	if _, err = kube.CoreV1().PersistentVolumeClaims(req.TargetNamespace).Get(ctx, target.Name, metav1.GetOptions{}); err != nil {
		t.Fatal("target PVC deleted")
	}
	if _, err = kube.CoreV1().PersistentVolumeClaims(req.SourceNamespace).Get(ctx, old.Name, metav1.GetOptions{}); err != nil {
		t.Fatal("source PVC deleted")
	}
}

func TestMigrationScheduledWorkload(t *testing.T) {
	req := Request{SourceNamespace: "legacy-cron", TargetNamespace: "native-cron", Name: "report", WorkloadKind: "cron"}
	raw, err := render.Render(render.Input{AppName: req.Name, Namespace: req.SourceNamespace, Image: "registry.invalid/report@sha256:" + strings.Repeat("a", 64), Kind: "cron", Schedule: "0 8 * * *", CPUMilli: 100, MemoryMB: 128, Security: "restricted", PriorityClass: render.PriorityClassBatch}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cj := &batchv1.CronJob{}
	for _, obj := range raw.Objects {
		if obj.Kind == "CronJob" {
			if err = json.Unmarshal(obj.JSON, cj); err != nil {
				t.Fatal(err)
			}
		}
	}
	cj.UID, cj.ResourceVersion, cj.Generation = "legacy-cron-uid", "5", 1
	p := translateCron(req, cj)
	if len(p.Blockers) > 0 || p.Desired.Cron == nil || p.Desired.Cron.Schedule != "0 8 * * *" || p.Desired.Cron.Suspended {
		t.Fatalf("cron plan: %+v", p)
	}
	kube := kubefake.NewSimpleClientset(cj, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: req.SourceNamespace, UID: "source-cron-ns"}}, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: req.TargetNamespace, UID: "target-cron-ns", Labels: map[string]string{"pod-security.kubernetes.io/enforce": "restricted"}}})
	dyn := fake.NewSimpleDynamicClient(runtime.NewScheme())
	dyn.PrependReactor("create", "applications", func(action ktesting.Action) (bool, runtime.Object, error) {
		a := action.(ktesting.CreateActionImpl)
		obj := a.GetObject().(*unstructured.Unstructured)
		obj.SetUID("cron-app")
		obj.SetGeneration(1)
		obj.SetResourceVersion("8")
		if len(a.GetCreateOptions().DryRun) > 0 {
			return true, obj, nil
		}
		return false, nil, nil
	})
	s := Service{Kube: kube, Dynamic: dyn}
	ctx := context.Background()
	p, err = s.Plan(ctx, req)
	if err != nil || len(p.Blockers) > 0 {
		t.Fatalf("plan: %v %v", err, p.Blockers)
	}
	st, err := s.Apply(ctx, req, p.ID, false)
	if err != nil || !st.Staged || !st.Scheduled || !st.ScheduleSuspended {
		t.Fatalf("cron stage: %+v %v", st, err)
	}
	if _, err = s.Activate(ctx, p, st.UID, true, false); err == nil || !strings.Contains(err.Error(), "suspend source CronJob") {
		t.Fatalf("live schedule could activate: %v", err)
	}
	suspend := true
	cj.Spec.Suspend = &suspend
	cj.Generation++
	if _, err = kube.BatchV1().CronJobs(req.SourceNamespace).Update(ctx, cj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "report-manual", Namespace: req.SourceNamespace, Labels: map[string]string{"app.kubernetes.io/name": req.Name}}}
	if _, err = kube.BatchV1().Jobs(req.SourceNamespace).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Activate(ctx, p, st.UID, true, false); err == nil || !strings.Contains(err.Error(), "Job still active") {
		t.Fatalf("active manual Job accepted: %v", err)
	}
	if err = s.Rollback(ctx, req.TargetNamespace, req.Name, st.UID); err != nil {
		t.Fatal(err)
	}
	if _, err = kube.BatchV1().CronJobs(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{}); err != nil {
		t.Fatal("legacy CronJob removed")
	}
}

func TestMigrationReleaseSelection(t *testing.T) {
	s, req, kube, dyn := fakeService(t)
	ctx := context.Background()
	req.ReleaseName = "reviewed-source"
	r := dyn.Resource(native.ReleaseGVR).Namespace(req.TargetNamespace)
	if p, err := s.Plan(ctx, req); err != nil || len(p.Blockers) == 0 {
		t.Fatalf("missing Release accepted: %v %v", p.Blockers, err)
	}
	dep, err := kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	image := dep.Spec.Template.Spec.Containers[0].Image
	release := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.ReleaseKind,
		"metadata": map[string]any{"name": req.ReleaseName, "namespace": req.TargetNamespace, "uid": "release-first"},
		"spec":     map[string]any{"image": "registry.example.com/web@sha256:" + strings.Repeat("b", 64)},
	}}
	if _, err = r.Create(ctx, release, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if p, err := s.Plan(ctx, req); err != nil || len(p.Blockers) == 0 {
		t.Fatalf("mismatched digest accepted: %v %v", p.Blockers, err)
	}
	// Replace the fixture via delete/create rather than mutating an immutable Release.
	replace := func(uid string) {
		t.Helper()
		if err := r.Delete(ctx, req.ReleaseName, metav1.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		release.SetUID(types.UID(uid))
		if err := unstructured.SetNestedField(release.Object, image, "spec", "image"); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Create(ctx, release, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	replace("release-reviewed")
	p, err := s.Plan(ctx, req)
	if err != nil || len(p.Blockers) != 0 || p.Desired.Image != "" || p.Desired.ReleaseRef == nil || p.Desired.ReleaseRef.Name != req.ReleaseName || p.Desired.ReleaseRef.UID != "release-reviewed" {
		t.Fatalf("release migration plan: %+v %v", p, err)
	}
	replace("release-recreated")
	if _, err = s.Apply(ctx, req, p.ID, true); err == nil {
		t.Fatal("recreated Release accepted for stale plan")
	}
	p, err = s.Plan(ctx, req)
	if err != nil || len(p.Blockers) != 0 {
		t.Fatalf("fresh plan: %v %v", p.Blockers, err)
	}
	dyn.ClearActions()
	st, err := s.Apply(ctx, req, p.ID, false)
	if err != nil || !st.Staged {
		t.Fatalf("release stage: %+v %v", st, err)
	}
	app, err := dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	uid, _, _ := unstructured.NestedString(app.Object, "spec", "releaseRef", "uid")
	_, hasImage, _ := unstructured.NestedFieldNoCopy(app.Object, "spec", "image")
	if uid != "release-recreated" || hasImage {
		t.Fatal("stage did not use pinned Release exclusively")
	}
	zero := int32(0)
	dep.Spec.Replicas = &zero
	if _, err = kube.AppsV1().Deployments(req.SourceNamespace).Update(ctx, dep, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = kube.AutoscalingV2().HorizontalPodAutoscalers(req.SourceNamespace).Delete(ctx, req.Name, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, action := range dyn.Actions() {
		if action.GetResource() == native.ReleaseGVR && action.GetVerb() != "get" {
			t.Fatal("migration mutated a Release")
		}
	}
	replace("release-after-stage")
	if _, err = s.Activate(ctx, p, st.UID, true, false); err == nil {
		t.Fatal("activation accepted recreated Release")
	}
	if err := s.Rollback(ctx, req.TargetNamespace, req.Name, st.UID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Get(ctx, req.ReleaseName, metav1.GetOptions{}); err != nil {
		t.Fatal("rollback affected independently published Release")
	}
}

func TestMigrationGPUContract(t *testing.T) {
	req, d, svc, hpa, _ := fixture(t)
	pod := &d.Spec.Template.Spec
	rc := native.GPURuntimeClass
	pod.RuntimeClassName = &rc
	pod.NodeSelector = map[string]string{native.GPUNodeLabel: "true"}
	container := &pod.Containers[0]
	container.Resources.Requests[corev1.ResourceName(native.GPUResource)] = resource.MustParse("2")
	if container.Resources.Limits == nil {
		container.Resources.Limits = corev1.ResourceList{}
	}
	container.Resources.Limits[corev1.ResourceName(native.GPUResource)] = resource.MustParse("2")
	p := translate(req, d, svc, hpa)
	if len(p.Blockers) != 0 || p.Desired.GPUCount != 2 {
		t.Fatalf("legacy GPU translation: %+v", p.Blockers)
	}
	if _, ok := p.Desired.Resources.Requests[native.GPUResource]; ok {
		t.Fatal("GPU requests must be rendered from reviewed gpuCount")
	}
	for _, mutate := range []func(*corev1.PodSpec){
		func(ps *corev1.PodSpec) { ps.NodeSelector["other"] = "node" },
		func(ps *corev1.PodSpec) {
			ps.Containers[0].Resources.Limits[corev1.ResourceName(native.GPUResource)] = resource.MustParse("3")
		},
		func(ps *corev1.PodSpec) {
			ps.Containers[0].Resources.Requests[corev1.ResourceName(native.GPUResource)] = resource.MustParse("500m")
		},
	} {
		copy := d.DeepCopy()
		mutate(&copy.Spec.Template.Spec)
		if p = translate(req, copy, svc, hpa); len(p.Blockers) == 0 {
			t.Fatal("unsafe GPU contract accepted")
		}
	}
}

func TestMigrationBlocksCustomDisruptionBudget(t *testing.T) {
	s, req, kube, _ := fakeService(t)
	ctx := context.Background()
	max := intstr.FromInt32(1)
	budget := &policyv1.PodDisruptionBudget{
		ObjectMeta: metav1.ObjectMeta{Name: req.Name, Namespace: req.SourceNamespace, UID: "pdb-1", Generation: 1},
		Spec: policyv1.PodDisruptionBudgetSpec{MaxUnavailable: &max,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": req.Name}}},
	}
	if _, err := kube.PolicyV1().PodDisruptionBudgets(req.SourceNamespace).Create(ctx, budget, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p, err := s.Plan(ctx, req)
	if err != nil || len(p.Blockers) != 0 || p.SourcePDBVersion != "pdb-1:1" {
		t.Fatalf("standard PDB plan: %v %v", p.Blockers, err)
	}
	budget.Name, budget.UID = "overlapping", "pdb-2"
	budget.Spec.Selector = &metav1.LabelSelector{}
	if _, err := kube.PolicyV1().PodDisruptionBudgets(req.SourceNamespace).Create(ctx, budget, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p, err = s.Plan(ctx, req)
	if err != nil || len(p.Blockers) == 0 {
		t.Fatal("overlapping source disruption budget not blocked")
	}
}

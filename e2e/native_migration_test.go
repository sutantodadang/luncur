//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/native"
	"github.com/sutantodadang/luncur/internal/nativemigration"
	"github.com/sutantodadang/luncur/internal/render"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func exerciseNativeMigration(t *testing.T, cfg *rest.Config, client dynamic.Interface) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
	defer cancel()
	kube, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	id := string(uuid.NewUUID())[:8]
	req := nativemigration.Request{SourceNamespace: "migration-old-" + id, TargetNamespace: "migration-new-" + id, Name: "web"}
	for _, ns := range []string{req.SourceNamespace, req.TargetNamespace} {
		if _, err = kube.CoreV1().Namespaces().Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: ns, Labels: map[string]string{"pod-security.kubernetes.io/enforce": "restricted"}}}, metav1.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cleanup, stop := context.WithTimeout(context.Background(), 20*time.Second)
			defer stop()
			_ = kube.CoreV1().Namespaces().Delete(cleanup, ns, metav1.DeleteOptions{})
		})
	}
	// Real legacy renderer; the synthetic registry cannot run an actual
	// container. Scale the disposable legacy source to zero before dry-run
	// activation to verify the cutover gate.
	raw, err := render.Render(render.Input{AppName: req.Name, Namespace: req.SourceNamespace, Image: "registry.invalid/web@sha256:" + strings.Repeat("a", 64), Host: "fixture.example.com", Port: 8080, Replicas: 1, CPUMilli: 100, MemoryMB: 128, HealthPath: "/health", PreStopSleep: 5, Security: "restricted"}, map[string]string{"TOKEN": "migration-secret-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	var source *appsv1.Deployment
	var secretName string
	for _, obj := range raw.Objects {
		switch obj.Kind {
		case "Deployment":
			var d appsv1.Deployment
			if err = json.Unmarshal(obj.JSON, &d); err != nil {
				t.Fatal(err)
			}
			source, err = kube.AppsV1().Deployments(req.SourceNamespace).Create(ctx, &d, metav1.CreateOptions{})
		case "Service":
			var svc corev1.Service
			if err = json.Unmarshal(obj.JSON, &svc); err != nil {
				t.Fatal(err)
			}
			_, err = kube.CoreV1().Services(req.SourceNamespace).Create(ctx, &svc, metav1.CreateOptions{})
		case "Secret":
			var sec corev1.Secret
			if err = json.Unmarshal(obj.JSON, &sec); err != nil {
				t.Fatal(err)
			}
			secretName = sec.Name
			if _, err = kube.CoreV1().Secrets(req.SourceNamespace).Create(ctx, &sec, metav1.CreateOptions{}); err != nil {
				t.Fatal(err)
			}
			sec.Namespace = req.TargetNamespace
			_, err = kube.CoreV1().Secrets(req.TargetNamespace).Create(ctx, &sec, metav1.CreateOptions{})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	s := nativemigration.Service{Kube: kube, Dynamic: client}
	p, err := s.Plan(ctx, req)
	if err != nil || len(p.Blockers) > 0 {
		t.Fatalf("real legacy plan: %v %+v", err, p.Blockers)
	}
	if p.Desired.ServicePort != 80 || p.Desired.HealthPath != "/health" {
		t.Fatalf("legacy fields lost: %+v", p.Desired)
	}
	if _, err = s.Apply(ctx, req, p.ID, true); err != nil {
		t.Fatal("dry-run:", err)
	}
	apps := client.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace)
	if _, err = apps.Get(ctx, req.Name, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("dry-run persisted Application")
	}
	st, err := s.Apply(ctx, req, p.ID, false)
	if err != nil || !st.Staged {
		t.Fatalf("stage: %+v %v", st, err)
	}
	controller, err := native.New(client, req.TargetNamespace, false, 1)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- controller.Run(runCtx) }()
	defer func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(10 * time.Second):
			t.Error("migration controller did not stop")
		}
	}()
	deps := kube.AppsV1().Deployments(req.TargetNamespace)
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		d, e := deps.Get(ctx, "native-"+req.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(e) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		if d.Spec.Replicas == nil || *d.Spec.Replicas != 0 || d.Spec.Template.Spec.Containers[0].ReadinessProbe == nil || d.Spec.Template.Spec.Containers[0].ReadinessProbe.HTTPGet == nil || d.Spec.Template.Spec.Containers[0].ReadinessProbe.HTTPGet.Path != "/health" {
			t.Fatal("unsafe or lossy native stage")
		}
		targetSvc, e := kube.CoreV1().Services(req.TargetNamespace).Get(ctx, "native-"+req.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(e) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		return targetSvc.Spec.Ports[0].Port == 80, nil
	}); err != nil {
		t.Fatal(err)
	}
	// Verify the source Deployment was not recreated or scaled.
	after, err := kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil || after.UID != source.UID || after.Generation != source.Generation || *after.Spec.Replicas != 1 {
		t.Fatalf("source changed: %v", err)
	}
	if _, err = s.Activate(ctx, p, st.UID, true, false); err == nil {
		t.Fatal("activation accepted while legacy source still desired replicas")
	}
	scale, err := kube.AppsV1().Deployments(req.SourceNamespace).GetScale(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	scale.Spec.Replicas = 0
	if _, err = kube.AppsV1().Deployments(req.SourceNamespace).UpdateScale(ctx, req.Name, scale, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		pods, e := kube.CoreV1().Pods(req.SourceNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=" + req.Name})
		if e != nil {
			return false, e
		}
		return len(pods.Items) == 0, nil
	}); err != nil {
		t.Fatal(err)
	}
	proposed, err := s.Activate(ctx, p, st.UID, true, false)
	if err != nil || proposed.Replicas != 1 || proposed.Staged {
		t.Fatalf("activation admission dry-run: %+v %v", proposed, err)
	}
	unchanged, err := s.Status(ctx, req.TargetNamespace, req.Name)
	if err != nil || !unchanged.Staged || unchanged.Replicas != 0 {
		t.Fatalf("activation dry-run changed target: %+v %v", unchanged, err)
	}
	// Status reconciliation can modify resourceVersion; read live status before
	// using the UID- and resourceVersion-guarded abandonment command.
	if err = s.Rollback(ctx, req.TargetNamespace, req.Name, st.UID); err != nil {
		t.Fatal(err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		_, e := apps.Get(ctx, req.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(e) {
			return true, nil
		}
		return false, e
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = kube.CoreV1().Secrets(req.TargetNamespace).Get(ctx, secretName, metav1.GetOptions{}); err != nil {
		t.Fatal("target config was deleted:", err)
	}
	if _, err = kube.CoreV1().Secrets(req.SourceNamespace).Get(ctx, secretName, metav1.GetOptions{}); err != nil {
		t.Fatal("source config was deleted:", err)
	}
	exerciseNativeExistingPVC(t, ctx, kube, client, req.TargetNamespace)
	exerciseNativeCronMigration(t, ctx, kube, client, req.SourceNamespace, req.TargetNamespace)
	exerciseNativeWebCutover(t, ctx, kube, client, req.SourceNamespace, req.TargetNamespace)
}

// Exercises the activated-then-deactivated web path through the real
// controller: review, stage, source stop, activation, rollback refusal,
// deactivation, and drain verification. Native migration route cutover stays
// covered by the unit tests in internal/nativemigration.
func exerciseNativeWebCutover(t *testing.T, ctx context.Context, kube kubernetes.Interface, client dynamic.Interface, source, target string) {
	t.Helper()
	req := nativemigration.Request{SourceNamespace: source, TargetNamespace: target, Name: "cutover"}
	raw, err := render.Render(render.Input{AppName: req.Name, Namespace: source, Image: "registry.invalid/cutover@sha256:" + strings.Repeat("b", 64), Host: "cutover.example.com", Port: 8080, Replicas: 1, CPUMilli: 100, MemoryMB: 128, HealthPath: "/health", PreStopSleep: 5, Security: "restricted"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var sourceDep *appsv1.Deployment
	for _, obj := range raw.Objects {
		switch obj.Kind {
		case "Deployment":
			var d appsv1.Deployment
			if err = json.Unmarshal(obj.JSON, &d); err != nil {
				t.Fatal(err)
			}
			sourceDep, err = kube.AppsV1().Deployments(source).Create(ctx, &d, metav1.CreateOptions{})
		case "Service":
			var svc corev1.Service
			if err = json.Unmarshal(obj.JSON, &svc); err != nil {
				t.Fatal(err)
			}
			_, err = kube.CoreV1().Services(source).Create(ctx, &svc, metav1.CreateOptions{})
		default:
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err = wait.PollUntilContextCancel(ctx, 200*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		pods, e := kube.CoreV1().Pods(source).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=" + req.Name})
		if e != nil {
			return false, e
		}
		return len(pods.Items) > 0, nil
	}); err != nil {
		t.Fatal("legacy fixture Pod not created:", err)
	}
	s := nativemigration.Service{Kube: kube, Dynamic: client}
	p, err := s.Plan(ctx, req)
	if err != nil || len(p.Blockers) > 0 {
		t.Fatalf("web cutover plan: %v %+v", err, p.Blockers)
	}
	st, err := s.Apply(ctx, req, p.ID, false)
	if err != nil || !st.Staged {
		t.Fatalf("web cutover stage: %+v %v", st, err)
	}
	deps := kube.AppsV1().Deployments(target)
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		d, e := deps.Get(ctx, "native-"+req.Name, metav1.GetOptions{})
		if apierrors.IsNotFound(e) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		return d.Spec.Replicas != nil && *d.Spec.Replicas == 0, nil
	}); err != nil {
		t.Fatal("staged web Deployment not ready:", err)
	}
	apps := client.Resource(native.ApplicationGVR).Namespace(target)
	awaitObserved := func(phase string) {
		t.Helper()
		if err := wait.PollUntilContextCancel(ctx, 200*time.Millisecond, true, func(ctx context.Context) (bool, error) {
			a, e := apps.Get(ctx, req.Name, metav1.GetOptions{})
			if e != nil {
				return false, e
			}
			gen, _, _ := unstructured.NestedInt64(a.Object, "status", "observedGeneration")
			gotPhase, _, _ := unstructured.NestedString(a.Object, "status", "phase")
			if gen != a.GetGeneration() || gotPhase != phase {
				return false, nil
			}
			d, e := deps.Get(ctx, "native-"+req.Name, metav1.GetOptions{})
			if e != nil {
				return false, e
			}
			return d.Status.ObservedGeneration == d.Generation, nil
		}); err != nil {
			t.Fatal("settled Application status not observed:", err)
		}
	}
	awaitObserved("Suspended")
	scale, err := kube.AppsV1().Deployments(source).GetScale(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	scale.Spec.Replicas = 0
	if _, err = kube.AppsV1().Deployments(source).UpdateScale(ctx, req.Name, scale, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		pods, e := kube.CoreV1().Pods(source).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=" + req.Name})
		if e != nil {
			return false, e
		}
		return len(pods.Items) == 0, nil
	}); err != nil {
		t.Fatal(err)
	}
	proposed, err := s.Activate(ctx, p, st.UID, true, false)
	if err != nil || proposed.Staged || proposed.Replicas != 1 {
		t.Fatalf("web activation admission dry-run: %+v %v", proposed, err)
	}
	if unchanged, err := s.Status(ctx, target, req.Name); err != nil || !unchanged.Staged || unchanged.Replicas != 0 {
		t.Fatalf("web activation dry-run persisted: %+v %v", unchanged, err)
	}
	active, err := s.Activate(ctx, p, st.UID, false, false)
	if err != nil || active.Staged || active.Deactivated || active.Replicas != 1 || active.UID != st.UID {
		t.Fatalf("web activation: %+v %v", active, err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		d, e := deps.Get(ctx, "native-"+req.Name, metav1.GetOptions{})
		if e != nil {
			return false, e
		}
		return d.Spec.Replicas != nil && *d.Spec.Replicas == 1, nil
	}); err != nil {
		t.Fatal("activated web Deployment not reconciled:", err)
	}
	awaitObserved("Progressing")
	if err = s.Rollback(ctx, target, req.Name, st.UID); err == nil {
		t.Fatal("rollback must refuse an activated web workload")
	}
	deactivation, err := s.Deactivate(ctx, p, st.UID, true)
	if err != nil || !deactivation.Deactivated || deactivation.Replicas != 0 || deactivation.Drained {
		t.Fatalf("web deactivation dry-run: %+v %v", deactivation, err)
	}
	if unchanged, err := s.Status(ctx, target, req.Name); err != nil || unchanged.Deactivated || unchanged.Replicas != 1 {
		t.Fatalf("web deactivation dry-run persisted: %+v %v", unchanged, err)
	}
	inactive, err := s.Deactivate(ctx, p, st.UID, false)
	if err != nil || !inactive.Deactivated || inactive.Replicas != 0 {
		t.Fatalf("web deactivation: %+v %v", inactive, err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		drained, e := s.VerifyDrained(ctx, p, st.UID)
		return e == nil && drained.Drained && drained.Deactivated && drained.Replicas == 0, nil
	}); err != nil {
		t.Fatalf("web workload not drained: %v", err)
	}
	if err = s.Rollback(ctx, target, req.Name, st.UID); err == nil {
		t.Fatal("deactivated web workload must not become abandonable staging")
	}
	legacy, err := kube.AppsV1().Deployments(source).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil || legacy.UID != sourceDep.UID || legacy.Spec.Replicas == nil || *legacy.Spec.Replicas != 0 {
		t.Fatalf("legacy web source changed unexpectedly: %v", err)
	}
}

// The claim is deliberately Pending with no automatic provisioner; zero
// replicas avoid mounting it. This verifies real API admission, ownership
// boundaries and the generated workload, not storage contents or restore.
func exerciseNativeExistingPVC(t *testing.T, ctx context.Context, kube kubernetes.Interface, client dynamic.Interface, ns string) {
	t.Helper()
	noClass := ""
	claim, err := kube.CoreV1().PersistentVolumeClaims(ns).Create(ctx, &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{Name: "independent-data"},
		Spec:       corev1.PersistentVolumeClaimSpec{StorageClassName: &noClass, AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}, Resources: corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: resource.MustParse("1Gi")}}},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	apps := client.Resource(native.ApplicationGVR).Namespace(ns)
	app := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.Kind, "metadata": map[string]any{"name": "pvc-demo", "namespace": ns},
		"spec": map[string]any{"kind": "worker", "image": "registry.invalid/app@sha256:" + strings.Repeat("a", 64), "replicas": int64(0), "volumeMounts": []any{map[string]any{"name": "data", "claimName": claim.Name, "mountPath": "/data"}}},
	}}
	unsafe := app.DeepCopy()
	_ = unstructured.SetNestedField(unsafe.Object, int64(2), "spec", "replicas")
	if _, err = apps.Create(ctx, unsafe, metav1.CreateOptions{DryRun: []string{metav1.DryRunAll}}); !apierrors.IsInvalid(err) {
		t.Fatalf("writable PVC with multiple replicas not rejected: %v", err)
	}
	if _, err = apps.Create(ctx, app, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		d, e := kube.AppsV1().Deployments(ns).Get(ctx, "native-pvc-demo", metav1.GetOptions{})
		if apierrors.IsNotFound(e) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		if d.Spec.Strategy.Type != appsv1.RecreateDeploymentStrategyType || len(d.Spec.Template.Spec.Volumes) != 1 || d.Spec.Template.Spec.Volumes[0].PersistentVolumeClaim.ClaimName != claim.Name || *d.Spec.Replicas != 0 {
			t.Fatal("unsafe PVC Deployment")
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	propagation := metav1.DeletePropagationForeground
	if err = apps.Delete(ctx, "pvc-demo", metav1.DeleteOptions{PropagationPolicy: &propagation}); err != nil {
		t.Fatal(err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		_, e := apps.Get(ctx, "pvc-demo", metav1.GetOptions{})
		if apierrors.IsNotFound(e) {
			return true, nil
		}
		return false, e
	}); err != nil {
		t.Fatal(err)
	}
	got, err := kube.CoreV1().PersistentVolumeClaims(ns).Get(ctx, claim.Name, metav1.GetOptions{})
	if err != nil || got.UID != claim.UID || len(got.OwnerReferences) != 0 {
		t.Fatalf("independent PVC changed: %v", err)
	}
}

func exerciseNativeCronMigration(t *testing.T, ctx context.Context, kube kubernetes.Interface, client dynamic.Interface, source, target string) {
	t.Helper()
	req := nativemigration.Request{SourceNamespace: source, TargetNamespace: target, Name: "report", WorkloadKind: "cron", ReleaseName: "report-v1"}
	future := time.Now().UTC().AddDate(0, 0, 14)
	schedule := fmt.Sprintf("0 0 %d %d *", future.Day(), future.Month())
	raw, err := render.Render(render.Input{AppName: req.Name, Namespace: source, Image: "registry.invalid/report@sha256:" + strings.Repeat("a", 64), Kind: "cron", Schedule: schedule, Security: "restricted", CPUMilli: 100, MemoryMB: 128}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var cj batchv1.CronJob
	for _, obj := range raw.Objects {
		if obj.Kind == "CronJob" {
			if err = json.Unmarshal(obj.JSON, &cj); err != nil {
				t.Fatal(err)
			}
		}
	}
	sourceCron, err := kube.BatchV1().CronJobs(source).Create(ctx, &cj, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	release, err := client.Resource(native.ReleaseGVR).Namespace(target).Create(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": native.ReleaseKind,
		"metadata": map[string]any{"name": req.ReleaseName, "namespace": target},
		"spec":     map[string]any{"image": sourceCron.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Image},
	}}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	s := nativemigration.Service{Kube: kube, Dynamic: client}
	p, err := s.Plan(ctx, req)
	if p.Desired.ReleaseRef == nil || p.Desired.ReleaseRef.UID != release.GetUID() || p.Desired.Image != "" {
		t.Fatal("migration plan did not pin independently published Release")
	}
	if err != nil || len(p.Blockers) > 0 {
		t.Fatalf("real CronJob plan: %v %v", err, p.Blockers)
	}
	st, err := s.Apply(ctx, req, p.ID, false)
	if err != nil || !st.Staged || !st.ScheduleSuspended {
		t.Fatalf("cron stage: %+v %v", st, err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		c, e := kube.BatchV1().CronJobs(target).Get(ctx, "native-report", metav1.GetOptions{})
		if apierrors.IsNotFound(e) {
			return false, nil
		}
		if e != nil {
			return false, e
		}
		if c.Spec.Suspend == nil || !*c.Spec.Suspend || c.Spec.Schedule != schedule || c.Spec.ConcurrencyPolicy != batchv1.ForbidConcurrent {
			t.Fatal("unsafe or lossy scheduled stage")
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Activate(ctx, p, st.UID, true, false); err == nil {
		t.Fatal("legacy schedule still enabled")
	}
	sourceCron, err = kube.BatchV1().CronJobs(source).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	suspend := true
	sourceCron.Spec.Suspend = &suspend
	if _, err = kube.BatchV1().CronJobs(source).Update(ctx, sourceCron, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	preview, err := s.Activate(ctx, p, st.UID, true, false)
	if err != nil || preview.ScheduleSuspended || !preview.Scheduled {
		t.Fatalf("cron activation admission: %+v %v", preview, err)
	}
	unchanged, err := s.Status(ctx, target, req.Name)
	if err != nil || !unchanged.Staged || !unchanged.ScheduleSuspended {
		t.Fatalf("cron dry-run wrote: %+v %v", unchanged, err)
	}
	// Exercise the real cutover after preflight. The fixture's future-only
	// schedule prevents a test Job from running; verify the persisted
	// Application, controller-owned CronJob, unchanged source and inability
	// to mistake an active migration for an abandonable stage.
	active, err := s.Activate(ctx, p, st.UID, false, false)
	if err != nil || active.Staged || active.ScheduleSuspended || !active.Scheduled || active.UID != st.UID {
		t.Fatalf("cron activation: %+v %v", active, err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		c, e := kube.BatchV1().CronJobs(target).Get(ctx, "native-report", metav1.GetOptions{})
		if e != nil {
			return false, e
		}
		return c.Spec.Suspend != nil && !*c.Spec.Suspend && c.Spec.Schedule == sourceCron.Spec.Schedule, nil
	}); err != nil {
		t.Fatal("native schedule not activated:", err)
	}
	legacy, err := kube.BatchV1().CronJobs(source).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil || legacy.UID != sourceCron.UID || legacy.Spec.Suspend == nil || !*legacy.Spec.Suspend {
		t.Fatalf("legacy schedule was modified by migration: %v", err)
	}
	if err = s.Rollback(ctx, target, req.Name, st.UID); err == nil {
		t.Fatal("rollback must refuse an activated scheduled workload")
	}
	// Wait for the active generation to settle before the guarded two-phase
	// PATCH, rather than racing a status update from the real controller.
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		a, e := client.Resource(native.ApplicationGVR).Namespace(target).Get(ctx, req.Name, metav1.GetOptions{})
		if e != nil {
			return false, e
		}
		gen, _, _ := unstructured.NestedInt64(a.Object, "status", "observedGeneration")
		phase, _, _ := unstructured.NestedString(a.Object, "status", "phase")
		return gen == a.GetGeneration() && phase == "Ready", nil
	}); err != nil {
		t.Fatal("native active generation not observed:", err)
	}
	preview, err = s.Deactivate(ctx, p, st.UID, true)
	if err != nil || !preview.Deactivated || !preview.ScheduleSuspended {
		t.Fatalf("cron deactivation dry-run: %+v %v", preview, err)
	}
	active, err = s.Status(ctx, target, req.Name)
	if err != nil || active.Deactivated || active.ScheduleSuspended {
		t.Fatalf("deactivation dry-run persisted: %+v %v", active, err)
	}
	inactive, err := s.Deactivate(ctx, p, st.UID, false)
	if err != nil || !inactive.Deactivated || !inactive.ScheduleSuspended {
		t.Fatalf("cron deactivation: %+v %v", inactive, err)
	}
	if err = wait.PollUntilContextCancel(ctx, 500*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		drained, e := s.VerifyDrained(ctx, p, st.UID)
		return e == nil && drained.Drained, nil
	}); err != nil {
		t.Fatal("native schedule not drained:", err)
	}
	if err = s.Rollback(ctx, target, req.Name, st.UID); err == nil {
		t.Fatal("deactivated schedule must not become abandonable staging")
	}
	if _, err = client.Resource(native.ReleaseGVR).Namespace(target).Get(ctx, req.ReleaseName, metav1.GetOptions{}); err != nil {
		t.Fatal("migration affected independently published Release:", err)
	}
}

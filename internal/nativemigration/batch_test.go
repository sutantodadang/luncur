package nativemigration

import (
	"context"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/native"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic/fake"
)

func cronFixture(namespace, name, image string) *batchv1.CronJob {
	suspend := false
	return &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, UID: "cron-uid", Generation: 1, ResourceVersion: "30",
			Labels: map[string]string{"app.kubernetes.io/name": name, "app.kubernetes.io/managed-by": "luncur"}},
		Spec: batchv1.CronJobSpec{
			Schedule: "0 8 * * *", ConcurrencyPolicy: batchv1.ForbidConcurrent, Suspend: &suspend,
			SuccessfulJobsHistoryLimit: int32Ptr(3), FailedJobsHistoryLimit: int32Ptr(3),
			JobTemplate: batchv1.JobTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app.kubernetes.io/name": name, "app.kubernetes.io/managed-by": "luncur"}},
				Spec: batchv1.JobSpec{
					BackoffLimit: int32Ptr(2),
					Template: corev1.PodTemplateSpec{
						ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app.kubernetes.io/name": name, "app.kubernetes.io/managed-by": "luncur"}},
						Spec: corev1.PodSpec{
							RestartPolicy: corev1.RestartPolicyOnFailure,
							Containers:    []corev1.Container{{Name: "app", Image: image}},
						},
					},
				},
			},
		},
	}
}

func int32Ptr(v int32) *int32 { return &v }

func TestPlanAllDiscoversSupportedLegacyWorkloads(t *testing.T) {
	s, req, kube, _ := fakeService(t)
	ctx := context.Background()
	image := "registry.example.com/nightly@sha256:" + strings.Repeat("c", 64)
	if _, err := kube.BatchV1().CronJobs(req.SourceNamespace).Create(ctx, cronFixture(req.SourceNamespace, "nightly", image), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	unmanaged := appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "unmanaged", Namespace: req.SourceNamespace}}
	if _, err := kube.AppsV1().Deployments(req.SourceNamespace).Create(ctx, &unmanaged, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	setupActions := len(kube.Actions())
	base := Request{SourceNamespace: req.SourceNamespace, TargetNamespace: req.TargetNamespace}
	batch, err := s.PlanAll(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	if len(batch.Plans) != 2 || batch.Plans[0].Request.Name != "nightly" || batch.Plans[0].Request.WorkloadKind != "cron" || batch.Plans[1].Request.Name != "web" || batch.Plans[1].Request.WorkloadKind != "deployment" {
		t.Fatalf("unexpected batch: %+v", batch)
	}
	for _, p := range batch.Plans {
		if len(p.Blockers) != 0 || p.ID == "" {
			t.Fatalf("unexpected plan for %s: %v", p.Request.Name, p.Blockers)
		}
	}
	for _, a := range kube.Actions()[setupActions:] {
		if a.GetVerb() != "get" && a.GetVerb() != "list" {
			t.Fatalf("batch plan mutated cluster: %+v", a)
		}
	}
	for _, tc := range []Request{
		{SourceNamespace: req.SourceNamespace, TargetNamespace: req.TargetNamespace, Name: "web"},
		{SourceNamespace: req.SourceNamespace, TargetNamespace: req.TargetNamespace, Image: image},
		{SourceNamespace: req.SourceNamespace, TargetNamespace: req.TargetNamespace, ReleaseName: "rel"},
		{SourceNamespace: req.SourceNamespace, TargetNamespace: req.TargetNamespace, WorkloadKind: "cron"},
		{SourceNamespace: req.SourceNamespace, TargetNamespace: req.SourceNamespace},
	} {
		if _, err := s.PlanAll(ctx, tc); err == nil {
			t.Fatalf("unsafe batch request accepted: %+v", tc)
		}
	}
}

func TestPlanBlocksAmbiguousDeploymentAndCron(t *testing.T) {
	s, req, kube, _ := fakeService(t)
	ctx := context.Background()
	if _, err := kube.BatchV1().CronJobs(req.SourceNamespace).Create(ctx, cronFixture(req.SourceNamespace, req.Name, "registry.example.com/web@sha256:"+strings.Repeat("c", 64)), metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	p, err := s.Plan(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range p.Blockers {
		if strings.Contains(b, "same-name legacy CronJob") {
			found = true
		}
	}
	if !found {
		t.Fatalf("ambiguous workloads not blocked: %v", p.Blockers)
	}
}

func TestBatchApplyAndRollback(t *testing.T) {
	s, req, kube, dyn := fakeService(t)
	ctx := context.Background()
	worker := minimalLegacyDeployment(req.SourceNamespace, "worker", "registry.example.com/worker@sha256:"+strings.Repeat("d", 64))
	if _, err := kube.AppsV1().Deployments(req.SourceNamespace).Create(ctx, worker, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	batch, err := s.PlanAll(ctx, Request{SourceNamespace: req.SourceNamespace, TargetNamespace: req.TargetNamespace})
	if err != nil || len(batch.Plans) != 2 {
		t.Fatalf("plan all: %+v %v", batch, err)
	}
	dry, err := s.ApplyAll(ctx, batch, true)
	if err != nil || len(dry.Items) != 2 || dry.Items[0].Error != "" || dry.Items[1].Error != "" {
		t.Fatalf("dry batch apply: %+v %v", dry, err)
	}
	for _, name := range []string{"web", "worker"} {
		if _, err := dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, name, metav1.GetOptions{}); err == nil {
			t.Fatal("dry-run batch apply persisted an Application")
		}
	}
	bad := batch
	bad.Plans = append([]Plan{}, batch.Plans...)
	bad.Plans[0].ID = strings.Repeat("f", 64)
	blocked, err := s.ApplyAll(ctx, bad, false)
	if err != nil || len(blocked.Items) != 2 || blocked.Items[0].Error == "" {
		t.Fatalf("changed batch plan not rejected: %+v %v", blocked, err)
	}
	for _, name := range []string{"web", "worker"} {
		if _, err := dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, name, metav1.GetOptions{}); err == nil {
			t.Fatal("failed preflight still created an Application")
		}
	}
	applied, err := s.ApplyAll(ctx, batch, false)
	if err != nil || len(applied.Items) != 2 || hasBatchErrors(applied) {
		t.Fatalf("batch apply: %+v %v", applied, err)
	}
	rollbackDry, err := s.RollbackAll(ctx, batch, true)
	if err != nil || len(rollbackDry.Items) != 2 || hasBatchErrors(rollbackDry) || rollbackDry.Items[0].Deleted {
		t.Fatalf("dry batch rollback: %+v %v", rollbackDry, err)
	}
	if _, err := dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, "web", metav1.GetOptions{}); err != nil {
		t.Fatal("dry-run rollback deleted Application")
	}
	rolledBack, err := s.RollbackAll(ctx, batch, false)
	if err != nil || len(rolledBack.Items) != 2 || hasBatchErrors(rolledBack) {
		t.Fatalf("batch rollback: %+v %v", rolledBack, err)
	}
	for _, item := range rolledBack.Items {
		if !item.Deleted {
			t.Fatalf("rollback item not deleted: %+v", item)
		}
	}
	if _, err := dyn.Resource(native.ApplicationGVR).Namespace(req.TargetNamespace).Get(ctx, "web", metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("batch rollback left staging Application behind")
	}
}

func hasBatchErrors(result BatchResult) bool {
	for _, item := range result.Items {
		if item.Error != "" {
			return true
		}
	}
	return false
}

func minimalLegacyDeployment(namespace, name, image string) *appsv1.Deployment {
	replicas := int32(1)
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, UID: "dep-" + types.UID(name), Generation: 1, ResourceVersion: "40",
			Labels: map[string]string{"app.kubernetes.io/name": name, "app.kubernetes.io/managed-by": "luncur"}},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": name}},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app.kubernetes.io/name": name, "app.kubernetes.io/managed-by": "luncur"}},
				Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: image}}},
			},
		},
	}
}

func TestStatusAllListsMigrationApplications(t *testing.T) {
	scheme := runtime.NewScheme()
	makeApp := func(name string, annotations map[string]string, labels map[string]string) *unstructured.Unstructured {
		toAny := func(m map[string]string) map[string]any {
			out := map[string]any{}
			for k, v := range m {
				out[k] = v
			}
			return out
		}
		return &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": native.APIVersion, "kind": native.Kind,
			"metadata": map[string]any{"name": name, "namespace": "native-target", "uid": name + "-uid",
				"generation": int64(1), "labels": toAny(labels), "annotations": toAny(annotations)},
			"spec": map[string]any{"replicas": int64(0), "kind": "worker"},
		}}
	}
	managed := map[string]string{"app.kubernetes.io/managed-by": migrationManager}
	apps := []runtime.Object{
		makeApp("zeta", map[string]string{annotationPlan: strings.Repeat("a", 64)}, managed),
		makeApp("alpha", map[string]string{annotationPlan: strings.Repeat("b", 64)}, managed),
		makeApp("unrelated", map[string]string{}, map[string]string{"app.kubernetes.io/managed-by": "other"}),
	}
	dyn := fake.NewSimpleDynamicClientWithCustomListKinds(scheme, map[schema.GroupVersionResource]string{native.ApplicationGVR: "ApplicationList"}, apps...)
	s := Service{Dynamic: dyn}
	ctx := context.Background()
	statuses, err := s.StatusAll(ctx, "native-target")
	if err != nil {
		t.Fatal(err)
	}
	if len(statuses) != 2 || statuses[0].Name != "alpha" || statuses[1].Name != "zeta" {
		t.Fatalf("unexpected status list: %+v", statuses)
	}
	if _, err := s.StatusAll(ctx, "default"); err == nil {
		t.Fatal("system namespace accepted")
	}
	all, err := s.ListStatuses(ctx)
	if err != nil || len(all) != 2 || all[0].Name != "alpha" || all[1].Name != "zeta" || all[0].Namespace != "native-target" {
		t.Fatalf("unexpected all-namespace status list: %+v %v", all, err)
	}
}

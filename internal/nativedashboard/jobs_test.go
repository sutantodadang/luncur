package nativedashboard

import (
	"encoding/json"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNativeDashboardOptionalJobsScope(t *testing.T) {
	base := resources(Config{Namespace: "tenant", MaxClients: 8})
	enabled := resources(Config{Namespace: "tenant", MaxClients: 8, IncludeJobs: true})
	if len(base) != 3 || len(enabled) != 5 {
		t.Fatalf("unexpected scope %v %v", base, enabled)
	}
	for _, r := range enabled[3:] {
		if r.source.Namespace != "tenant" || r.gvr.Group != "batch" || r.gvr.Version != "v1" || r.selector == "" {
			t.Fatalf("unbounded scope: %+v", r)
		}
	}
}
func TestNativeDashboardJobsProjection(t *testing.T) {
	containers := []any{map[string]any{"name": "app", "image": "registry.example.com/job:v1", "env": []any{map[string]any{"name": "TOKEN", "value": "NEVER_SEND_RAW_DATA"}}}}
	template := map[string]any{"spec": map[string]any{"containers": containers}}
	cj := object("batch/v1", "CronJob", "apps", "native-cron", map[string]any{
		"schedule": "*/5 * * * *", "suspend": true, "jobTemplate": map[string]any{"spec": map[string]any{"template": template}},
	}, nil)
	yes := true
	cj.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "luncur-native", "luncur.dev/application-uid": "app-uid"})
	cj.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "luncur.dev/v1alpha1", Kind: "Application", Name: "cron", UID: "app-uid", Controller: &yes}})
	r := project(cronjobs, cj).Row
	if r.Key == "" || r.Phase != "Suspended" || r.Owner != "cron" || r.Image != "registry.example.com/job:v1" || r.Revision != "*/5 * * * *" {
		t.Fatalf("cron projection %+v", r)
	}
	cj.SetOwnerReferences(nil)
	if r := project(cronjobs, cj).Row; r.Key != "" {
		t.Fatal("foreign CronJob exposed")
	}
	m := object("batch/v1", "Job", "apps", "manual-run", map[string]any{"template": template, "completions": int64(1)}, map[string]any{"succeeded": int64(1), "conditions": []any{map[string]any{"type": "Complete", "status": "True"}}})
	m.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "luncur-native-job-cli"})
	m.SetAnnotations(map[string]string{"luncur.dev/release-name": "v1", "luncur.dev/release-uid": "release-uid", "private": "NEVER_SEND_RAW_DATA"})
	r = project(jobs, m).Row
	if r.Key == "" || r.Phase != "Succeeded" || r.Release != "v1" || !r.ReplicasKnown || r.Available != 1 {
		t.Fatalf("manual job projection %+v", r)
	}
	raw, err := json.Marshal(project(jobs, m))
	if err != nil || strings.Contains(string(raw), "NEVER_SEND_RAW_DATA") {
		t.Fatal("unbounded Job data exposed")
	}
	m.SetAnnotations(nil)
	if r := project(jobs, m).Row; r.Key != "" {
		t.Fatal("foreign Job projected")
	}
	m.SetLabels(map[string]string{"app.kubernetes.io/managed-by": "luncur-native", "luncur.dev/application-uid": "app-uid"})
	m.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: "batch/v1", Kind: "CronJob", Name: "native-cron", UID: "cron-uid", Controller: &yes}})
	r = project(jobs, m).Row
	if r.Key == "" || r.Owner != "native-cron" || r.Phase != "Succeeded" {
		t.Fatalf("scheduled Job projection %+v", r)
	}
}

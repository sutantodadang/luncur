package native

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"
)

func manualJobFixture() ManualJobOptions {
	return ManualJobOptions{
		Namespace: "test-apps", Name: "migration-run-001",
		Release:       ReleaseRef{Name: "v1", UID: "release-uid"},
		Resources:     Resources{Requests: map[string]string{"cpu": "250m", "memory": "256Mi"}},
		ConfigMapRefs: []string{"settings"}, SecretRefs: []string{"existing-secret"},
		ImagePullSecrets: []string{"registry"}, GPUCount: 1,
		ActiveDeadlineSeconds: 300, TTLSeconds: 3600,
	}
}

func TestManualJobDryRunRendersRestrictedOneShotJob(t *testing.T) {
	rel := testRelease("v1", "release-uid", "a")
	client := testClient(rel)
	o := manualJobFixture()
	var captured *unstructured.Unstructured
	client.PrependReactor("create", "jobs", func(action ktesting.Action) (bool, runtime.Object, error) {
		create := action.(ktesting.CreateActionImpl)
		opts := create.GetCreateOptions()
		if len(opts.DryRun) != 1 || opts.DryRun[0] != metav1.DryRunAll {
			t.Fatal("default must be server-side dry-run")
		}
		captured = create.GetObject().(*unstructured.Unstructured).DeepCopy()
		return true, captured, nil
	})
	result, err := RunManualJob(context.Background(), client, o)
	if err != nil || !result.DryRun || result.Release != o.Release || captured == nil {
		t.Fatalf("unexpected dry-run result %+v: %v", result, err)
	}
	for _, a := range client.Actions() {
		if a.GetNamespace() != o.Namespace || (a.GetResource() != ReleaseGVR && a.GetResource() != manualJobGVR) {
			t.Fatalf("unexpected resource access: %+v", a)
		}
	}
	pod, _, _ := unstructured.NestedMap(captured.Object, "spec", "template", "spec")
	containers := pod["containers"].([]any)
	container := containers[0].(map[string]any)
	raw, _ := json.Marshal(captured)
	for _, want := range []string{
		`"restartPolicy":"Never"`, `"backoffLimit":0`, `"activeDeadlineSeconds":300`, `"ttlSecondsAfterFinished":3600`,
		`"automountServiceAccountToken":false`, `"runAsNonRoot":true`, `"allowPrivilegeEscalation":false`,
		`"drop":["ALL"]`, `"seccompProfile":{"type":"RuntimeDefault"}`, `"runtimeClassName":"nvidia"`,
		`"nvidia.com/gpu":"1"`, `"secretRef":{"name":"existing-secret"}`, `"configMapRef":{"name":"settings"}`,
		`"imagePullSecrets":[{"name":"registry"}]`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("job missing %s: %s", want, raw)
		}
	}
	if len(containers) != 1 || container["image"] != stringField(rel.Object, "spec", "image") || len(captured.GetOwnerReferences()) != 0 {
		t.Fatal("job must use the pinned image and independent Job lifetime")
	}
}

func TestManualJobDoesNotRunUnreviewedReleaseOrReplaceJob(t *testing.T) {
	ctx := context.Background()
	rel := testRelease("v1", "release-uid", "a")
	client := testClient(rel)
	o := manualJobFixture()
	o.Apply = true
	o.Release.UID = "replaced"
	if _, err := RunManualJob(ctx, client, o); err == nil {
		t.Fatal("mismatched Release UID accepted")
	}
	if len(client.Actions()) != 1 || client.Actions()[0].GetVerb() != "get" {
		t.Fatal("invalid Release triggered a write")
	}
	client.ClearActions()
	o.Release.UID = rel.GetUID()
	o.GPUCount = MaxGPUCount + 1
	if _, err := RunManualJob(ctx, client, o); err == nil || len(client.Actions()) != 0 {
		t.Fatal("invalid GPU requested API access")
	}
	o.GPUCount = 0
	o.TTLSeconds = 1
	if _, err := RunManualJob(ctx, client, o); err == nil || len(client.Actions()) != 0 {
		t.Fatal("invalid TTL accepted")
	}
	o.TTLSeconds = 3600
	first, err := RunManualJob(ctx, client, o)
	if err != nil || first.DryRun {
		t.Fatalf("create failed: %+v, %v", first, err)
	}
	if _, err = RunManualJob(ctx, client, o); err == nil {
		t.Fatal("existing run name silently replaced")
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" && a.GetVerb() != "create" {
			t.Fatal("run attempted to update or delete existing resource")
		}
	}
}

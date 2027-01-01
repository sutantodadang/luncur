package native

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

func recoveryFixtureObject(raw string) *unstructured.Unstructured {
	obj := &unstructured.Unstructured{}
	if err := json.Unmarshal([]byte(raw), &obj.Object); err != nil {
		panic(err)
	}
	return obj
}

func recoveryFixtures() *fake.FakeDynamicClient {
	return fake.NewSimpleDynamicClient(runtime.NewScheme(),
		recoveryFixtureObject(`{"apiVersion":"v1","kind":"PersistentVolumeClaim","metadata":{"name":"data","namespace":"apps","uid":"claim-uid","resourceVersion":"1"},"spec":{"volumeName":"pv","volumeMode":"Filesystem"},"status":{"phase":"Bound"}}`),
		recoveryFixtureObject(`{"apiVersion":"v1","kind":"PersistentVolume","metadata":{"name":"pv","uid":"pv-uid","resourceVersion":"1"},"spec":{"claimRef":{"name":"data","namespace":"apps","uid":"claim-uid"},"csi":{"driver":"csi.example.com","volumeHandle":"private-volume-handle"},"volumeMode":"Filesystem"},"status":{"phase":"Bound"}}`),
		recoveryFixtureObject(`{"apiVersion":"snapshot.storage.k8s.io/v1","kind":"VolumeSnapshotClass","metadata":{"name":"retain","uid":"snapshot-class-uid"},"driver":"csi.example.com","deletionPolicy":"Retain"}`),
		recoveryFixtureObject(`{"apiVersion":"snapshot.storage.k8s.io/v1","kind":"VolumeSnapshot","metadata":{"name":"ready","namespace":"apps","uid":"snapshot-uid","resourceVersion":"2"},"spec":{"source":{"persistentVolumeClaimName":"data"},"volumeSnapshotClassName":"retain"},"status":{"boundVolumeSnapshotContentName":"content","restoreSize":"10Gi","readyToUse":true}}`),
		recoveryFixtureObject(`{"apiVersion":"snapshot.storage.k8s.io/v1","kind":"VolumeSnapshotContent","metadata":{"name":"content","uid":"content-uid"},"spec":{"driver":"csi.example.com","deletionPolicy":"Retain","sourceVolumeMode":"Filesystem","volumeSnapshotRef":{"name":"ready","namespace":"apps","uid":"snapshot-uid"},"source":{"volumeHandle":"private-volume-handle"}},"status":{"readyToUse":true,"snapshotHandle":"private-snapshot-handle"}}`),
		recoveryFixtureObject(`{"apiVersion":"storage.k8s.io/v1","kind":"StorageClass","metadata":{"name":"csi","uid":"storage-class-uid"},"provisioner":"csi.example.com"}`),
	)
}

func snapshotFixtureOptions() SnapshotVolumeOptions {
	return SnapshotVolumeOptions{Namespace: "apps", Claim: "data", Name: "backup", ClaimUID: "claim-uid", SnapshotClass: "retain", ConfirmQuiesced: true}
}
func restoreFixtureOptions() RestoreVolumeOptions {
	return RestoreVolumeOptions{Namespace: "apps", Snapshot: "ready", SnapshotUID: "snapshot-uid", Name: "restored", StorageClass: "csi", Size: "12Gi", AccessMode: "ReadWriteOnce"}
}

func TestVolumeRecoveryDefaultDryRunAndNoDataHandles(t *testing.T) {
	for _, tc := range []struct {
		name, resource, expected, source string
	}{
		{"snapshot", "volumesnapshots", `"source":{"persistentVolumeClaimName":"data"}`, "claim-uid"},
		{"restore", "persistentvolumeclaims", `"dataSource":{"apiGroup":"snapshot.storage.k8s.io","kind":"VolumeSnapshot","name":"ready"}`, "snapshot-uid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := recoveryFixtures()
			var captured *unstructured.Unstructured
			client.PrependReactor("create", tc.resource, func(action ktesting.Action) (bool, runtime.Object, error) {
				create := action.(ktesting.CreateActionImpl)
				opts := create.GetCreateOptions()
				if len(opts.DryRun) != 1 || opts.DryRun[0] != metav1.DryRunAll || opts.FieldValidation != metav1.FieldValidationStrict {
					t.Fatal("default must be strict server-side dry-run")
				}
				captured = create.GetObject().(*unstructured.Unstructured).DeepCopy()
				return true, captured, nil
			})
			var result VolumeRecoveryResult
			var err error
			if tc.name == "snapshot" {
				result, err = CreateVolumeSnapshot(context.Background(), client, snapshotFixtureOptions())
			} else {
				result, err = RestoreVolumeSnapshot(context.Background(), client, restoreFixtureOptions())
			}
			if err != nil || !result.DryRun || string(result.SourceUID) != tc.source || captured == nil {
				t.Fatalf("unexpected result %+v: %v", result, err)
			}
			raw, _ := json.Marshal(captured.Object)
			if !strings.Contains(string(raw), tc.expected) || strings.Contains(string(raw), "private-") || len(captured.GetOwnerReferences()) != 0 {
				t.Fatalf("unexpected created object: %s", raw)
			}
			if tc.name == "restore" {
				for _, expected := range []string{`"storageClassName":"csi"`, `"volumeMode":"Filesystem"`, `"storage":"12Gi"`, `"accessModes":["ReadWriteOnce"]`} {
					if !strings.Contains(string(raw), expected) {
						t.Fatalf("restore missing %s", expected)
					}
				}
			}
			for _, action := range client.Actions() {
				if action.GetVerb() != "get" && action.GetVerb() != "create" {
					t.Fatalf("unexpected action %s", action.GetVerb())
				}
			}
		})
	}
}

func TestVolumeRecoveryRejectsUnreviewedOrIncompatibleSources(t *testing.T) {
	for _, tc := range []struct {
		name, object string
		path         []string
		value        any
		restore      bool
	}{
		{"claim-recreated", "persistentvolumeclaims", []string{"metadata", "uid"}, "other", false},
		{"claim-unbound", "persistentvolumeclaims", []string{"status", "phase"}, "Pending", false},
		{"claim-block-mode", "persistentvolumeclaims", []string{"spec", "volumeMode"}, "Block", false},
		{"pv-other-claim", "persistentvolumes", []string{"spec", "claimRef", "uid"}, "other", false},
		{"class-deletes", "volumesnapshotclasses", []string{"deletionPolicy"}, "Delete", false},
		{"class-other-driver", "volumesnapshotclasses", []string{"driver"}, "other", false},
		{"snapshot-recreated", "volumesnapshots", []string{"metadata", "uid"}, "other", true},
		{"snapshot-pending", "volumesnapshots", []string{"status", "readyToUse"}, false, true},
		{"snapshot-oversize", "volumesnapshots", []string{"status", "restoreSize"}, "13Gi", true},
		{"snapshot-error", "volumesnapshots", []string{"status", "error"}, map[string]any{"message": "error"}, true},
		{"content-other-uid", "volumesnapshotcontents", []string{"spec", "volumeSnapshotRef", "uid"}, "other", true},
		{"content-other-namespace", "volumesnapshotcontents", []string{"spec", "volumeSnapshotRef", "namespace"}, "other", true},
		{"content-block", "volumesnapshotcontents", []string{"spec", "sourceVolumeMode"}, "Block", true},
		{"content-unknown-mode", "volumesnapshotcontents", []string{"spec", "sourceVolumeMode"}, "", true},
		{"content-not-retained", "volumesnapshotcontents", []string{"spec", "deletionPolicy"}, "Delete", true},
		{"content-not-ready", "volumesnapshotcontents", []string{"status", "readyToUse"}, false, true},
		{"storage-driver-mismatch", "storageclasses", []string{"provisioner"}, "other", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := recoveryFixtures()
			client.PrependReactor("get", tc.object, func(a ktesting.Action) (bool, runtime.Object, error) {
				obj, err := client.Tracker().Get(a.GetResource(), a.GetNamespace(), a.(ktesting.GetAction).GetName())
				if err != nil {
					return true, nil, err
				}
				copy := obj.(*unstructured.Unstructured).DeepCopy()
				if err := unstructured.SetNestedField(copy.Object, tc.value, tc.path...); err != nil {
					t.Fatal(err)
				}
				return true, copy, nil
			})
			var err error
			if tc.restore {
				o := restoreFixtureOptions()
				o.Apply = true
				_, err = RestoreVolumeSnapshot(context.Background(), client, o)
			} else {
				o := snapshotFixtureOptions()
				o.Apply = true
				_, err = CreateVolumeSnapshot(context.Background(), client, o)
			}
			if err == nil {
				t.Fatal("unsafe recovery accepted")
			}
			for _, a := range client.Actions() {
				if a.GetVerb() != "get" {
					t.Fatalf("unsafe recovery wrote %s", a.GetResource().Resource)
				}
			}
		})
	}
}

func TestVolumeRecoveryRequiresExplicitConfirmationAndCreateOnly(t *testing.T) {
	ctx := context.Background()
	client := recoveryFixtures()
	s := snapshotFixtureOptions()
	s.ConfirmQuiesced = false
	if _, err := CreateVolumeSnapshot(ctx, client, s); err == nil || len(client.Actions()) != 0 {
		t.Fatal("accepted unconfirmed quiescence")
	}
	r := restoreFixtureOptions()
	r.AccessMode = ""
	if _, err := RestoreVolumeSnapshot(ctx, client, r); err == nil || len(client.Actions()) != 0 {
		t.Fatal("accepted implicit access mode")
	}
	s.ConfirmQuiesced, s.Apply = true, true
	if _, err := CreateVolumeSnapshot(ctx, client, s); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateVolumeSnapshot(ctx, client, s); err == nil {
		t.Fatal("replaced snapshot")
	}
	r.AccessMode, r.Apply = "ReadWriteOnce", true
	if _, err := RestoreVolumeSnapshot(ctx, client, r); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreVolumeSnapshot(ctx, client, r); err == nil {
		t.Fatal("replaced PVC")
	}
	for _, a := range client.Actions() {
		if a.GetVerb() != "get" && a.GetVerb() != "create" {
			t.Fatalf("unexpected mutation: %s", a.GetVerb())
		}
	}
}

func TestVolumeRecoveryRejectsSourceRace(t *testing.T) {
	for _, restore := range []bool{false, true} {
		client := recoveryFixtures()
		resourceName := "persistentvolumeclaims"
		if restore {
			resourceName = "volumesnapshots"
		}
		reads := 0
		client.PrependReactor("get", resourceName, func(a ktesting.Action) (bool, runtime.Object, error) {
			reads++
			obj, err := client.Tracker().Get(a.GetResource(), a.GetNamespace(), a.(ktesting.GetAction).GetName())
			if err != nil {
				return true, nil, err
			}
			copy := obj.(*unstructured.Unstructured).DeepCopy()
			if reads > 1 {
				copy.SetResourceVersion("99")
			}
			return true, copy, nil
		})
		var err error
		if restore {
			_, err = RestoreVolumeSnapshot(context.Background(), client, restoreFixtureOptions())
		} else {
			_, err = CreateVolumeSnapshot(context.Background(), client, snapshotFixtureOptions())
		}
		if err == nil {
			t.Fatal("accepted stale source")
		}
		for _, a := range client.Actions() {
			if a.GetVerb() != "get" {
				t.Fatal("stale source triggered mutation")
			}
		}
	}
}

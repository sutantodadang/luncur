package native

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestApplicationCRDEmbeddedMatchesDeployManifest(t *testing.T) {
	deployed, err := os.ReadFile("../../deploy/native/application-crd.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if string(deployed) != string(CRD()) {
		t.Fatal("embedded Application CRD drifted from deploy/native/application-crd.yaml")
	}
	raw, err := CRDJSON()
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || obj["kind"] != "CustomResourceDefinition" {
		t.Fatalf("CRDJSON invalid: %v %v", obj["kind"], err)
	}
	released, err := os.ReadFile("../../deploy/native/release-crd.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if string(released) != string(ReleaseCRD()) {
		t.Fatal("embedded Release CRD drifted from deploy/native/release-crd.yaml")
	}
	rraw, err := ReleaseCRDJSON()
	if err != nil {
		t.Fatal(err)
	}
	var robj map[string]any
	if err := json.Unmarshal(rraw, &robj); err != nil || robj["kind"] != "CustomResourceDefinition" {
		t.Fatalf("ReleaseCRDJSON invalid: %v %v", robj["kind"], err)
	}
}

func TestDeployStampChangesPodTemplate(t *testing.T) {
	app := testApp()
	app.Object["spec"].(map[string]any)["deployStamp"] = "deploy-1"
	spec, err := decodeSpec(app, false)
	if err != nil {
		t.Fatal(err)
	}
	dep := renderDeployment(app, spec)
	if got := stringField(dep.Object, "spec", "template", "metadata", "annotations", "luncur.dev/deploy"); got != "deploy-1" {
		t.Fatalf("deploy annotation=%q", got)
	}
	raw, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&spec)
	if err != nil {
		t.Fatal(err)
	}
	var again Spec
	err = runtime.DefaultUnstructuredConverter.FromUnstructured(raw, &again)
	if err != nil || !reflect.DeepEqual(again, spec) {
		t.Fatalf("deployStamp did not round-trip: %+v %v", again, err)
	}
	bad := spec
	bad.DeployStamp = "has space"
	if _, err := validateSpec(bad, "demo", true, false); err == nil {
		t.Fatal("whitespace deployStamp accepted")
	}
	bad = spec
	bad.DeployStamp = "deploy-baseline"
	bad.SecurityProfile = "baseline"
	baseline, err := validateSpec(bad, "demo", true, false)
	if err != nil {
		t.Fatal(err)
	}
	baseDep := renderDeployment(app, baseline)
	if _, found, _ := unstructured.NestedBool(baseDep.Object, "spec", "template", "spec", "securityContext", "runAsNonRoot"); found {
		t.Fatal("baseline profile must allow root images")
	}
	containers, _, _ := unstructured.NestedSlice(baseDep.Object, "spec", "template", "spec", "containers")
	c0 := containers[0].(map[string]any)
	if _, found := c0["securityContext"].(map[string]any)["runAsNonRoot"]; found {
		t.Fatal("baseline container must allow root images")
	}
}

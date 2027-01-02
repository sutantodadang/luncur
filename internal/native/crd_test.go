package native

import (
	"os"
	"reflect"
	"testing"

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
}

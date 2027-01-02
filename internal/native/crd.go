package native

import (
	_ "embed"

	"sigs.k8s.io/yaml"
)

//go:embed application-crd.yaml
var applicationCRD []byte

// CRD returns the Application CustomResourceDefinition manifest.
func CRD() []byte { return applicationCRD }

// CRDJSON returns the CRD as JSON for server-side apply.
func CRDJSON() ([]byte, error) { return yaml.YAMLToJSON(applicationCRD) }

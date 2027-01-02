package native

import (
	_ "embed"

	"sigs.k8s.io/yaml"
)

//go:embed application-crd.yaml
var applicationCRD []byte

//go:embed release-crd.yaml
var releaseCRD []byte

// CRD returns the Application CustomResourceDefinition manifest.
func CRD() []byte { return applicationCRD }

// CRDJSON returns the CRD as JSON for server-side apply.
func CRDJSON() ([]byte, error) { return yaml.YAMLToJSON(applicationCRD) }

// ReleaseCRD returns the Release CustomResourceDefinition manifest.
func ReleaseCRD() []byte { return releaseCRD }

// ReleaseCRDJSON returns the Release CRD as JSON for server-side apply.
func ReleaseCRDJSON() ([]byte, error) { return yaml.YAMLToJSON(releaseCRD) }

package native

import _ "embed"

//go:embed application-crd.yaml
var applicationCRD []byte

// CRD returns the Application CustomResourceDefinition manifest.
func CRD() []byte { return applicationCRD }

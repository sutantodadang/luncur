package nativebuild

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"

	"github.com/sutantodadang/luncur/internal/native"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
)

type SubmitOptions struct {
	Namespace string
	GitHost   string
	Spec      Spec
	Attempt   string
	Apply     bool
}

type SubmitResult struct {
	Namespace string    `json:"namespace"`
	Name      string    `json:"name"`
	UID       types.UID `json:"uid,omitempty"`
	Existing  bool      `json:"existing"`
	DryRun    bool      `json:"dryRun"`
}

// SubmitBuild is an idempotent create-only ingress for a trusted CI runner.
// Kubernetes admission remains authoritative; the controller independently
// validates its configured Git host. No webhook listener or event database
// is required, and submitters cannot publish or promote Releases.
func SubmitBuild(ctx context.Context, client dynamic.Interface, o SubmitOptions) (SubmitResult, error) {
	var out SubmitResult
	if client == nil || len(validation.IsDNS1123Label(o.Namespace)) != 0 ||
		len(validation.IsDNS1123Subdomain(o.GitHost)) != 0 ||
		(o.Attempt != "" && len(validation.IsDNS1123Label(o.Attempt)) != 0) {
		return out, fmt.Errorf("valid namespace, approved Git host and optional DNS-label attempt are required")
	}
	spec, err := validateSpec(o.Spec, o.GitHost)
	if err != nil {
		return out, err
	}
	// Include the exact normalized spec and an explicit optional retry
	// identity. Do not use an externally supplied branch, timestamp or
	// mutable webhook payload as the resource identity.
	identity := struct {
		Format  string `json:"format"`
		Spec    Spec   `json:"spec"`
		Attempt string `json:"attempt"`
	}{"luncur.build-submit/v1", spec, o.Attempt}
	raw, err := json.Marshal(identity)
	if err != nil {
		return out, err
	}
	sum := sha256.Sum256(raw)
	name := fmt.Sprintf("ci-%x", sum[:20])
	m, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&spec)
	if err != nil {
		return out, err
	}
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": native.APIVersion, "kind": Kind,
		"metadata": map[string]any{
			"name": name, "namespace": o.Namespace,
			"annotations": map[string]any{native.Group + "/submission-id": fmt.Sprintf("%x", sum[:])},
		},
		"spec": m,
	}}
	createOptions := metav1.CreateOptions{FieldManager: "luncur-native-build-submit", FieldValidation: metav1.FieldValidationStrict}
	if !o.Apply {
		createOptions.DryRun = []string{metav1.DryRunAll}
	}
	builds := client.Resource(BuildGVR).Namespace(o.Namespace)
	result, err := builds.Create(ctx, obj, createOptions)
	if err == nil {
		return SubmitResult{Namespace: o.Namespace, Name: result.GetName(), UID: result.GetUID(), DryRun: !o.Apply}, nil
	}
	if !apierrors.IsAlreadyExists(err) {
		return out, fmt.Errorf("submit Build %s/%s: %w; inspect that exact name if create outcome is uncertain", o.Namespace, name, err)
	}
	// Duplicate delivery is harmless while the immutable Build is retained.
	// A colliding foreign Build must not be adopted or patched.
	result, err = builds.Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return out, err
	}
	existing, err := decodeSpec(result, o.GitHost)
	if err != nil || existing != spec || result.GetDeletionTimestamp() != nil ||
		result.GetAnnotations()[native.Group+"/submission-id"] != fmt.Sprintf("%x", sum[:]) {
		return out, fmt.Errorf("existing Build %s/%s does not match this immutable submission", o.Namespace, name)
	}
	return SubmitResult{Namespace: o.Namespace, Name: name, UID: result.GetUID(), Existing: true, DryRun: !o.Apply}, nil
}

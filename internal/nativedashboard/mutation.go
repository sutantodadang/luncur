package nativedashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/sutantodadang/luncur/internal/native"
	authzv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	mutationTimeout = 12 * time.Second
	maxMutationBody = 32 << 10
)

// Mutations intentionally do not have an informer or privileged client.
// Read and patch the exact scoped CRD through the same user-only transport
// used for self-reviews; the Kubernetes API makes the final write decision.
type mutations struct {
	access    *teamAccess
	namespace string
	origin    string
	slots     chan struct{}
}

func newMutations(access *teamAccess, origin string) (*mutations, error) {
	for _, r := range access.scope {
		if r.gvr == native.ApplicationGVR {
			return &mutations{access: access, namespace: r.source.Namespace, origin: origin, slots: make(chan struct{}, 8)}, nil
		}
	}
	return nil, fmt.Errorf("mutation mode requires an Application watch scope")
}

type editState struct {
	UID             string             `json:"uid"`
	ResourceVersion string             `json:"resourceVersion"`
	Replicas        int64              `json:"replicas"`
	Autoscaling     bool               `json:"autoscaling"`
	Scheduled       bool               `json:"scheduled,omitempty"`
	Image           string             `json:"image"`
	Release         *native.ReleaseRef `json:"release,omitempty"`
	ConfigMapRefs   []string           `json:"configMapRefs"`
	SecretRefs      []string           `json:"secretRefs"`
}

type mutationRequest struct {
	UID             string             `json:"uid"`
	ResourceVersion string             `json:"resourceVersion"`
	Action          string             `json:"action"`
	Replicas        *int64             `json:"replicas,omitempty"`
	Image           *string            `json:"image,omitempty"`
	Release         *native.ReleaseRef `json:"release,omitempty"`
	ConfigMapRefs   *[]string          `json:"configMapRefs,omitempty"`
	SecretRefs      *[]string          `json:"secretRefs,omitempty"`
}

func validIdentity(s string) bool {
	return s != "" && len(s) <= 256 && strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) == -1
}

func validRefs(refs []string) bool {
	if len(refs) > 32 {
		return false
	}
	seen := make(map[string]bool, len(refs))
	for _, name := range refs {
		if len(validation.IsDNS1123Subdomain(name)) != 0 || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

// Validate the closed action union before any cluster request. User input is
// never interpreted as a Kubernetes patch, resource path, or arbitrary spec.
func (q mutationRequest) valid() bool {
	if !validIdentity(q.UID) || !validIdentity(q.ResourceVersion) {
		return false
	}
	refs := q.ConfigMapRefs != nil || q.SecretRefs != nil
	switch q.Action {
	case "scale":
		return q.Replicas != nil && *q.Replicas >= 0 && *q.Replicas <= 1000 && q.Image == nil && q.Release == nil && !refs
	case "environment":
		return q.Replicas == nil && q.Image == nil && q.Release == nil && q.ConfigMapRefs != nil && q.SecretRefs != nil &&
			validRefs(*q.ConfigMapRefs) && validRefs(*q.SecretRefs)
	case "image":
		return q.Replicas == nil && q.Image != nil && *q.Image != "" && len(*q.Image) <= 512 && q.Release == nil && !refs &&
			!strings.Contains(*q.Image, "://") && !strings.ContainsAny(*q.Image, "?#") &&
			strings.IndexFunc(*q.Image, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) == -1
	case "release":
		return q.Replicas == nil && q.Image == nil && q.Release != nil && !refs &&
			len(validation.IsDNS1123Subdomain(q.Release.Name)) == 0 && validIdentity(string(q.Release.UID)) && len(q.Release.UID) <= 128
	default:
		return false
	}
}

func editableState(app *unstructured.Unstructured) (editState, bool) {
	result := editState{UID: string(app.GetUID()), ResourceVersion: app.GetResourceVersion(), Replicas: 1,
		ConfigMapRefs: []string{}, SecretRefs: []string{}}
	if !validIdentity(result.UID) || !validIdentity(result.ResourceVersion) || app.GetDeletionTimestamp() != nil {
		return result, false
	}
	if n, found, err := unstructured.NestedInt64(app.Object, "spec", "replicas"); err != nil {
		return result, false
	} else if found {
		result.Replicas = n
	}
	kind, _, _ := unstructured.NestedString(app.Object, "spec", "kind")
	result.Scheduled = kind == "cron"
	_, result.Autoscaling, _ = unstructured.NestedFieldNoCopy(app.Object, "spec", "scaling")
	result.Image, _, _ = unstructured.NestedString(app.Object, "spec", "image")
	if ref, found, err := unstructured.NestedStringMap(app.Object, "spec", "releaseRef"); err != nil {
		return result, false
	} else if found {
		result.Release = &native.ReleaseRef{Name: ref["name"], UID: types.UID(ref["uid"])}
	}
	for _, item := range []struct {
		field string
		dst   *[]string
	}{
		{"configMapRefs", &result.ConfigMapRefs}, {"secretRefs", &result.SecretRefs},
	} {
		values, found, err := unstructured.NestedStringSlice(app.Object, "spec", item.field)
		if err != nil {
			return result, false
		}
		if found && values != nil {
			*item.dst = values
		}
	}
	return result, true
}

// Fixed paths, verified TLS, redirects disabled and no SA credential fallback.
// Kubernetes errors are deliberately reduced to statuses, never forwarded as
// raw API responses (admission messages may include sensitive values).
func (m *mutations) resource(ctx context.Context, token, method, collection, name string, payload []byte) (*unstructured.Unstructured, int) {
	path := "/apis/" + native.APIVersion + "/namespaces/" + m.namespace + "/" + collection + "/" + name
	req, err := http.NewRequestWithContext(ctx, method, m.access.server.JoinPath(path).String(), bytes.NewReader(payload))
	if err != nil {
		return nil, http.StatusServiceUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if method == http.MethodPatch {
		req.Header.Set("Content-Type", "application/merge-patch+json")
		query := req.URL.Query()
		query.Set("fieldManager", "luncur-native-dashboard")
		req.URL.RawQuery = query.Encode()
	}
	resp, err := m.access.client.Do(req)
	if err != nil {
		return nil, http.StatusServiceUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		var object unstructured.Unstructured
		if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&object); err == nil &&
			object.GetName() == name && object.GetNamespace() == m.namespace {
			return &object, http.StatusOK
		}
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity:
		return nil, resp.StatusCode
	case http.StatusBadRequest:
		return nil, http.StatusUnprocessableEntity
	}
	return nil, http.StatusServiceUnavailable
}

func (m *mutations) canEdit(ctx context.Context, token, name string) int {
	request := authzv1.SelfSubjectAccessReview{
		TypeMeta: metav1.TypeMeta{APIVersion: "authorization.k8s.io/v1", Kind: "SelfSubjectAccessReview"},
		Spec: authzv1.SelfSubjectAccessReviewSpec{ResourceAttributes: &authzv1.ResourceAttributes{
			Namespace: m.namespace, Group: native.Group, Version: native.Version, Resource: "applications", Verb: "patch", Name: name,
		}},
	}
	var result authzv1.SelfSubjectAccessReview
	if status := m.access.review(ctx, token, "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", &request, &result); status != http.StatusOK {
		return status
	}
	if result.Status.EvaluationError != "" {
		return http.StatusServiceUnavailable
	}
	if !result.Status.Allowed || result.Status.Denied {
		return http.StatusForbidden
	}
	return http.StatusOK
}

func mutationError(w http.ResponseWriter, status int) {
	message := "Kubernetes is unavailable or the write outcome is unknown. Reopen the editor and inspect current state before retrying."
	switch status {
	case http.StatusBadRequest:
		message = "Invalid action or input. Use the controls in the editor."
	case http.StatusUnauthorized:
		w.Header().Set("WWW-Authenticate", "Bearer")
		message = "Authentication expired. Sign in again."
	case http.StatusForbidden:
		message = "Kubernetes denied access. Check your namespace and Application permissions."
	case http.StatusNotFound:
		message = "The selected resource no longer exists. Reopen the editor."
	case http.StatusConflict:
		message = "The resource changed, is terminating, or uses autoscaling. Reopen the editor and review the latest desired state."
	case http.StatusUnprocessableEntity:
		message = "Kubernetes rejected the requested state. Review the input and admission policy."
	case http.StatusServiceUnavailable:
		w.Header().Set("Retry-After", "3")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

func (m *mutations) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	name := r.PathValue("name")
	if len(name) > 55 || len(validation.IsDNS1035Label(name)) != 0 || r.URL.RawQuery != "" {
		mutationError(w, http.StatusBadRequest)
		return
	}
	var request mutationRequest
	if r.Method == http.MethodPost {
		// A bearer-injecting gateway also has a browser cookie. Require
		// exact Origin AND non-simple JSON for every write, not just Host.
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != m.origin || len(r.Header.Values("Content-Type")) != 1 || err != nil || media != "application/json" {
			mutationError(w, http.StatusForbidden)
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMutationBody))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil || decoder.Decode(new(any)) != io.EOF || !request.valid() {
			mutationError(w, http.StatusBadRequest)
			return
		}
	}
	token := bearer(r)
	if token == "" {
		mutationError(w, http.StatusUnauthorized)
		return
	}
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	default:
		mutationError(w, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), mutationTimeout)
	defer cancel()
	if status := m.access.authorize(ctx, token); status != http.StatusOK {
		mutationError(w, status)
		return
	}
	// The editor permission check is only a UI convenience; a successful
	// SelfSubjectAccessReview is NEVER used in place of the real PATCH check.
	if r.Method == http.MethodGet {
		if status := m.canEdit(ctx, token, name); status != http.StatusOK {
			mutationError(w, status)
			return
		}
	}
	app, status := m.resource(ctx, token, http.MethodGet, "applications", name, nil)
	if status != http.StatusOK {
		mutationError(w, status)
		return
	}
	current, ok := editableState(app)
	if !ok {
		mutationError(w, http.StatusConflict)
		return
	}
	if r.Method == http.MethodGet {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(current)
		return
	}
	if current.UID != request.UID || current.ResourceVersion != request.ResourceVersion {
		mutationError(w, http.StatusConflict)
		return
	}
	spec := make(map[string]any)
	switch request.Action {
	case "scale":
		if current.Autoscaling || current.Scheduled {
			mutationError(w, http.StatusConflict)
			return
		}
		spec["replicas"] = *request.Replicas
	case "environment":
		spec["configMapRefs"] = *request.ConfigMapRefs
		spec["secretRefs"] = *request.SecretRefs
	case "image":
		spec["image"] = *request.Image
		spec["releaseRef"] = nil
	case "release":
		release, status := m.resource(ctx, token, http.MethodGet, "releases", request.Release.Name, nil)
		if status != http.StatusOK {
			mutationError(w, status)
			return
		}
		if release.GetUID() != request.Release.UID || release.GetDeletionTimestamp() != nil {
			mutationError(w, http.StatusConflict)
			return
		}
		spec["image"] = nil
		spec["releaseRef"] = request.Release
	}
	// The exact version seen by the user is also included in the patch to
	// close the race between the live GET and write. Never retry or overwrite
	// concurrent edits; only mutate the selected fields, not the full spec.
	payload, err := json.Marshal(map[string]any{
		"metadata": map[string]string{"uid": request.UID, "resourceVersion": request.ResourceVersion},
		"spec":     spec,
	})
	if err != nil {
		mutationError(w, http.StatusServiceUnavailable)
		return
	}
	_, status = m.resource(ctx, token, http.MethodPatch, "applications", name, payload)
	if status != http.StatusOK {
		mutationError(w, status)
		return
	}
	// No synthetic cache write or success rollout assumption. The shared
	// Kubernetes watch publishes the authoritative observed state.
	w.WriteHeader(http.StatusNoContent)
}

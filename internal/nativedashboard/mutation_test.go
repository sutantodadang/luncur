package nativedashboard

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sutantodadang/luncur/internal/native"
	authnv1 "k8s.io/api/authentication/v1"
	authzv1 "k8s.io/api/authorization/v1"
)

const mutationPath = "/api/applications/private/mutation"

// This fixture tests the actual HTTP integration and user credentials, not a
// fake dashboard writer. Real API-server patch semantics are covered in Kind.
type mutationFixture struct {
	mu       sync.Mutex
	app      map[string]any
	release  map[string]any
	version  int
	attempts int
	writes   int
	reject   int
	last     map[string]any
	changed  func(map[string]any)
}

func newMutationFixture() *mutationFixture {
	return &mutationFixture{
		version: 1,
		app: map[string]any{
			"apiVersion": native.APIVersion, "kind": native.Kind,
			"metadata": map[string]any{"name": "private", "namespace": "apps", "uid": "uid", "resourceVersion": "1", "annotations": map[string]any{"raw": "NEVER_LEAK"}},
			"spec":     map[string]any{"image": "registry.example.com/app:v1", "port": 8080, "replicas": 1, "configMapRefs": []string{"settings"}, "secretRefs": []string{"credential"}, "imagePullSecrets": []string{"registry"}},
			"status":   map[string]any{"message": "NEVER_LEAK"},
		},
		release: map[string]any{"apiVersion": native.APIVersion, "kind": native.ReleaseKind,
			"metadata": map[string]any{"name": "v1", "namespace": "apps", "uid": "release-uid", "resourceVersion": "1"},
			"spec":     map[string]any{"image": "registry.example.com/app@sha256:" + strings.Repeat("a", 64)}},
	}
}

func (f *mutationFixture) handler(t *testing.T) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if token == "reader-service-account" || r.Header.Get("Impersonate-User") != "" || r.Header.Get("X-Forwarded-User") != "" {
			t.Error("mutation used reader, impersonation or forwarded identity")
			w.WriteHeader(500)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if token == "expired" || token == "" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/apis/authentication.k8s.io/v1/selfsubjectreviews":
			_ = json.NewEncoder(w).Encode(authnv1.SelfSubjectReview{Status: authnv1.SelfSubjectReviewStatus{UserInfo: authnv1.UserInfo{Username: "oidc:user", Groups: []string{"system:authenticated"}}}})
		case "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews":
			var review authzv1.SelfSubjectAccessReview
			if err := json.NewDecoder(r.Body).Decode(&review); err != nil || review.Spec.ResourceAttributes == nil {
				t.Error("missing review attributes")
				w.WriteHeader(400)
				return
			}
			a := review.Spec.ResourceAttributes
			if a.Verb == "patch" && (a.Name != "private" || a.Namespace != "apps" || a.Resource != "applications") {
				t.Errorf("unexpected patch review scope: %+v", a)
			}
			review.Status.Allowed = token != "no-scope" && (a.Verb != "patch" || token != "viewer")
			_ = json.NewEncoder(w).Encode(review)
		case "/apis/luncur.dev/v1alpha1/namespaces/apps/applications/private":
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(f.app)
				return
			}
			if r.Method != http.MethodPatch || r.Header.Get("Content-Type") != "application/merge-patch+json" ||
				r.URL.Query().Get("fieldManager") != "luncur-native-dashboard" {
				t.Errorf("unexpected API mutation: %s %+v", r.Method, r.URL)
				w.WriteHeader(400)
				return
			}
			f.attempts++
			if token == "viewer" || token == "write-revoked" {
				w.WriteHeader(403)
				_, _ = w.Write([]byte("NEVER_LEAK admission details"))
				return
			}
			if f.reject != 0 {
				w.WriteHeader(f.reject)
				return
			}
			var patch map[string]any
			if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			meta, ok := patch["metadata"].(map[string]any)
			oldMeta := f.app["metadata"].(map[string]any)
			if !ok || len(meta) != 2 || meta["uid"] != oldMeta["uid"] || meta["resourceVersion"] != oldMeta["resourceVersion"] {
				w.WriteHeader(409)
				return
			}
			if len(patch) != 2 {
				t.Errorf("unexpected root patch: %+v", patch)
			}
			spec := f.app["spec"].(map[string]any)
			for k, v := range patch["spec"].(map[string]any) {
				switch k {
				case "replicas", "image", "releaseRef", "configMapRefs", "secretRefs":
				default:
					t.Errorf("unexpected patch field %s", k)
				}
				if v == nil {
					delete(spec, k)
				} else {
					spec[k] = v
				}
			}
			f.version++
			oldMeta["resourceVersion"] = fmt.Sprint(f.version)
			f.writes++
			f.last = patch
			if f.changed != nil {
				f.changed(f.app)
			}
			_ = json.NewEncoder(w).Encode(f.app)
		case "/apis/luncur.dev/v1alpha1/namespaces/apps/releases/v1":
			if r.Method != http.MethodGet {
				t.Error("release mutation not allowed")
				w.WriteHeader(405)
				return
			}
			_ = json.NewEncoder(w).Encode(f.release)
		default:
			t.Errorf("unexpected API path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	})
}

func mutationHTTP(handler http.Handler, method, path, token, origin, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, testOrigin+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("X-Forwarded-User", "admin")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	return w
}

func TestNativeDashboardMutationActions(t *testing.T) {
	f := newMutationFixture()
	api := httptest.NewTLSServer(f.handler(t))
	defer api.Close()
	d := testTeamDashboard()
	defer d.hub.close()
	handler, err := d.TeamMutationHandler(testOrigin, testConfig(api))
	if err != nil {
		t.Fatal(err)
	}
	root := mutationHTTP(handler, "GET", "/", "editor", "", "", "")
	if root.Code != 200 || !strings.Contains(root.Body.String(), `data-mutations="true"`) {
		t.Fatal("mutation mode not advertised")
	}
	edit := mutationHTTP(handler, "GET", mutationPath, "editor", "", "", "")
	if edit.Code != 200 || strings.Contains(edit.Body.String(), "NEVER_LEAK") || strings.Contains(edit.Body.String(), "imagePullSecrets") ||
		!strings.Contains(edit.Body.String(), `"configMapRefs":["settings"]`) || !strings.Contains(edit.Body.String(), `"secretRefs":["credential"]`) {
		t.Fatalf("unexpected edit state: %d %s", edit.Code, edit.Body.String())
	}
	post := func(version, action, fields string, want int) {
		t.Helper()
		body := fmt.Sprintf(`{"uid":"uid","resourceVersion":%q,"action":%q,%s}`, version, action, fields)
		res := mutationHTTP(handler, "POST", mutationPath, "editor", testOrigin, "application/json", body)
		if res.Code != want {
			t.Fatalf("%s: %d want %d: %s", action, res.Code, want, res.Body.String())
		}
		if strings.Contains(res.Body.String(), "NEVER_LEAK") {
			t.Fatal("raw upstream details leaked")
		}
	}
	post("1", "scale", `"replicas":0`, 204)
	post("1", "scale", `"replicas":3`, 409)
	post("2", "environment", `"configMapRefs":["new-config"],"secretRefs":[]`, 204)
	post("3", "release", `"release":{"name":"v1","uid":"wrong"}`, 409)
	post("3", "release", `"release":{"name":"v1","uid":"release-uid"}`, 204)
	post("4", "image", `"image":"registry.example.com/app:v2"`, 204)
	f.mu.Lock()
	spec := f.app["spec"].(map[string]any)
	if f.writes != 4 || spec["replicas"] != float64(0) || spec["port"] != 8080 || spec["image"] != "registry.example.com/app:v2" ||
		spec["releaseRef"] != nil || len(spec["secretRefs"].([]any)) != 0 || spec["imagePullSecrets"].([]string)[0] != "registry" {
		t.Errorf("incorrect targeted patch: %+v (writes=%d)", spec, f.writes)
	}
	spec["scaling"] = map[string]any{"minReplicas": 1, "maxReplicas": 3, "targetCPU": 80}
	f.mu.Unlock()
	post("5", "scale", `"replicas":2`, 409)
	f.mu.Lock()
	delete(spec, "scaling")
	f.reject = 409
	f.mu.Unlock()
	post("5", "scale", `"replicas":2`, 409) // changed between live GET and PATCH
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writes != 4 || f.attempts != 5 {
		t.Fatalf("conflict was retried or committed: %d attempts, %d writes", f.attempts, f.writes)
	}
}

func TestNativeDashboardMutationRejections(t *testing.T) {
	f := newMutationFixture()
	api := httptest.NewTLSServer(f.handler(t))
	defer api.Close()
	d := testTeamDashboard()
	defer d.hub.close()
	handler, err := d.TeamMutationHandler(testOrigin, testConfig(api))
	if err != nil {
		t.Fatal(err)
	}
	const valid = `{"uid":"uid","resourceVersion":"1","action":"scale","replicas":2}`
	for _, tc := range []struct {
		name, token, origin, media, body string
		want                             int
	}{
		{"missing token", "", testOrigin, "application/json", valid, 401},
		{"expired", "expired", testOrigin, "application/json", valid, 401},
		{"no dashboard scope", "no-scope", testOrigin, "application/json", valid, 403},
		{"no Origin", "editor", "", "application/json", valid, 403},
		{"cross origin", "editor", "https://evil.example", "application/json", valid, 403},
		{"simple content type", "editor", testOrigin, "text/plain", valid, 403},
		{"wrong uid", "editor", testOrigin, "application/json", strings.Replace(valid, `"uid":"uid"`, `"uid":"other"`, 1), 409},
		{"unknown fields", "editor", testOrigin, "application/json", strings.TrimSuffix(valid, "}") + `,"namespace":"other"}`, 400},
		{"trailing JSON", "editor", testOrigin, "application/json", valid + "{}", 400},
		{"oversize", "editor", testOrigin, "application/json", valid + strings.Repeat(" ", maxMutationBody), 400},
		{"replica bound", "editor", testOrigin, "application/json", strings.Replace(valid, "2}", "1001}", 1), 400},
		{"two actions", "editor", testOrigin, "application/json", strings.TrimSuffix(valid, "}") + `,"image":"nginx"}`, 400},
		{"viewer", "viewer", testOrigin, "application/json", valid, 403},
		{"revoked write", "write-revoked", testOrigin, "application/json", valid, 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := mutationHTTP(handler, "POST", mutationPath, tc.token, tc.origin, tc.media, tc.body)
			if w.Code != tc.want || strings.Contains(w.Body.String(), "NEVER_LEAK") {
				t.Fatalf("status %d want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
	if w := mutationHTTP(handler, "GET", mutationPath, "viewer", "", "", ""); w.Code != 403 {
		t.Fatalf("viewer offered an editor: %d", w.Code)
	}
	readOnly, err := d.TeamHandler(testOrigin, testConfig(api))
	if err != nil {
		t.Fatal(err)
	}
	if w := mutationHTTP(readOnly, "POST", mutationPath, "editor", testOrigin, "application/json", valid); w.Code != 404 && w.Code != 405 {
		t.Fatalf("read-only route exposed: %d", w.Code)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writes != 0 || f.attempts != 2 {
		t.Fatalf("unauthorized or invalid request wrote state: %d/%d", f.attempts, f.writes)
	}
}

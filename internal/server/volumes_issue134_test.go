package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/secret"
	"github.com/sutantodadang/luncur/internal/store"
)

func kubeServerReacting(t *testing.T, react func(ktesting.Action) (bool, runtime.Object, error)) (*httptestServer, *store.Store, *[]string) {
	t.Helper()
	st := newTestStore(t)
	scheme := runtime.NewScheme()
	dyn := dynamicfake.NewSimpleDynamicClient(scheme)
	var actions []string
	dyn.PrependReactor("*", "*", func(a ktesting.Action) (bool, runtime.Object, error) {
		actions = append(actions, a.GetVerb()+" "+a.GetResource().Resource)
		if react != nil {
			if handled, obj, err := react(a); handled {
				return true, obj, err
			}
		}
		return true, nil, nil
	})
	sealer, err := secret.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	srv := newHTTPTest(t, Deps{Store: st, Kube: kube.NewFromDynamic(dyn), Sealer: sealer, ExternalIP: "1.2.3.4"})
	return srv, st, &actions
}

func seedVolumeTestApp(t *testing.T, srv *httptestServer, st *store.Store) string {
	t.Helper()
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"api","port":3000}`).Body.Close()
	return admin
}

func pvcObject(name, storage string) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1",
		"kind":       "PersistentVolumeClaim",
		"metadata":   map[string]any{"name": name, "namespace": "web"},
		"spec": map[string]any{
			"resources": map[string]any{"requests": map[string]any{"storage": storage}},
		},
	}}
}

func TestVolumeEditInPlaceAppliesWithoutDeletingPVC(t *testing.T) {
	t.Parallel()
	srv, st, actions := kubeServer(t)
	admin := seedVolumeTestApp(t, srv, st)
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps/api/deploy", admin, `{"image":"nginx:1"}`).Body.Close()
	resp := doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps/api/volumes", admin, `{"name":"db","path":"/data","size_gb":2}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add volume: want 201, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	*actions = nil
	resp = doAuthed(t, "PATCH", srv.URL+"/v1/projects/web/apps/api/volumes/db", admin, `{"path":"/var/lib/postgresql/data"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("edit volume: want 200, got %d", resp.StatusCode)
	}
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if out["name"] != "db" || out["path"] != "/var/lib/postgresql/data" || out["size_gb"] != float64(2) {
		t.Fatalf("edit response: %v", out)
	}
	joined := strings.Join(*actions, ",")
	if strings.Contains(joined, "delete persistentvolumeclaims") {
		t.Fatalf("edit must not delete PVC: %s", joined)
	}
	if !strings.Contains(joined, "patch persistentvolumeclaims") || !strings.Contains(joined, "patch deployments") {
		t.Fatalf("edit should apply PVC and deployment in place: %s", joined)
	}
	resp = doAuthed(t, "GET", srv.URL+"/v1/projects/web/apps/api/raw", admin, "")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(body), "mountPath: /var/lib/postgresql/data") {
		t.Fatalf("rendered manifest missing new mount path:\n%s", body)
	}
}

func TestVolumeAddRejectsExistingPVCSizeMismatch(t *testing.T) {
	t.Parallel()
	srv, st, actions := kubeServerReacting(t, func(a ktesting.Action) (bool, runtime.Object, error) {
		if a.GetVerb() == "get" && a.GetResource().Resource == "persistentvolumeclaims" {
			return true, pvcObject("api-db", "10Gi"), nil
		}
		return false, nil, nil
	})
	admin := seedVolumeTestApp(t, srv, st)
	*actions = nil
	resp := doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps/api/volumes", admin, `{"name":"db","path":"/data","size_gb":20}`)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("add over existing mismatched PVC: want 409, got %d: %s", resp.StatusCode, body)
	}
	for _, want := range []string{"10GB", "20GB", "purge"} {
		if !strings.Contains(string(body), want) {
			t.Fatalf("error %q missing %q", body, want)
		}
	}
	vols, err := st.ListVolumes(appID(t, st, "web", "api"))
	if err != nil || len(vols) != 0 {
		t.Fatalf("failed add must leave no volume row: %+v %v", vols, err)
	}
	if joined := strings.Join(*actions, ","); strings.Contains(joined, "patch persistentvolumeclaims") {
		t.Fatalf("mismatched add must not apply PVC: %s", joined)
	}
}

func TestVolumeApplyFailureRollsBackRow(t *testing.T) {
	t.Parallel()
	failDeploy := false
	srv, st, actions := kubeServerReacting(t, func(a ktesting.Action) (bool, runtime.Object, error) {
		if failDeploy && a.GetVerb() == "patch" && a.GetResource().Resource == "deployments" {
			return true, nil, errors.New("injected deployment apply failure")
		}
		return false, nil, nil
	})
	admin := seedVolumeTestApp(t, srv, st)
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps/api/deploy", admin, `{"image":"nginx:1"}`).Body.Close()
	failDeploy = true

	resp := doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps/api/volumes", admin, `{"name":"db","path":"/data","size_gb":2}`)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("failed add apply: want 502, got %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "injected deployment apply failure") {
		t.Fatalf("apply error not surfaced: %s", body)
	}
	vols, err := st.ListVolumes(appID(t, st, "web", "api"))
	if err != nil || len(vols) != 0 {
		t.Fatalf("failed add apply must roll back row: %+v %v", vols, err)
	}

	// Seed a real row with apply disabled, then make remove fail its apply.
	failDeploy = false
	resp = doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps/api/volumes", admin, `{"name":"db","path":"/data","size_gb":2}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("seed add: want 201, got %d", resp.StatusCode)
	}
	resp.Body.Close()

	failDeploy = true
	*actions = nil
	resp = doAuthed(t, "PATCH", srv.URL+"/v1/projects/web/apps/api/volumes/db", admin, `{"path":"/new"}`)
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("failed edit apply: want 502, got %d: %s", resp.StatusCode, body)
	}
	vols, _ = st.ListVolumes(appID(t, st, "web", "api"))
	if len(vols) != 1 || vols[0].Path != "/data" {
		t.Fatalf("failed edit apply must roll back path: %+v", vols)
	}

	resp = doAuthed(t, "DELETE", srv.URL+"/v1/projects/web/apps/api/volumes/db", admin, "")
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("failed remove apply: want 502, got %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "injected deployment apply failure") {
		t.Fatalf("remove apply error not surfaced: %s", body)
	}
	vols, _ = st.ListVolumes(appID(t, st, "web", "api"))
	if len(vols) != 1 || vols[0].Name != "db" {
		t.Fatalf("failed remove apply must roll back row: %+v", vols)
	}
}

func TestVolumeSyncStillRunsAfterFailedLatestDeployment(t *testing.T) {
	t.Parallel()
	srv, st, actions := kubeServer(t)
	admin := seedVolumeTestApp(t, srv, st)
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps/api/deploy", admin, `{"image":"nginx:1"}`).Body.Close()
	resp := doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps/api/volumes", admin, `{"name":"db","path":"/data","size_gb":2}`)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add volume: %d", resp.StatusCode)
	}
	resp.Body.Close()
	if _, err := st.CreateDeployment(appID(t, st, "web", "api"), "failed", "nginx:1", 0); err != nil {
		t.Fatal(err)
	}
	*actions = nil
	resp = doAuthed(t, "PATCH", srv.URL+"/v1/projects/web/apps/api/volumes/db", admin, `{"path":"/new"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("edit after failed deploy: want 200, got %d", resp.StatusCode)
	}
	resp.Body.Close()
	if joined := strings.Join(*actions, ","); !strings.Contains(joined, "patch deployments") {
		t.Fatalf("volume edit after failed deploy did not sync: %s", joined)
	}
}

func TestUIVolumeEditFormAndHint(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"proj"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps", admin, `{"name":"web","port":3000}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps/web/volumes", admin, `{"name":"db","path":"/data","size_gb":2}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)
	getPage := func() string {
		req, _ := http.NewRequest("GET", srv.URL+"/ui/projects/proj/apps/web?tab=data", nil)
		req.AddCookie(ck)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	body := getPage()
	for _, want := range []string{"volumes/update", "PGDATA", "cannot be resized", "immediately redeploys"} {
		if !strings.Contains(body, want) {
			t.Fatalf("data tab missing %q: %s", want, body)
		}
	}
	form := map[string][]string{"name": {"db"}, "path": {"/var/lib/postgresql/data"}, "size_gb": {"2"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/volumes/update", csrfCk, ck, form)
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST volumes/update: want 303, got %d", resp.StatusCode)
	}
	body = getPage()
	if !strings.Contains(body, "/var/lib/postgresql/data") {
		t.Fatalf("edited path not rendered: %s", body)
	}
}

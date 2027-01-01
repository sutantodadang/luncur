package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/mail"
	"github.com/sutantodadang/luncur/internal/store"
)

func TestUILoginFlow(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	if _, err := st.CreateUser("u@example.com", "password123", "member"); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// 1. GET /ui/ without cookie -> 303 Location /ui/login
	resp1, err := client.Get(srv.URL + "/ui/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp1.Body.Close()
	if resp1.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET /ui/ no cookie: want 303, got %d", resp1.StatusCode)
	}
	if loc := resp1.Header.Get("Location"); loc != "/ui/login" {
		t.Fatalf("GET /ui/ no cookie: want Location /ui/login, got %q", loc)
	}

	// csrf cookie, obtained the way a browser would: load the login page.
	csrfCk := uiCSRF(t, client, srv.URL)

	// 2. POST /ui/login with form email/password + csrf -> 303 Location /ui/, Set-Cookie
	form := url.Values{"email": {"u@example.com"}, "password": {"password123"}}
	resp2 := uiPost(t, client, srv.URL+"/ui/login", csrfCk, nil, form)
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /ui/login: want 303, got %d", resp2.StatusCode)
	}
	if loc := resp2.Header.Get("Location"); loc != "/ui/" {
		t.Fatalf("POST /ui/login: want Location /ui/, got %q", loc)
	}
	var sessionCk *http.Cookie
	for _, c := range resp2.Cookies() {
		if c.Name == "luncur_session" {
			sessionCk = c
		}
	}
	if sessionCk == nil {
		t.Fatal("POST /ui/login: expected Set-Cookie luncur_session")
	}
	if !sessionCk.HttpOnly {
		t.Fatal("session cookie: want HttpOnly")
	}
	if sessionCk.SameSite != http.SameSiteStrictMode {
		t.Fatalf("session cookie: want SameSite=Strict, got %v", sessionCk.SameSite)
	}

	// 3. GET /ui/ with cookie -> 200, body contains "Projects"
	req3, err := http.NewRequest("GET", srv.URL+"/ui/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req3.AddCookie(sessionCk)
	resp3, err := client.Do(req3)
	if err != nil {
		t.Fatal(err)
	}
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/ with cookie: want 200, got %d", resp3.StatusCode)
	}
	body3, err := io.ReadAll(resp3.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body3), "Projects") {
		t.Fatalf("GET /ui/ with cookie: body missing Projects, got: %s", body3)
	}

	// 4. API also accepts the cookie: GET /v1/me with only the cookie -> 200
	req4, err := http.NewRequest("GET", srv.URL+"/v1/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req4.AddCookie(sessionCk)
	resp4, err := client.Do(req4)
	if err != nil {
		t.Fatal(err)
	}
	defer resp4.Body.Close()
	if resp4.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/me with cookie only: want 200, got %d", resp4.StatusCode)
	}
}

func TestUILoginBadPassword(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	if _, err := st.CreateUser("u2@example.com", "password123", "member"); err != nil {
		t.Fatal(err)
	}

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	csrfCk := uiCSRF(t, client, srv.URL)
	form := url.Values{"email": {"u2@example.com"}, "password": {"wrongpass"}}
	resp := uiPost(t, client, srv.URL+"/ui/login", csrfCk, nil, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bad password: want 200, got %d", resp.StatusCode)
	}
	for _, c := range resp.Cookies() {
		if c.Name == "luncur_session" {
			t.Fatal("bad password: unexpected Set-Cookie luncur_session")
		}
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "wrong email or password") {
		t.Fatalf("bad password: body missing error message, got: %s", body)
	}
}

func TestRootRedirectsToUI(t *testing.T) {
	t.Parallel()
	srv, _ := testServer(t)
	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(srv.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("GET /: want 303, got %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/ui/" {
		t.Fatalf("GET /: want Location /ui/, got %q", loc)
	}
}

func TestBearerWinsOverCookie(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	bearerTok := seedUserToken(t, st, "bearer@example.com", "member")
	cookieTok := seedUserToken(t, st, "cookie@example.com", "member")

	req, err := http.NewRequest("GET", srv.URL+"/v1/me", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+bearerTok)
	req.AddCookie(&http.Cookie{Name: "luncur_session", Value: cookieTok})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("want 200, got %d", resp.StatusCode)
	}
	var me struct {
		Email string `json:"email"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&me); err != nil {
		t.Fatal(err)
	}
	if me.Email != "bearer@example.com" {
		t.Fatalf("bearer must win over cookie: got %q", me.Email)
	}
}

// uiSessionCookie mints a session token for a user directly against the
// store (bypassing the /ui/login HTTP round trip) and wraps it as the
// cookie uiPage expects.
func uiSessionCookie(t *testing.T, st *store.Store, userID int64) *http.Cookie {
	t.Helper()
	tok, err := testTokenService(st).CreateSession(context.Background(), userID, "test")
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: sessionCookie, Value: tok}
}

func noRedirectClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// uiCSRF fetches GET /ui/login the way a browser would before submitting any
// /ui/ form, and returns the luncur_csrf cookie it sets. The cookie isn't
// session-bound, so the same value works before and after login.
func uiCSRF(t *testing.T, client *http.Client, base string) *http.Cookie {
	t.Helper()
	resp, err := client.Get(base + "/ui/login")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == csrfCookie {
			return c
		}
	}
	t.Fatalf("GET /ui/login: expected Set-Cookie %s", csrfCookie)
	return nil
}

// uiPost POSTs a url-encoded form carrying the csrf cookie plus a matching
// _csrf field, and the session cookie if given, mirroring a real browser
// submission of a page loaded with uiCSRF's cookie.
func uiPost(t *testing.T, client *http.Client, target string, csrfCk, sessionCk *http.Cookie, form url.Values) *http.Response {
	t.Helper()
	form.Set("_csrf", csrfCk.Value)
	req, err := http.NewRequest("POST", target, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.AddCookie(csrfCk)
	if sessionCk != nil {
		req.AddCookie(sessionCk)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestUIProjectVisibleOnList(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)

	client := noRedirectClient()
	req, err := http.NewRequest("GET", srv.URL+"/ui/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/: want 200, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `/ui/projects/web`) {
		t.Fatalf("GET /ui/: body missing project link, got: %s", body)
	}
}

// TestUICreateAppBuildPath covers the UI create form's build_path field: a
// valid subdirectory persists (verified against the store, since it's not
// exposed via any UI-rendered JSON), and an invalid one is rejected with 400
// before the app is created (mirroring handleUICreateApp's existing
// pre-create validation style: http.Error, not a redirect).
func TestUICreateAppBuildPath(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	doAuthed(t, "POST", srv.URL+"/v1/projects", seedUserToken(t, st, "root@b.co", "admin"), `{"name":"web"}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	form := url.Values{"name": {"api"}, "port": {"3000"}, "build_path": {"backend"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/web/apps", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create with valid build_path: want 303, got %d", resp.StatusCode)
	}

	a, err := st.GetApp(mustProjectID(t, st, "web"), "api")
	if err != nil {
		t.Fatal(err)
	}
	if a.BuildPath != "backend" {
		t.Fatalf("build path: got %q, want %q", a.BuildPath, "backend")
	}

	badForm := url.Values{"name": {"bad"}, "port": {"3000"}, "build_path": {"../escape"}}
	badResp := uiPost(t, client, srv.URL+"/ui/projects/web/apps", csrfCk, ck, badForm)
	defer badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("create with invalid build_path: want 400, got %d", badResp.StatusCode)
	}
	if _, err := st.GetApp(mustProjectID(t, st, "web"), "bad"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("invalid build_path app should not be created, got %v", err)
	}
}

// TestUICreateAppEnv covers the create form's "env" textarea: env vars are
// sealed and stored on create, before any deploy, so an image app boots with
// them present (e.g. postgres needs POSTGRES_PASSWORD on first start). Uses an
// empty image so no deploy is triggered — this exercises just the env path.
func TestUICreateAppEnv(t *testing.T) {
	t.Parallel()
	srv, st, _ := kubeServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	form := url.Values{"name": {"db"}, "port": {"5432"}, "env": {"POSTGRES_PASSWORD=secret\nPOSTGRES_DB=vec"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/web/apps", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create with env: want 303, got %d", resp.StatusCode)
	}

	envResp := doAuthed(t, "GET", srv.URL+"/v1/projects/web/apps/db/env", admin, "")
	var env map[string]string
	json.NewDecoder(envResp.Body).Decode(&env)
	envResp.Body.Close()
	if env["POSTGRES_PASSWORD"] != "secret" || env["POSTGRES_DB"] != "vec" {
		t.Fatalf("env after create: %v", env)
	}
}

// TestUICreateAppInternalCheckbox covers the create form's "internal"
// checkbox: checked persists internal=true on a web app (mirroring
// TestUICreateAppBuildPath's style), and checked with kind=worker is
// rejected with 400 before the app is created.
func TestUICreateAppInternalCheckbox(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	doAuthed(t, "POST", srv.URL+"/v1/projects", seedUserToken(t, st, "root@b.co", "admin"), `{"name":"web"}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	form := url.Values{"name": {"ai"}, "port": {"8001"}, "internal": {"1"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/web/apps", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("create with internal checked: want 303, got %d", resp.StatusCode)
	}

	a, err := st.GetApp(mustProjectID(t, st, "web"), "ai")
	if err != nil {
		t.Fatal(err)
	}
	if !a.Internal {
		t.Fatalf("want internal=true persisted, got %+v", a)
	}

	badForm := url.Values{"name": {"w1"}, "kind": {"worker"}, "internal": {"1"}}
	badResp := uiPost(t, client, srv.URL+"/ui/projects/web/apps", csrfCk, ck, badForm)
	defer badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("create internal worker: want 400, got %d", badResp.StatusCode)
	}
	if _, err := st.GetApp(mustProjectID(t, st, "web"), "w1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("internal worker app should not be created, got %v", err)
	}
}

func TestUIAppVisibleOnProjectPage(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"api","port":3000}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)

	client := noRedirectClient()
	req, err := http.NewRequest("GET", srv.URL+"/ui/projects/web", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/projects/web: want 200, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `/ui/projects/web/apps/api`) {
		t.Fatalf("GET /ui/projects/web: body missing app link, got: %s", body)
	}
}

func TestUIAppDetailShowsStatus(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"api","port":3000}`).Body.Close()
	id := appID(t, st, "web", "api")
	if _, err := st.CreateDeployment(id, "live", "nginx:1", 0); err != nil {
		t.Fatal(err)
	}

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)

	client := noRedirectClient()
	req, err := http.NewRequest("GET", srv.URL+"/ui/projects/web/apps/api", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/projects/web/apps/api: want 200, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	// class="status-live" (the rendered attribute) is distinct from the
	// base stylesheet's ".status-live{...}" CSS rule, which is present on
	// every page regardless of this app's actual status.
	if !strings.Contains(string(body), `class="status-live"`) {
		t.Fatalf("GET /ui/projects/web/apps/api: body missing live status, got: %s", body)
	}
	if !strings.Contains(string(body), "deploys") {
		t.Fatalf("GET /ui/projects/web/apps/api: body missing metrics stats line, got: %s", body)
	}
}

// TestUIScalePersists mirrors TestScaleLiveAppWithoutKube503LeavesReplicasUnchanged's
// setup but with a non-live app, so the nil-kube deps in testServer never
// need a live kube client: POST scale should succeed, persist, and redirect
// with 303.
func TestUIScalePersists(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t) // no kube
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"api","port":3000}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)

	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)
	form := url.Values{"replicas": {"5"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/web/apps/api/scale", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST scale: want 303, got %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/ui/projects/web/apps/api?tab=wire" {
		t.Fatalf("POST scale: want Location /ui/projects/web/apps/api?tab=wire, got %q", loc)
	}

	a, err := st.GetApp(mustProjectID(t, st, "web"), "api")
	if err != nil {
		t.Fatal(err)
	}
	if a.Replicas != 5 {
		t.Fatalf("replicas: want 5, got %d", a.Replicas)
	}
}

// TestUIScaleResourcesPersistAndPrefill posts cpu/memory through the scale
// form, checks they persist, then loads the app page and checks the form
// shows the new values back (value=, pre-filled) rather than a placeholder.
func TestUIScaleResourcesPersistAndPrefill(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t) // no kube
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"api","port":3000}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)

	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)
	form := url.Values{"replicas": {"2"}, "cpu": {"250m"}, "memory": {"256Mi"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/web/apps/api/scale", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST scale: want 303, got %d", resp.StatusCode)
	}

	a, err := st.GetApp(mustProjectID(t, st, "web"), "api")
	if err != nil {
		t.Fatal(err)
	}
	if a.CPUMilli != 250 || a.MemoryMB != 256 {
		t.Fatalf("resources not persisted: %+v", a)
	}

	req, err := http.NewRequest("GET", srv.URL+"/ui/projects/web/apps/api?tab=wire", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	page, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer page.Body.Close()
	body, err := io.ReadAll(page.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `value="250m"`) {
		t.Fatalf("want cpu pre-filled with 250m, got:\n%s", body)
	}
	if !strings.Contains(string(body), `value="256Mi"`) {
		t.Fatalf("want memory pre-filled with 256Mi, got:\n%s", body)
	}
}

// TestUIHealthPersistsAndPrefill posts a health path through the health
// form, checks it persists, then loads the app page and checks the form
// shows the new value back (value=, pre-filled).
func TestUIHealthPersistsAndPrefill(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t) // no kube
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"api","port":3000}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)

	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)
	form := url.Values{"health_path": {"/healthz"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/web/apps/api/health", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST health: want 303, got %d", resp.StatusCode)
	}

	a, err := st.GetApp(mustProjectID(t, st, "web"), "api")
	if err != nil {
		t.Fatal(err)
	}
	if a.HealthPath != "/healthz" {
		t.Fatalf("health path not persisted: %+v", a)
	}

	req, err := http.NewRequest("GET", srv.URL+"/ui/projects/web/apps/api?tab=observe", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	page, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer page.Body.Close()
	body, err := io.ReadAll(page.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `value="/healthz"`) {
		t.Fatalf("want health path pre-filled with /healthz, got:\n%s", body)
	}
}

// TestUIRunCreateNodesFramework is handleUIRunCreate's twin to
// TestRunsAPI's nodes/framework override: the run-now form's nodes/framework
// fields flow through startRun into the created run row.
func TestUIRunCreateNodesFramework(t *testing.T) {
	t.Parallel()
	srv, st, _ := kubeServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"ml"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/ml/apps", admin, `{"name":"train","kind":"job"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/ml/apps/train/deploy", admin, `{"image":"trainer:1"}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	form := url.Values{"nodes": {"3"}, "framework": {"torch"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/ml/apps/train/runs", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ui run-now: want 303, got %d", resp.StatusCode)
	}

	a, err := st.GetApp(mustProjectID(t, st, "ml"), "train")
	if err != nil {
		t.Fatal(err)
	}
	runs, err := st.ListJobRuns(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 {
		t.Fatalf("runs: %+v", runs)
	}
	if runs[0].Nodes != 3 || runs[0].Framework != "torch" {
		t.Fatalf("run nodes/framework: got %d/%q, want 3/torch", runs[0].Nodes, runs[0].Framework)
	}
}

// TestUIRunCreateBadFramework: an unknown framework value on the run-now
// form redirects back to the app page with ?err= (error banner), same idiom
// as handleUIGPUQuota's invalid-quota redirect — no run row is created.
func TestUIRunCreateBadFramework(t *testing.T) {
	t.Parallel()
	srv, st, _ := kubeServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"ml"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/ml/apps", admin, `{"name":"train","kind":"job"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/ml/apps/train/deploy", admin, `{"image":"trainer:1"}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	form := url.Values{"framework": {"mpi"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/ml/apps/train/runs", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ui run-now bad framework: want 303, got %d", resp.StatusCode)
	}
	// The redirect target's ?err= query param is app.html's error-banner
	// slot (see firstNonEmpty/.Warning) — its presence with the validation
	// message is the banner, so this doesn't need to follow the redirect
	// and render the page.
	loc := resp.Header.Get("Location")
	if !strings.Contains(loc, "err=") || !strings.Contains(loc, "unknown+framework") {
		t.Fatalf("want ?err= redirect mentioning unknown framework, got Location %q", loc)
	}

	a, err := st.GetApp(mustProjectID(t, st, "ml"), "train")
	if err != nil {
		t.Fatal(err)
	}
	runs, err := st.ListJobRuns(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 0 {
		t.Fatalf("bad framework must not create a run: %+v", runs)
	}
}

// TestUITrainingDefaultsPersist is handleUITraining's twin to
// TestUIGPUQuota: an admin sets a job app's nodes/framework defaults through
// the Runs card's training-defaults form (303 back to the app page), and the
// reloaded page shows the controls pre-filled with the new values.
func TestUITrainingDefaultsPersist(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t) // no kube: SetAppTraining is store-only
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"ml"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/ml/apps", admin, `{"name":"train","kind":"job"}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	form := url.Values{"nodes": {"4"}, "framework": {"torchrun"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/ml/apps/train/training", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ui set training: want 303, got %d", resp.StatusCode)
	}

	a, err := st.GetApp(mustProjectID(t, st, "ml"), "train")
	if err != nil {
		t.Fatal(err)
	}
	if a.Nodes != 4 || a.Framework != "torchrun" {
		t.Fatalf("training defaults not persisted: %+v", a)
	}

	req, err := http.NewRequest("GET", srv.URL+"/ui/projects/ml/apps/train?tab=jobs", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	page, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer page.Body.Close()
	body, err := io.ReadAll(page.Body)
	if err != nil {
		t.Fatal(err)
	}
	b := string(body)
	if !strings.Contains(b, `value="4"`) {
		t.Fatalf("nodes not pre-filled: %s", b)
	}
	if !strings.Contains(b, `value="torchrun" selected`) {
		t.Fatalf("framework not pre-selected: %s", b)
	}
}

// TestUITrainingDefaultsBadFramework mirrors TestUIRunCreateBadFramework for
// the training-defaults form: an unknown framework redirects with ?err= and
// leaves the app's stored defaults untouched.
func TestUITrainingDefaultsBadFramework(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"ml"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/ml/apps", admin, `{"name":"train","kind":"job"}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	form := url.Values{"nodes": {"2"}, "framework": {"mpi"}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/ml/apps/train/training", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ui set training bad framework: want 303, got %d", resp.StatusCode)
	}
	if !strings.Contains(resp.Header.Get("Location"), "err=") {
		t.Fatalf("want ?err= redirect, got Location %q", resp.Header.Get("Location"))
	}

	a, err := st.GetApp(mustProjectID(t, st, "ml"), "train")
	if err != nil {
		t.Fatal(err)
	}
	if a.Framework != "" {
		t.Fatalf("bad framework must not persist: %+v", a)
	}
}

// TestUIDeployGitAppWithoutKube503 guards the UI git-deploy path when the
// server has no kube client: it must answer 503 (mirroring the API's
// kubernetes_unavailable), NOT silently redirect, and must not create a
// deployment row it could never build.
func TestUIDeployGitAppWithoutKube503(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t) // no kube
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"g","port":8080,"git_url":"https://x/y.git"}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)

	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)
	resp := uiPost(t, client, srv.URL+"/ui/projects/web/apps/g/deploy", csrfCk, ck, url.Values{})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("POST deploy without kube: want 503, got %d", resp.StatusCode)
	}

	if _, err := st.LatestDeployment(appID(t, st, "web", "g")); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("no deployment row must be created, got err=%v", err)
	}
}

func TestUIMemberCannotSeeForeignProject(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()

	member, err := st.CreateUser("m@b.co", "password123", "member")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, member.ID)

	client := noRedirectClient()
	req, err := http.NewRequest("GET", srv.URL+"/ui/projects/web", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /ui/projects/web as non-member: want 404, got %d", resp.StatusCode)
	}
}

func TestUIAppDetailContainsEventSourceScript(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"api","port":3000}`).Body.Close()
	id := appID(t, st, "web", "api")
	if _, err := st.CreateDeployment(id, "live", "nginx:1", 0); err != nil {
		t.Fatal(err)
	}

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)

	client := noRedirectClient()
	req, err := http.NewRequest("GET", srv.URL+"/ui/projects/web/apps/api?tab=observe", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/projects/web/apps/api: want 200, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	bodyStr := string(body)
	if !strings.Contains(bodyStr, "new EventSource") {
		t.Fatalf("app detail page: body missing 'new EventSource', got: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, `id="logs"`) {
		t.Fatalf("app detail page: body missing 'id=\"logs\"', got: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, "log-tail") {
		t.Fatalf("app detail page: body missing 'log-tail', got: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, "log-filter") {
		t.Fatalf("app detail page: body missing 'log-filter', got: %s", bodyStr)
	}
	if !strings.Contains(bodyStr, "tail=") {
		t.Fatalf("app detail page: body missing 'tail=', got: %s", bodyStr)
	}
}

// TestUIDomainAddAndDelete exercises the Domains section end to end: a
// logged-in admin adds a domain via the UI form (303 back to the app page),
// the app page then lists it, and removing it via the delete form makes it
// disappear again.
func TestUIDomainAddAndDelete(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t) // no kube
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"proj"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps", admin, `{"name":"web","port":3000}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	addForm := url.Values{"hostname": {"www.example.com"}}
	addResp := uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/domains", csrfCk, ck, addForm)
	addResp.Body.Close()
	if addResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST domains: want 303, got %d", addResp.StatusCode)
	}

	appPage := func(t *testing.T) string {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+"/ui/projects/proj/apps/web?tab=wire", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(ck)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET app page: want 200, got %d", resp.StatusCode)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	// Look for the hostname inside a table cell rather than as a bare
	// substring: the add-domain form's placeholder text is also
	// "www.example.com" and is present on the page regardless of whether
	// any domain row exists.
	if body := appPage(t); !strings.Contains(body, "<td>www.example.com</td>") {
		t.Fatalf("app page after add: want www.example.com listed, got: %s", body)
	}

	delForm := url.Values{"hostname": {"www.example.com"}}
	delResp := uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/domains/delete", csrfCk, ck, delForm)
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST domains/delete: want 303, got %d", delResp.StatusCode)
	}

	if body := appPage(t); strings.Contains(body, "<td>www.example.com</td>") {
		t.Fatalf("app page after delete: want www.example.com removed, got: %s", body)
	}
}

// TestUIPostRequiresCSRF exercises the double-submit CSRF check on both a
// uiPage-wrapped POST (scale) and the standalone login POST.
func TestUIPostRequiresCSRF(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t) // no kube
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"api","port":3000}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	sessionCk := uiSessionCookie(t, st, u.ID)

	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	scaleURL := srv.URL + "/ui/projects/web/apps/api/scale"
	scalePost := func(csrfField string) *http.Response {
		t.Helper()
		form := url.Values{"replicas": {"3"}}
		if csrfField != "" {
			form.Set("_csrf", csrfField)
		}
		req, err := http.NewRequest("POST", scaleURL, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(sessionCk)
		req.AddCookie(csrfCk)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp
	}

	// 1. No _csrf field -> 403.
	if resp := scalePost(""); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("scale without _csrf: want 403, got %d", resp.StatusCode)
	}

	// 2. Wrong _csrf -> 403.
	if resp := scalePost("wrong"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("scale with wrong _csrf: want 403, got %d", resp.StatusCode)
	}

	// 3. Correct _csrf -> not 403.
	if resp := scalePost(csrfCk.Value); resp.StatusCode == http.StatusForbidden {
		t.Fatalf("scale with correct _csrf: want not 403, got %d", resp.StatusCode)
	}

	// 4. POST /ui/login without _csrf, after GETting /ui/login for the
	// cookie -> 403.
	loginForm := url.Values{"email": {"root@b.co"}, "password": {"pw123456"}}
	loginReq, err := http.NewRequest("POST", srv.URL+"/ui/login", strings.NewReader(loginForm.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	loginReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginReq.AddCookie(csrfCk)
	loginResp, err := client.Do(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	defer loginResp.Body.Close()
	if loginResp.StatusCode != http.StatusForbidden {
		t.Fatalf("login without _csrf: want 403, got %d", loginResp.StatusCode)
	}
}

// TestUIRollback exercises the rollback button on the app detail page: a
// CSRF-correct POST with an explicit deploy_id redirects back to the app
// page, and that page's history table then shows the new row's rollback
// marker. Reuses rollback_test.go's fake-registry + kube-backed fixture,
// adapted for the UI's session-cookie login flow.
func TestUIRollback(t *testing.T) {
	t.Parallel()
	registryHost := fakeRegistry(t, "proj/web:1", "proj/web:2")
	srv, st := rollbackServer(t, registryHost)

	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"proj"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps", admin, `{"name":"web","port":8080}`).Body.Close()

	id := appID(t, st, "proj", "web")
	d1, err := st.CreateDeployment(id, "live", registryHost+"/proj/web:1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateDeployment(id, "live", registryHost+"/proj/web:2", 0); err != nil {
		t.Fatal(err)
	}

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	form := url.Values{"deploy_id": {d1.ID}}
	resp := uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/rollback", csrfCk, ck, form)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST rollback: want 303, got %d", resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); loc != "/ui/projects/proj/apps/web?tab=ship" {
		t.Fatalf("POST rollback: want Location /ui/projects/proj/apps/web, got %q", loc)
	}

	req, err := http.NewRequest("GET", srv.URL+"/ui/projects/proj/apps/web?tab=ship", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	appResp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer appResp.Body.Close()
	if appResp.StatusCode != http.StatusOK {
		t.Fatalf("GET app page after rollback: want 200, got %d", appResp.StatusCode)
	}
	body, err := io.ReadAll(appResp.Body)
	if err != nil {
		t.Fatal(err)
	}
	// The rollback marker shows the source deploy's human-facing seq, not
	// its opaque internal id (d1 is this app's first deployment, seq 1).
	if !strings.Contains(string(body), fmt.Sprintf("(rollback of #%d)", d1.Seq)) {
		t.Fatalf("app page after rollback: want rollback marker, got: %s", body)
	}
}

// TestUIRegisterFlow exercises the session-less invite-based registration
// flow: a valid token renders the form, a bogus one shows the error page, a
// successful POST logs the new user straight in and burns the invite, and
// the created user carries the invite's role.
func TestUIRegisterFlow(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin, err := st.CreateUser("root@b.co", "password123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := testInviteService(st).Create(context.Background(), "member", admin.ID)
	if err != nil {
		t.Fatal(err)
	}

	client := noRedirectClient()

	// 1. GET /ui/register?token=<tok> -> 200, body contains the email field.
	resp1, err := client.Get(srv.URL + "/ui/register?token=" + inv.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/register valid token: want 200, got %d", resp1.StatusCode)
	}
	body1, err := io.ReadAll(resp1.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body1), `name="email"`) {
		t.Fatalf("GET /ui/register valid token: body missing email field, got: %s", body1)
	}

	// 2. GET /ui/register?token=bogus -> 200, body contains "invalid or
	// expired", no email field.
	resp2, err := client.Get(srv.URL + "/ui/register?token=bogus")
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/register bogus token: want 200, got %d", resp2.StatusCode)
	}
	body2, err := io.ReadAll(resp2.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body2), "invalid or expired") {
		t.Fatalf("GET /ui/register bogus token: body missing error, got: %s", body2)
	}
	if strings.Contains(string(body2), `name="email"`) {
		t.Fatalf("GET /ui/register bogus token: unexpected email field, got: %s", body2)
	}

	// 3. POST /ui/register (csrf-correct) -> 303 to /ui/, Set-Cookie
	// luncur_session.
	csrfCk := uiCSRF(t, client, srv.URL)
	form := url.Values{
		"email":    {"new@x.com"},
		"password": {"secret123"},
		"token":    {inv.Token},
	}
	resp3 := uiPost(t, client, srv.URL+"/ui/register", csrfCk, nil, form)
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /ui/register: want 303, got %d", resp3.StatusCode)
	}
	if loc := resp3.Header.Get("Location"); loc != "/ui/" {
		t.Fatalf("POST /ui/register: want Location /ui/, got %q", loc)
	}
	var sessionCk *http.Cookie
	for _, c := range resp3.Cookies() {
		if c.Name == sessionCookie {
			sessionCk = c
		}
	}
	if sessionCk == nil {
		t.Fatal("POST /ui/register: expected Set-Cookie luncur_session")
	}

	// 4. The invite is burned: GET /ui/register?token=<tok> -> invalid page.
	resp4, err := client.Get(srv.URL + "/ui/register?token=" + inv.Token)
	if err != nil {
		t.Fatal(err)
	}
	defer resp4.Body.Close()
	body4, err := io.ReadAll(resp4.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body4), "invalid or expired") {
		t.Fatalf("GET /ui/register burned token: want invalid page, got: %s", body4)
	}

	// 5. New user exists with role member.
	newUser, err := st.GetUserByEmail("new@x.com")
	if err != nil {
		t.Fatal(err)
	}
	if newUser.Role != "member" {
		t.Fatalf("new user role: want member, got %q", newUser.Role)
	}
}

// TestUIUsersPageAdminOnly exercises the admin-only users page: a member
// gets a plain 404 (leak-nothing, mirroring uiProject), an admin sees both
// users, can create an invite (which then shows up as a registration link),
// and can delete another user but not themselves.
func TestUIUsersPageAdminOnly(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin, err := st.CreateUser("root@b.co", "password123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	member, err := st.CreateUser("m@b.co", "password123", "member")
	if err != nil {
		t.Fatal(err)
	}

	client := noRedirectClient()

	// Member GETs /ui/users -> 404.
	memberCk := uiSessionCookie(t, st, member.ID)
	req, err := http.NewRequest("GET", srv.URL+"/ui/users", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(memberCk)
	memberResp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer memberResp.Body.Close()
	if memberResp.StatusCode != http.StatusNotFound {
		t.Fatalf("GET /ui/users as member: want 404, got %d", memberResp.StatusCode)
	}

	// Admin GETs -> 200 with both users' emails.
	adminCk := uiSessionCookie(t, st, admin.ID)
	usersPage := func(t *testing.T) string {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+"/ui/users", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(adminCk)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /ui/users as admin: want 200, got %d", resp.StatusCode)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	adminBody := usersPage(t)
	if !strings.Contains(adminBody, "root@b.co") || !strings.Contains(adminBody, "m@b.co") {
		t.Fatalf("GET /ui/users as admin: want both emails listed, got: %s", adminBody)
	}

	// Admin posts /ui/users/invite (role member) -> 303; page now shows
	// /ui/register?token=.
	csrfCk := uiCSRF(t, client, srv.URL)
	inviteForm := url.Values{"role": {"member"}}
	inviteResp := uiPost(t, client, srv.URL+"/ui/users/invite", csrfCk, adminCk, inviteForm)
	inviteResp.Body.Close()
	if inviteResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /ui/users/invite: want 303, got %d", inviteResp.StatusCode)
	}
	if body := usersPage(t); !strings.Contains(body, "/ui/register?token=") {
		t.Fatalf("GET /ui/users after invite: want registration link, got: %s", body)
	}

	// Admin posts /ui/users/delete with the member's id -> 303; page no
	// longer lists the member.
	delForm := url.Values{"id": {fmt.Sprintf("%d", member.ID)}}
	delResp := uiPost(t, client, srv.URL+"/ui/users/delete", csrfCk, adminCk, delForm)
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST /ui/users/delete: want 303, got %d", delResp.StatusCode)
	}
	if body := usersPage(t); strings.Contains(body, "m@b.co") {
		t.Fatalf("GET /ui/users after delete: want member removed, got: %s", body)
	}

	// Admin posting its own id -> 400.
	selfDelForm := url.Values{"id": {fmt.Sprintf("%d", admin.ID)}}
	selfDelResp := uiPost(t, client, srv.URL+"/ui/users/delete", csrfCk, adminCk, selfDelForm)
	defer selfDelResp.Body.Close()
	if selfDelResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST /ui/users/delete self: want 400, got %d", selfDelResp.StatusCode)
	}
}

// extractTextarea pulls the value out of edit.html's single <textarea> via a
// plain substring split (no HTML parser needed for a fixture that only ever
// emits one), unescaping the entities html/template's text-context escaping
// introduces.
func extractTextarea(t *testing.T, body string) string {
	t.Helper()
	open := strings.Index(body, "<textarea")
	if open == -1 {
		t.Fatalf("no <textarea> in body: %s", body)
	}
	start := strings.Index(body[open:], ">")
	if start == -1 {
		t.Fatalf("unterminated <textarea> tag in body: %s", body)
	}
	start += open + 1
	end := strings.Index(body[start:], "</textarea>")
	if end == -1 {
		t.Fatalf("no closing </textarea> in body: %s", body)
	}
	return html.UnescapeString(body[start : start+end])
}

// TestUIYAMLEditor exercises the per-kind rendered-YAML editor: GET shows
// the current doc, a CSRF-correct POST with an edited replica count stores
// the diff as an override that survives redeploys, invalid YAML re-renders
// the editor with the error and the user's text preserved, and an
// unsupported kind 404s.
func TestUIYAMLEditor(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t) // no kube
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"p"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/p/apps", admin, `{"name":"web","port":3000}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	editURL := srv.URL + "/ui/projects/p/apps/web/edit/Deployment"

	// 1. GET edit/Deployment -> 200, textarea contains "kind: Deployment"
	// and the current replica count.
	req1, err := http.NewRequest("GET", editURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req1.AddCookie(ck)
	resp1, err := client.Do(req1)
	if err != nil {
		t.Fatal(err)
	}
	defer resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		t.Fatalf("GET edit/Deployment: want 200, got %d", resp1.StatusCode)
	}
	body1, err := io.ReadAll(resp1.Body)
	if err != nil {
		t.Fatal(err)
	}
	textarea1 := extractTextarea(t, string(body1))
	if !strings.Contains(textarea1, "kind: Deployment") || !strings.Contains(textarea1, "replicas: 1") {
		t.Fatalf("GET edit/Deployment: textarea missing expected content, got: %s", textarea1)
	}

	// 2. CSRF-correct POST with replicas edited 1 -> 4 redirects to the app
	// page and stores the override.
	csrfCk := uiCSRF(t, client, srv.URL)
	edited := strings.Replace(textarea1, "replicas: 1", "replicas: 4", 1)
	postForm := url.Values{"yaml": {edited}}
	resp2 := uiPost(t, client, editURL, csrfCk, ck, postForm)
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST edit/Deployment: want 303, got %d", resp2.StatusCode)
	}
	if loc := resp2.Header.Get("Location"); loc != "/ui/projects/p/apps/web?tab=ship" {
		t.Fatalf("POST edit/Deployment: want Location /ui/projects/p/apps/web, got %q", loc)
	}
	id := appID(t, st, "p", "web")
	overrides, err := st.Overrides(id)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(overrides["Deployment"], `"replicas":4`) {
		t.Fatalf("stored override: want replicas:4, got: %s", overrides["Deployment"])
	}

	// 3. POST invalid YAML re-renders the editor (200) with the error and
	// the submitted text preserved.
	badForm := url.Values{"yaml": {"not: [valid"}}
	resp3 := uiPost(t, client, editURL, csrfCk, ck, badForm)
	defer resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("POST invalid yaml: want 200, got %d", resp3.StatusCode)
	}
	body3, err := io.ReadAll(resp3.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body3), `class="err"`) {
		t.Fatalf("POST invalid yaml: want error message, got: %s", body3)
	}
	if !strings.Contains(extractTextarea(t, string(body3)), "not: [valid") {
		t.Fatalf("POST invalid yaml: want submitted text preserved, got: %s", body3)
	}

	// 4. GET edit/ConfigMap -> 404 (unsupported kind).
	req4, err := http.NewRequest("GET", srv.URL+"/ui/projects/p/apps/web/edit/ConfigMap", nil)
	if err != nil {
		t.Fatal(err)
	}
	req4.AddCookie(ck)
	resp4, err := client.Do(req4)
	if err != nil {
		t.Fatal(err)
	}
	defer resp4.Body.Close()
	if resp4.StatusCode != http.StatusNotFound {
		t.Fatalf("GET edit/ConfigMap: want 404, got %d", resp4.StatusCode)
	}
}

// TestUIEnvBulk exercises the app page's bulk .env textarea form: a POST
// with a small .env payload upserts every pair and redirects back to the app
// page, which then lists the new keys (values are never rendered, per the
// sealed-at-rest UI contract).
func TestUIEnvBulk(t *testing.T) {
	t.Parallel()
	_, srv, st, _ := addonTestServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"proj"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps", admin, `{"name":"web","port":8080}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	appPage := func(t *testing.T) string {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+"/ui/projects/proj/apps/web?tab=wire", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(ck)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET app page: want 200, got %d", resp.StatusCode)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	if body := appPage(t); !strings.Contains(body, "bulk edit (.env)") {
		t.Fatalf("app page: want bulk edit form present, got: %s", body)
	}

	resp := uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/env/bulk", csrfCk, ck, url.Values{"dotenv": {"FOO=bar\nBAZ=qux"}})
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST env/bulk: want 303, got %d", resp.StatusCode)
	}

	body := appPage(t)
	if !strings.Contains(body, "FOO") || !strings.Contains(body, "BAZ") {
		t.Fatalf("app page after bulk set: want FOO and BAZ listed, got: %s", body)
	}
	for _, want := range []string{`type="password" value="bar"`, `type="password" value="qux"`, `luncurToggleSecret`, `luncurCopySecret`} {
		if !strings.Contains(body, want) {
			t.Fatalf("app page after bulk set: missing secret reveal/copy UI %q, got: %s", want, body)
		}
	}
}

// TestUIAddons exercises the project-page create/delete and app-page
// attach/detach addon forms end to end, reusing addons_test.go's
// fake-kube fixture (addonTestServer) since these handlers need a kube
// client to provision/delete cluster objects.
func TestUIAddons(t *testing.T) {
	t.Parallel()
	_, srv, st, _ := addonTestServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"proj"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps", admin, `{"name":"web","port":8080}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	projectPage := func(t *testing.T) string {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+"/ui/projects/proj", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(ck)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET project page: want 200, got %d", resp.StatusCode)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	appPage := func(t *testing.T) string {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+"/ui/projects/proj/apps/web?tab=data", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(ck)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET app page: want 200, got %d", resp.StatusCode)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	// 1. Create via the project page's create form -> 303, addon listed.
	createResp := uiPost(t, client, srv.URL+"/ui/projects/proj/addons", csrfCk, ck, url.Values{"type": {"postgres"}})
	createResp.Body.Close()
	if createResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST addons create: want 303, got %d", createResp.StatusCode)
	}
	if body := projectPage(t); !strings.Contains(body, "<td>postgres1</td>") {
		t.Fatalf("project page after create: want postgres1 listed, got: %s", body)
	}

	// 1b. Create with custom name/version/size from the same form -> 303,
	// custom values ride through to the store.
	customResp := uiPost(t, client, srv.URL+"/ui/projects/proj/addons", csrfCk, ck, url.Values{"type": {"redis"}, "name": {"cache"}, "version": {"7.4"}, "size_gb": {"2"}})
	customResp.Body.Close()
	if customResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST addons create custom: want 303, got %d", customResp.StatusCode)
	}
	if body := projectPage(t); !strings.Contains(body, "<td>cache</td>") || !strings.Contains(body, "<td>7.4</td>") {
		t.Fatalf("project page after custom create: want cache/7.4 listed, got: %s", body)
	}
	proj, err := st.GetProject("proj")
	if err != nil {
		t.Fatal(err)
	}
	ad, err := st.GetAddon(proj.ID, "cache")
	if err != nil {
		t.Fatal(err)
	}
	if ad.SizeGB != 2 {
		t.Fatalf("custom size_gb: want 2, got %d", ad.SizeGB)
	}

	// 2. Attach via the app page's attach form -> 303, addon shown attached.
	attachResp := uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/addons/attach", csrfCk, ck, url.Values{"name": {"postgres1"}})
	attachResp.Body.Close()
	if attachResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST addons attach: want 303, got %d", attachResp.StatusCode)
	}
	if body := appPage(t); !strings.Contains(body, "<td>postgres1</td>") {
		t.Fatalf("app page after attach: want postgres1 listed, got: %s", body)
	}

	// 3. Detach -> 303, no longer in the attached list.
	detachResp := uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/addons/detach", csrfCk, ck, url.Values{"name": {"postgres1"}})
	detachResp.Body.Close()
	if detachResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST addons detach: want 303, got %d", detachResp.StatusCode)
	}
	if body := appPage(t); strings.Contains(body, "<td>postgres1</td>") {
		t.Fatalf("app page after detach: want postgres1 removed, got: %s", body)
	}

	// 4. Delete with force from the project page -> 303, gone from the list.
	deleteResp := uiPost(t, client, srv.URL+"/ui/projects/proj/addons/delete", csrfCk, ck,
		url.Values{"name": {"postgres1"}, "force": {"1"}})
	deleteResp.Body.Close()
	if deleteResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST addons delete: want 303, got %d", deleteResp.StatusCode)
	}
	if body := projectPage(t); strings.Contains(body, "<td>postgres1</td>") {
		t.Fatalf("project page after delete: want postgres1 removed, got: %s", body)
	}
}

// TestUIAppPageShowsEjected ejects an app directly through the store (the
// HTTP eject flow is covered by eject_test.go) and checks the app page's
// template guards: an "ejected" badge appears, and the scale form — a
// stand-in for every mutation form the template hides — is gone.
func TestUIAppPageShowsEjected(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"p"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/p/apps", admin, `{"name":"web","port":8080}`).Body.Close()
	if err := st.SetAppEjected(appID(t, st, "p", "web")); err != nil {
		t.Fatal(err)
	}

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)

	client := noRedirectClient()
	req, err := http.NewRequest("GET", srv.URL+"/ui/projects/p/apps/web", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET app page: want 200, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "ejected") {
		t.Fatalf("app page: want ejected badge, got: %s", body)
	}
	if strings.Contains(string(body), `action="/ui/projects/p/apps/web/scale"`) {
		t.Fatalf("app page: want scale form hidden for an ejected app, got: %s", body)
	}
}

// TestUIInviteEmailNote: the invite form with an email posts, sends via
// the mailer, and redirects to a page that shows the outcome note.
func TestUIInviteEmailNote(t *testing.T) {
	t.Parallel()
	st := newTestStore(t)
	s := newServer(Deps{Store: st})
	fm := &fakeMailer{}
	s.mailer = func() (mail.Mailer, error) { return fm, nil }
	srv := httptest.NewServer(s.handler())
	t.Cleanup(srv.Close)

	admin, err := st.CreateUser("root@b.co", "password123", "admin")
	if err != nil {
		t.Fatal(err)
	}
	client := noRedirectClient()
	adminCk := uiSessionCookie(t, st, admin.ID)
	csrfCk := uiCSRF(t, client, srv.URL)

	resp := uiPost(t, client, srv.URL+"/ui/users/invite", csrfCk, adminCk,
		url.Values{"role": {"member"}, "email": {"new@b.co"}})
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("invite post: want 303, got %d", resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	if loc != "/ui/users?mail=sent" {
		t.Fatalf("redirect = %q, want /ui/users?mail=sent", loc)
	}
	if fm.to != "new@b.co" {
		t.Fatalf("mail to = %q, want new@b.co", fm.to)
	}

	// The redirected-to page renders the note.
	req, err := http.NewRequest("GET", srv.URL+loc, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(adminCk)
	page, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer page.Body.Close()
	body, err := io.ReadAll(page.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "invite emailed") {
		t.Fatalf("users page missing mail note:\n%s", body)
	}

	// Failure path: mailer errors -> ?mail=failed, invite still created.
	fm.err = fmt.Errorf("boom")
	resp = uiPost(t, client, srv.URL+"/ui/users/invite", csrfCk, adminCk,
		url.Values{"role": {"member"}, "email": {"x@b.co"}})
	resp.Body.Close()
	if got := resp.Header.Get("Location"); got != "/ui/users?mail=failed" {
		t.Fatalf("redirect = %q, want /ui/users?mail=failed", got)
	}
	invs, err := testInviteService(st).List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(invs) != 2 {
		t.Fatalf("invites = %d, want 2", len(invs))
	}
}

// TestUIAdoptButton: an ejected app's page shows the adopt form; posting it
// clears the flag and the page returns to normal management UI.
func TestUIAdoptButton(t *testing.T) {
	t.Parallel()
	srv, st, _, _ := ejectTestServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"proj"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps", admin, `{"name":"web","port":8080}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps/web/eject", admin, "").Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	client := noRedirectClient()
	ck := uiSessionCookie(t, st, u.ID)

	appPage := func(t *testing.T, tab string) string {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+"/ui/projects/proj/apps/web?tab="+tab, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(ck)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("app page: want 200, got %d", resp.StatusCode)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	body := appPage(t, "ship")
	if !strings.Contains(body, `action="/ui/projects/proj/apps/web/adopt"`) {
		t.Fatalf("ejected page missing adopt form:\n%s", body)
	}

	csrfCk := uiCSRF(t, client, srv.URL)
	resp := uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/adopt", csrfCk, ck, url.Values{})
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("adopt post: want 303, got %d", resp.StatusCode)
	}

	body = appPage(t, "ship")
	if strings.Contains(body, "This app is ejected") {
		t.Fatalf("page still shows ejected note after adopt:\n%s", body)
	}
	if !strings.Contains(appPage(t, "wire"), `action="/ui/projects/proj/apps/web/scale"`) {
		t.Fatalf("management UI (scale form) not back after adopt:\n%s", body)
	}

	// Adopt on a non-ejected app -> 409.
	resp = uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/adopt", csrfCk, ck, url.Values{})
	resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("adopt non-ejected: want 409, got %d", resp.StatusCode)
	}
}

// TestUITokensPage: any user sees their own tokens (the web session shows
// as "session"), revoking an API token removes it, and revoking the
// session token logs the browser out.
func TestUITokensPage(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	apiTok := seedUserToken(t, st, "u@b.co", "member")
	_ = apiTok

	u, err := st.GetUserByEmail("u@b.co")
	if err != nil {
		t.Fatal(err)
	}
	client := noRedirectClient()
	ck := uiSessionCookie(t, st, u.ID)

	tokensPage := func(t *testing.T) (int, string) {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+"/ui/tokens", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(ck)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}

	code, body := tokensPage(t)
	if code != http.StatusOK {
		t.Fatalf("tokens page: want 200, got %d", code)
	}
	if !strings.Contains(body, "session") {
		t.Fatalf("tokens page missing session token:\n%s", body)
	}
	if !strings.Contains(body, `action="/ui/tokens/revoke"`) {
		t.Fatalf("tokens page missing revoke form:\n%s", body)
	}
	// Nav link present.
	if !strings.Contains(body, `href="/ui/tokens"`) {
		t.Fatalf("nav missing tokens link:\n%s", body)
	}

	// Two tokens: seedUserToken's API token (older), then the session
	// minted by uiSessionCookie (newer). ListTokens is newest-first. (The
	// helper names its session "test"; the real login flow names it
	// "session" — the ordering, not the name, identifies it here.)
	tokens, err := testTokenService(st).List(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tokens) != 2 {
		t.Fatalf("tokens = %+v", tokens)
	}
	sessionID, apiID := tokens[0].ID, tokens[1].ID

	csrfCk := uiCSRF(t, client, srv.URL)
	resp := uiPost(t, client, srv.URL+"/ui/tokens/revoke", csrfCk, ck,
		url.Values{"id": {strconv.FormatInt(apiID, 10)}})
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("revoke: want 303, got %d", resp.StatusCode)
	}
	if left, _ := testTokenService(st).List(context.Background(), u.ID); len(left) != 1 {
		t.Fatalf("tokens after revoke = %+v", left)
	}

	// Revoking the session token logs the browser out: the next page load
	// redirects to /ui/login.
	resp = uiPost(t, client, srv.URL+"/ui/tokens/revoke", csrfCk, ck,
		url.Values{"id": {strconv.FormatInt(sessionID, 10)}})
	resp.Body.Close()
	code, _ = tokensPage(t)
	if code != http.StatusSeeOther {
		t.Fatalf("after session revoke: want 303 to login, got %d", code)
	}
}

// TestUIVolumeAddAndRemove exercises the Volumes section end to end: add via
// the UI form (303 back to the app page), listed on the page, removed via the
// remove form (purge unchecked -> no kube needed).
func TestUIVolumeAddAndRemove(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t) // no kube
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"proj"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps", admin, `{"name":"web","port":3000}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)

	appPage := func(t *testing.T) string {
		t.Helper()
		req, err := http.NewRequest("GET", srv.URL+"/ui/projects/proj/apps/web?tab=data", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(ck)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET app page: want 200, got %d", resp.StatusCode)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}

	// Section (and its downtime note) shows for a web app.
	if body := appPage(t); !strings.Contains(body, "<h2>Volumes</h2>") || !strings.Contains(body, "volume data is not in luncur backup") {
		t.Fatalf("app page: want Volumes section with note, got: %s", body)
	}

	addForm := url.Values{"path": {"/var/lib/data"}, "size_gb": {"5"}}
	addResp := uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/volumes", csrfCk, ck, addForm)
	addResp.Body.Close()
	if addResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST volumes: want 303, got %d", addResp.StatusCode)
	}

	if body := appPage(t); !strings.Contains(body, "<td>data</td>") || !strings.Contains(body, "/var/lib/data") || !strings.Contains(body, "5GB") {
		t.Fatalf("app page after add: want volume row, got: %s", body)
	}

	delForm := url.Values{"name": {"data"}} // purge unchecked
	delResp := uiPost(t, client, srv.URL+"/ui/projects/proj/apps/web/volumes/remove", csrfCk, ck, delForm)
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST volumes/remove: want 303, got %d", delResp.StatusCode)
	}

	if body := appPage(t); strings.Contains(body, "<td>data</td>") {
		t.Fatalf("app page after remove: want volume row gone, got: %s", body)
	}
}

// TestUIVolumeSectionHiddenForCron verifies the Volumes section never renders
// on a cron app's page.
func TestUIVolumeSectionHiddenForCron(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t) // no kube
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"proj"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps", admin, `{"name":"nightly","kind":"cron","schedule":"0 3 * * *"}`).Body.Close()

	u, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	ck := uiSessionCookie(t, st, u.ID)
	client := noRedirectClient()

	req, err := http.NewRequest("GET", srv.URL+"/ui/projects/proj/apps/nightly", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(ck)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET cron app page: want 200, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "<h2>Volumes</h2>") {
		t.Fatalf("cron app page must not show Volumes section, got: %s", body)
	}
}

// TestUIProjectsPageShowsCardSummary verifies the projects page renders the
// card-grid summary line (app/live/building counts) and member count, and
// gates the inline create-project form to admins only.
func TestUIProjectsPageShowsCardSummary(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"web"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"api","port":3000}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/web/apps", admin, `{"name":"worker2","port":3001}`).Body.Close()

	liveID := appID(t, st, "web", "api")
	if _, err := st.CreateDeployment(liveID, "live", "nginx:1", 0); err != nil {
		t.Fatal(err)
	}
	buildingID := appID(t, st, "web", "worker2")
	if _, err := st.CreateDeployment(buildingID, "building", "nginx:1", 0); err != nil {
		t.Fatal(err)
	}

	proj, err := st.GetProject("web")
	if err != nil {
		t.Fatal(err)
	}
	member, err := st.CreateUser("m@b.co", "password123", "member")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AddMember(proj.ID, member.ID, "member"); err != nil {
		t.Fatal(err)
	}

	adminUser, err := st.GetUserByEmail("root@b.co")
	if err != nil {
		t.Fatal(err)
	}
	adminCk := uiSessionCookie(t, st, adminUser.ID)

	client := noRedirectClient()
	req, err := http.NewRequest("GET", srv.URL+"/ui/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(adminCk)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/ as admin: want 200, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	adminBody := string(body)
	for _, want := range []string{
		`/ui/projects/web`, "luncur-web", "2 apps", "1 live", "1 building", "members: 1",
		`action="/ui/projects"`,
	} {
		if !strings.Contains(adminBody, want) {
			t.Fatalf("GET /ui/ as admin: body missing %q, got: %s", want, adminBody)
		}
	}

	memberCk := uiSessionCookie(t, st, member.ID)
	req2, err := http.NewRequest("GET", srv.URL+"/ui/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req2.AddCookie(memberCk)
	resp2, err := client.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("GET /ui/ as member: want 200, got %d", resp2.StatusCode)
	}
	body2, err := io.ReadAll(resp2.Body)
	if err != nil {
		t.Fatal(err)
	}
	memberBody := string(body2)
	if strings.Contains(memberBody, `action="/ui/projects"`) {
		t.Fatalf("GET /ui/ as member: create-project form must be admin-only, got: %s", memberBody)
	}
	if strings.Contains(memberBody, "+ add") {
		t.Fatalf("GET /ui/ as member: +add member link must be admin-only, got: %s", memberBody)
	}
}

// TestFlash asserts flash() sets the one-shot toast cookie with the
// "<kind>|<msg>" value escaped, root path, and a short expiry — the shape
// base.html's foot script expects to read and clear on the next page load.
func TestFlash(t *testing.T) {
	t.Parallel()
	w := httptest.NewRecorder()
	flash(w, "ok", "app created")

	resp := w.Result()
	var ck *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Name == "luncur_flash" {
			ck = c
		}
	}
	if ck == nil {
		t.Fatal("flash: expected Set-Cookie luncur_flash")
	}
	// Regression: ISSUE-004 — spaces must be %20, not "+": the JS reader
	// uses decodeURIComponent, which leaves "+" literal, so QueryEscape's
	// form encoding rendered "app created" as "app+created" in the ticker.
	// Found by /qa on 2026-08-11.
	want := "ok%7Capp%20created"
	if ck.Value != want {
		t.Fatalf("flash: cookie value = %q, want %q", ck.Value, want)
	}
	if ck.Path != "/" {
		t.Fatalf("flash: cookie path = %q, want /", ck.Path)
	}
	if ck.MaxAge <= 0 || ck.MaxAge > 15 {
		t.Fatalf("flash: cookie MaxAge = %d, want short-lived (<=15s)", ck.MaxAge)
	}
}

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	auditrepositories "github.com/sutantodadang/luncur/internal/audit/repositories"
	auditservices "github.com/sutantodadang/luncur/internal/audit/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func testAuditList(st *store.Store, limit, offset int, user, contains string) ([]auditrepositories.Entry, error) {
	return auditrepositories.NewSQLiteAuditRepository(st.DB()).List(context.Background(), auditrepositories.Query{
		Limit: limit, Offset: offset, User: user, Contains: contains,
	})
}

func testAuditAppend(st *store.Store, email, action, target string) error {
	return auditrepositories.NewSQLiteAuditRepository(st.DB()).Append(context.Background(), email, action, target)
}

func auditCount(t *testing.T, st *store.Store) int {
	t.Helper()
	list, err := testAuditList(st, 0, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

// TestAuditRecordsSuccessfulMutation checks the base case: an authed POST
// mutation gets one row whose action/target come from the matched route.
func TestAuditRecordsSuccessfulMutation(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "audit-admin@b.co", "admin")

	before := auditCount(t, st)
	resp := doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"auditproj"}`)
	resp.Body.Close()
	if resp.StatusCode != 201 {
		t.Fatalf("create project: want 201, got %d", resp.StatusCode)
	}
	list, err := testAuditList(st, 0, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != before+1 {
		t.Fatalf("audit rows = %d, want %d", len(list), before+1)
	}
	row := list[0]
	if row.UserEmail != "audit-admin@b.co" || row.Action != "POST /v1/projects" || row.Target != "/v1/projects" {
		t.Fatalf("row = %+v", row)
	}
}

func TestAuditSkipsGET(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "audit-get@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"p1"}`).Body.Close()

	before := auditCount(t, st)
	resp := doAuthed(t, "GET", srv.URL+"/v1/projects", admin, "")
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("list projects: want 200, got %d", resp.StatusCode)
	}
	if got := auditCount(t, st); got != before {
		t.Fatalf("GET recorded an audit row: before=%d after=%d", before, got)
	}
}

func TestAuditSkipsUnauthenticatedMutation(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	before := auditCount(t, st)
	resp := doAuthed(t, "POST", srv.URL+"/v1/projects", "", `{"name":"noauth"}`)
	resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Fatalf("no token: want 401, got %d", resp.StatusCode)
	}
	if got := auditCount(t, st); got != before {
		t.Fatalf("unauthenticated mutation recorded an audit row: before=%d after=%d", before, got)
	}
}

func TestAuditSkipsFailedMutation(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	member := seedUserToken(t, st, "audit-member@b.co", "member")

	before := auditCount(t, st)
	// Members cannot create projects -> 403.
	resp := doAuthed(t, "POST", srv.URL+"/v1/projects", member, `{"name":"nope"}`)
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("member create project: want 403, got %d", resp.StatusCode)
	}
	if got := auditCount(t, st); got != before {
		t.Fatalf("failed mutation recorded an audit row: before=%d after=%d", before, got)
	}
}

// TestAuditRecordsUIFormPost mirrors ui_test.go's session-cookie + CSRF
// submission flow for a uiPage-wrapped POST.
func TestAuditRecordsUIFormPost(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	seedUserToken(t, st, "audit-ui@b.co", "admin")
	u, err := st.GetUserByEmail("audit-ui@b.co")
	if err != nil {
		t.Fatal(err)
	}

	client := noRedirectClient()
	csrfCk := uiCSRF(t, client, srv.URL)
	sessionCk := uiSessionCookie(t, st, u.ID)

	before := auditCount(t, st)
	resp := uiPost(t, client, srv.URL+"/ui/users/invite", csrfCk, sessionCk, url.Values{"role": {"member"}})
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ui invite create: want 303, got %d", resp.StatusCode)
	}
	list, err := testAuditList(st, 0, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != before+1 {
		t.Fatalf("audit rows = %d, want %d", len(list), before+1)
	}
	row := list[0]
	if row.UserEmail != "audit-ui@b.co" || row.Action != "POST /ui/users/invite" {
		t.Fatalf("row = %+v", row)
	}
}

// TestUIAuditPaginationAndFilter covers the audit page's pagination (one
// extra row fetched to decide "has next") and its user/contains filters.
func TestUIAuditPaginationAndFilter(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	seedUserToken(t, st, "audit-pg@b.co", "admin")
	u, err := st.GetUserByEmail("audit-pg@b.co")
	if err != nil {
		t.Fatal(err)
	}
	// 54 scale rows + 1 login row = 55 total (auditPageSize is 50).
	for i := 0; i < 54; i++ {
		if err := testAuditAppend(st, "audit-pg@b.co", "POST /v1/scale", "/v1/scale"); err != nil {
			t.Fatal(err)
		}
	}
	if err := testAuditAppend(st, "audit-pg@b.co", "POST /v1/login", "/v1/login"); err != nil {
		t.Fatal(err)
	}

	client := noRedirectClient()
	sessionCk := uiSessionCookie(t, st, u.ID)
	get := func(path string) string {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.AddCookie(sessionCk)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: want 200, got %d", path, resp.StatusCode)
		}
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}

	// Page 0: a next link, no prev link.
	p0 := get("/ui/audit")
	if !strings.Contains(p0, "page=1") {
		t.Fatal("page 0 missing next link")
	}
	if strings.Contains(p0, "page=-1") {
		t.Fatal("page 0 should have no prev link")
	}

	// Page 1: a prev link, no next link (55 total → 5 rows on page 1).
	p1 := get("/ui/audit?page=1")
	if !strings.Contains(p1, "page=0") {
		t.Fatal("page 1 missing prev link")
	}
	if strings.Contains(p1, "page=2") {
		t.Fatal("page 1 should have no next link")
	}

	// Filter: contains=login narrows to the single login row.
	f := get("/ui/audit?contains=login")
	if !strings.Contains(f, "/v1/login") {
		t.Fatal("filtered page missing the login row")
	}
	if strings.Contains(f, "POST /v1/scale") {
		t.Fatal("filtered page should exclude scale rows")
	}
}

// TestAuditRecordsLogin checks the two API-login cases: success gets a row
// with the fixed action name, failure gets none.
func TestAuditRecordsLogin(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	if _, err := st.CreateUser("audit-login@b.co", "pw123456", "member"); err != nil {
		t.Fatal(err)
	}

	before := auditCount(t, st)
	resp := postJSON(t, srv.URL+"/v1/login", `{"email":"audit-login@b.co","password":"pw123456"}`)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("login: want 200, got %d", resp.StatusCode)
	}
	list, err := testAuditList(st, 0, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != before+1 {
		t.Fatalf("audit rows = %d, want %d", len(list), before+1)
	}
	if list[0].Action != "POST /v1/login" || list[0].UserEmail != "audit-login@b.co" {
		t.Fatalf("row = %+v", list[0])
	}

	before2 := auditCount(t, st)
	bad := postJSON(t, srv.URL+"/v1/login", `{"email":"audit-login@b.co","password":"wrong"}`)
	bad.Body.Close()
	if bad.StatusCode != 401 {
		t.Fatalf("bad login: want 401, got %d", bad.StatusCode)
	}
	if got := auditCount(t, st); got != before2 {
		t.Fatalf("failed login recorded a row: before=%d after=%d", before2, got)
	}
}

// TestAuditRecordsWebhookTrigger reuses webhook_test.go's HMAC fixtures to
// check a valid webhook push records a row under the "webhook" user.
func TestAuditRecordsWebhookTrigger(t *testing.T) {
	t.Parallel()
	srv, st := webhookTestServer(t)
	admin := seedUserToken(t, st, "root@b.co", "admin")
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"proj"}`).Body.Close()
	doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps", admin,
		`{"name":"g","port":8080,"git_url":"https://x/y.git"}`).Body.Close()
	path, secretHex := decodeWebhookEnable(t, doAuthed(t, "POST", srv.URL+"/v1/projects/proj/apps/g/webhook", admin, ""))

	before := auditCount(t, st)
	body := []byte(`{"ref":"refs/heads/main"}`)
	resp := postWebhook(t, srv.URL+path, map[string]string{"X-Hub-Signature-256": githubSig(secretHex, body)}, body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("webhook trigger: want 202, got %d", resp.StatusCode)
	}
	list, err := testAuditList(st, 0, 0, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != before+1 {
		t.Fatalf("audit rows = %d, want %d", len(list), before+1)
	}
	if list[0].UserEmail != "webhook" || list[0].Action != "POST /hooks/apps/{project}/{app}" {
		t.Fatalf("row = %+v", list[0])
	}
}

// TestAuditRedactsInviteToken checks the one route whose path carries a
// secret: DELETE /v1/invites/{token}. The stored target must be the route
// pattern, never the raw token, anywhere in the audit_log table.
func TestAuditRedactsInviteToken(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "audit-invite@b.co", "admin")

	created := doAuthed(t, "POST", srv.URL+"/v1/invites", admin, `{"role":"member"}`)
	var inv struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(created.Body).Decode(&inv); err != nil {
		t.Fatal(err)
	}
	created.Body.Close()

	resp := doAuthed(t, "DELETE", srv.URL+"/v1/invites/"+inv.Token, admin, "")
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatalf("revoke invite: want 204, got %d", resp.StatusCode)
	}

	rows, err := st.DB().Query(`SELECT action, target FROM audit_log`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var action, target string
		if err := rows.Scan(&action, &target); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(action, inv.Token) || strings.Contains(target, inv.Token) {
			t.Fatalf("raw invite token leaked into audit_log: action=%q target=%q", action, target)
		}
		if action == "DELETE /v1/invites/{token}" {
			found = true
			if target != "DELETE /v1/invites/{token}" {
				t.Fatalf("target = %q, want the route pattern (redacted)", target)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("no audit row recorded for invite revoke")
	}
}

// TestAuditRetentionZeroKeepsForever checks that audit_retention_days=0
// disables the opportunistic prune the middleware runs after every append.
func TestAuditRetentionZeroKeepsForever(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "audit-retain@b.co", "admin")

	if err := st.SetSetting("audit_retention_days", "0"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(
		`INSERT INTO audit_log (created_at, user_email, action, target) VALUES (datetime('now', '-1000 days'), 'ancient@b.co', 'act', 't')`,
	); err != nil {
		t.Fatal(err)
	}

	// Any mutating request triggers the opportunistic prune pass.
	doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"retainproj"}`).Body.Close()

	list, err := testAuditList(st, 0, 0, "ancient@b.co", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("ancient row pruned despite audit_retention_days=0: %+v", list)
	}
}

// TestAuditAPIAdminOnly checks GET /v1/audit's admin gate and the 200-row cap.
func TestAuditAPIAdminOnly(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "audit-api-admin@b.co", "admin")
	member := seedUserToken(t, st, "audit-api-member@b.co", "member")

	forbidden := doAuthed(t, "GET", srv.URL+"/v1/audit", member, "")
	forbidden.Body.Close()
	if forbidden.StatusCode != 403 {
		t.Fatalf("member: want 403, got %d", forbidden.StatusCode)
	}

	for i := 0; i < 205; i++ {
		if err := testAuditAppend(st, "seed@b.co", "act", "t"); err != nil {
			t.Fatal(err)
		}
	}

	resp := doAuthed(t, "GET", srv.URL+"/v1/audit?limit=500", admin, "")
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("admin: want 200, got %d", resp.StatusCode)
	}
	var out struct {
		Entries []struct {
			ID        int64  `json:"id"`
			UserEmail string `json:"user_email"`
		} `json:"entries"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if len(out.Entries) != 200 {
		t.Fatalf("entries = %d, want capped at 200", len(out.Entries))
	}
}

func TestAuditAPIEntriesNeverNull(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	admin := seedUserToken(t, st, "audit-empty@b.co", "admin")
	resp := doAuthed(t, "GET", srv.URL+"/v1/audit", admin, "")
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), `"entries":null`) {
		t.Fatalf("entries must never be null: %s", body)
	}
}

// TestUIAuditPageAdminOnly checks /ui/audit renders rows for an admin and
// 404s a member, matching /ui/users's non-admin policy.
func TestUIAuditPageAdminOnly(t *testing.T) {
	t.Parallel()
	srv, st := testServer(t)
	seedUserToken(t, st, "audit-uipage-admin@b.co", "admin")
	seedUserToken(t, st, "audit-uipage-member@b.co", "member")
	adminUser, err := st.GetUserByEmail("audit-uipage-admin@b.co")
	if err != nil {
		t.Fatal(err)
	}
	memberUser, err := st.GetUserByEmail("audit-uipage-member@b.co")
	if err != nil {
		t.Fatal(err)
	}
	if err := testAuditAppend(st, "someone@b.co", "POST /v1/projects", "/v1/projects"); err != nil {
		t.Fatal(err)
	}

	client := noRedirectClient()

	adminReq, err := http.NewRequest("GET", srv.URL+"/ui/audit", nil)
	if err != nil {
		t.Fatal(err)
	}
	adminReq.AddCookie(uiSessionCookie(t, st, adminUser.ID))
	adminResp, err := client.Do(adminReq)
	if err != nil {
		t.Fatal(err)
	}
	defer adminResp.Body.Close()
	if adminResp.StatusCode != http.StatusOK {
		t.Fatalf("admin: want 200, got %d", adminResp.StatusCode)
	}
	body, err := io.ReadAll(adminResp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "someone@b.co") {
		t.Fatalf("admin audit page missing row: %s", body)
	}

	memberReq, err := http.NewRequest("GET", srv.URL+"/ui/audit", nil)
	if err != nil {
		t.Fatal(err)
	}
	memberReq.AddCookie(uiSessionCookie(t, st, memberUser.ID))
	memberResp, err := client.Do(memberReq)
	if err != nil {
		t.Fatal(err)
	}
	defer memberResp.Body.Close()
	if memberResp.StatusCode != http.StatusNotFound {
		t.Fatalf("member: want 404 (same policy as /ui/users), got %d", memberResp.StatusCode)
	}
}

type recordingAuditRepository struct {
	appended  []string
	entries   []auditrepositories.Entry
	appendErr error
}

func (r *recordingAuditRepository) Append(_ context.Context, email, action, target string) error {
	if r.appendErr != nil {
		return r.appendErr
	}
	r.appended = append(r.appended, email+"|"+action+"|"+target)
	return nil
}

func (r *recordingAuditRepository) List(_ context.Context, _ auditrepositories.Query) ([]auditrepositories.Entry, error) {
	return r.entries, nil
}

func (r *recordingAuditRepository) Prune(_ context.Context, _ time.Time) (int64, error) {
	return 0, nil
}

// TestAuditInjectedRepository verifies the configurable audit repository seam
// and that an unavailable external backend does not fail the mutation.
func TestAuditInjectedRepository(t *testing.T) {
	t.Parallel()
	st := newTestStore(t)
	repo := &recordingAuditRepository{appendErr: errors.New("external audit unavailable")}
	srv := newHTTPTest(t, Deps{Store: st, AuditRepository: repo})
	admin := seedUserToken(t, st, "audit-injected@b.co", "admin")
	resp := doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"injected"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mutation failed despite audit backend error: %d", resp.StatusCode)
	}
	if len(repo.appended) != 0 {
		t.Fatalf("append recorded despite error: %+v", repo.appended)
	}
	repo.appendErr = nil
	resp = doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"injected2"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || len(repo.appended) != 1 {
		t.Fatalf("injected repository not used: status=%d appended=%+v", resp.StatusCode, repo.appended)
	}
}

type channelAuditExporter struct {
	records chan auditservices.Record
	err     error
}

func (e *channelAuditExporter) Export(_ context.Context, record auditservices.Record) error {
	if e.err != nil {
		return e.err
	}
	e.records <- record
	return nil
}

// TestAuditExternalExporterWired verifies an optional exporter receives a
// copy after the local audit record is accepted.
func TestAuditExternalExporterWired(t *testing.T) {
	t.Parallel()
	st := newTestStore(t)
	exporter := &channelAuditExporter{records: make(chan auditservices.Record, 1)}
	srv := newHTTPTest(t, Deps{Store: st, AuditExporter: exporter})
	admin := seedUserToken(t, st, "audit-export@b.co", "admin")
	resp := doAuthed(t, "POST", srv.URL+"/v1/projects", admin, `{"name":"exported"}`)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mutation status=%d", resp.StatusCode)
	}
	select {
	case record := <-exporter.records:
		if record.Email != "audit-export@b.co" || record.Action != "POST /v1/projects" || record.Target != "/v1/projects" {
			t.Fatalf("exported record = %+v", record)
		}
	case <-time.After(time.Second):
		t.Fatal("audit record was not exported")
	}
}

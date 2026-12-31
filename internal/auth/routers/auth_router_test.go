package routers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	auditrouters "github.com/sutantodadang/luncur/internal/audit/routers"
	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type fakeService struct {
	allowErr     error
	allowIP      string
	allowCalls   int
	loginResult  authservices.LoginResult
	loginErr     error
	loginEmail   string
	loginPass    string
	loginCalls   int
	validateUser authservices.User
	validateErr  error
	validateTok  string
	adminErr     error
}

func (f *fakeService) AllowLogin(ip string) error {
	f.allowCalls++
	f.allowIP = ip
	return f.allowErr
}

func (f *fakeService) Login(_ context.Context, email, password string) (authservices.LoginResult, error) {
	f.loginCalls++
	f.loginEmail = email
	f.loginPass = password
	return f.loginResult, f.loginErr
}

func (f *fakeService) ValidateToken(_ context.Context, token string) (authservices.User, error) {
	f.validateTok = token
	return f.validateUser, f.validateErr
}

func (f *fakeService) RequireAdmin(u authservices.User) error {
	return f.adminErr
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var env struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error envelope %q: %v", rec.Body.String(), err)
	}
	return env.Error.Code
}

func TestLoginHandlerSuccessSetsAudit(t *testing.T) {
	svc := &fakeService{loginResult: authservices.LoginResult{
		User:  authservices.User{ID: 5, Email: "a@b.co", Role: "member"},
		Token: "lcr_tok",
	}}
	info := &auditrouters.Info{}
	req := httptest.NewRequest(http.MethodPost, "/v1/login", strings.NewReader(`{"email":"a@b.co","password":"pw"}`))
	req.RemoteAddr = "1.2.3.4:5555"
	req = req.WithContext(auditrouters.WithInfo(req.Context(), info))
	rec := httptest.NewRecorder()

	LoginHandler(svc)(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"token":"lcr_tok"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if svc.allowIP != "1.2.3.4" {
		t.Fatalf("rate limit ip = %q", svc.allowIP)
	}
	if svc.loginEmail != "a@b.co" || svc.loginPass != "pw" {
		t.Fatalf("login args = %q/%q", svc.loginEmail, svc.loginPass)
	}
	if info.Email != "a@b.co" || info.Pattern != "POST /v1/login" {
		t.Fatalf("audit info = %+v", info)
	}
}

func TestLoginHandlerRateLimitedBeforeDecode(t *testing.T) {
	svc := &fakeService{allowErr: authservices.ErrRateLimited}
	req := httptest.NewRequest(http.MethodPost, "/v1/login", strings.NewReader(`not json`))
	rec := httptest.NewRecorder()

	LoginHandler(svc)(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := rec.Body.String(); got != `{"error":"rate_limited","message":"too many attempts, retry later"}` {
		t.Fatalf("rate limit body = %q", got)
	}
	if svc.loginCalls != 0 {
		t.Fatalf("login called %d times", svc.loginCalls)
	}
}

func TestLoginHandlerErrors(t *testing.T) {
	tests := []struct {
		name   string
		body   string
		err    error
		status int
		code   string
	}{
		{name: "invalid json", body: `{`, status: http.StatusBadRequest, code: "bad_request"},
		{name: "auth failed", body: `{"email":"a@b.co","password":"bad"}`, err: authservices.ErrAuthFailed, status: http.StatusUnauthorized, code: "auth_failed"},
		{name: "internal", body: `{"email":"a@b.co","password":"pw"}`, err: errors.New("db down"), status: http.StatusInternalServerError, code: "internal"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			svc := &fakeService{loginErr: tc.err}
			req := httptest.NewRequest(http.MethodPost, "/v1/login", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			LoginHandler(svc)(rec, req)
			if rec.Code != tc.status {
				t.Fatalf("status=%d want %d body=%s", rec.Code, tc.status, rec.Body.String())
			}
			if got := errorCode(t, rec); got != tc.code {
				t.Fatalf("code=%q want %q", got, tc.code)
			}
		})
	}
}

func TestAuthedBearerTokenAndCookie(t *testing.T) {
	svc := &fakeService{validateUser: authservices.User{ID: 9, Email: "u@b.co", Role: "member"}}
	var got store.User
	h := Authed(svc, nil, func(_ http.ResponseWriter, _ *http.Request, u store.User) { got = u })

	info := &auditrouters.Info{}
	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req.Header.Set("Authorization", "Bearer lcr_abc")
	req.Pattern = "GET /v1/me"
	req = req.WithContext(auditrouters.WithInfo(req.Context(), info))
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("bearer status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got.ID != 9 || got.Email != "u@b.co" || svc.validateTok != "lcr_abc" {
		t.Fatalf("user=%+v token=%q", got, svc.validateTok)
	}
	if info.Email != "u@b.co" || info.Pattern != "GET /v1/me" {
		t.Fatalf("audit info = %+v", info)
	}

	got = store.User{}
	req = httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req.AddCookie(&http.Cookie{Name: "luncur_session", Value: "lcr_cookie"})
	rec = httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusOK || svc.validateTok != "lcr_cookie" || got.ID != 9 {
		t.Fatalf("cookie status=%d token=%q user=%+v", rec.Code, svc.validateTok, got)
	}
}

func TestAuthedMissingAndInvalidToken(t *testing.T) {
	svc := &fakeService{validateErr: authservices.ErrInvalidToken}
	h := Authed(svc, nil, func(http.ResponseWriter, *http.Request, store.User) {
		t.Fatal("next must not run")
	})

	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(http.MethodGet, "/v1/me", nil))
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthorized" || !strings.Contains(rec.Body.String(), "missing bearer token or session") {
		t.Fatalf("missing status=%d body=%s", rec.Code, rec.Body.String())
	}

	req := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
	req.Header.Set("Authorization", "Bearer bad")
	rec = httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusUnauthorized || errorCode(t, rec) != "unauthorized" || !strings.Contains(rec.Body.String(), "invalid token") {
		t.Fatalf("invalid status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAuthedTrustedActor(t *testing.T) {
	svc := &fakeService{}
	actor := store.User{ID: 1, Email: "ai@b.co", Role: "admin"}
	var got store.User
	h := Authed(svc, func(context.Context) (store.User, bool) { return actor, true },
		func(_ http.ResponseWriter, _ *http.Request, u store.User) { got = u })
	info := &auditrouters.Info{}
	req := httptest.NewRequest(http.MethodPost, "/v1/projects", nil)
	req.Pattern = "POST /v1/projects"
	req = req.WithContext(auditrouters.WithInfo(req.Context(), info))
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusOK || got != actor {
		t.Fatalf("status=%d got=%+v", rec.Code, got)
	}
	if info.Email != "ai@b.co" || info.Pattern != "POST /v1/projects (via ai)" {
		t.Fatalf("audit info = %+v", info)
	}
	if svc.validateTok != "" {
		t.Fatalf("token validation should be skipped, got %q", svc.validateTok)
	}
}

func TestAdminOnly(t *testing.T) {
	svc := &fakeService{validateUser: authservices.User{ID: 1, Email: "u@b.co", Role: "member"}, adminErr: authservices.ErrForbidden}
	nextCalled := false
	h := AdminOnly(svc, nil, func(http.ResponseWriter, *http.Request, store.User) { nextCalled = true })

	req := httptest.NewRequest(http.MethodPost, "/v1/projects", nil)
	req.Header.Set("Authorization", "Bearer tok")
	rec := httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" || nextCalled {
		t.Fatalf("forbidden status=%d body=%s next=%v", rec.Code, rec.Body.String(), nextCalled)
	}

	svc.adminErr = nil
	svc.validateUser.Role = "admin"
	rec = httptest.NewRecorder()
	h(rec, req)
	if rec.Code != http.StatusOK || !nextCalled {
		t.Fatalf("admin status=%d next=%v", rec.Code, nextCalled)
	}
}

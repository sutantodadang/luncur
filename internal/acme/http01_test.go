package acme_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/acme"
	"github.com/sutantodadang/luncur/internal/acme/acmetest"
)

func TestHTTP01RejectsPrivateTargetAndCleansToken(t *testing.T) {
	ch := acme.NewChallenges()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := (acme.HTTP01Solver{Challenges: ch}).Setup(ctx, "127.0.0.1", "abc", "abc.thumb")
	if err == nil {
		t.Fatal("HTTP-01 reported a private target ready without a public check")
	}
	rec := httptest.NewRecorder()
	ch.ServeHTTP(rec, httptest.NewRequest("GET", acme.ChallengePath+"abc", nil))
	if rec.Code != 404 {
		t.Fatal("failed self-check left challenge token active")
	}
}

func TestHTTP01WaitsBeforeAcceptingChallenge(t *testing.T) {
	tokens := acme.NewChallenges()
	var probes, validations atomic.Int32
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "www.example.com" || r.URL.Path != acme.ChallengePath+"tok-e2e" {
			t.Errorf("unexpected self-check %s %s", r.Host, r.URL.Path)
		}
		switch probes.Add(1) {
		case 1:
			w.WriteHeader(503)
		case 2:
			_, _ = w.Write([]byte(strings.Repeat("x", 5000)))
		default:
			tokens.ServeHTTP(w, r)
		}
	}))
	defer gateway.Close()
	caView := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if probes.Load() < 3 {
			t.Error("CA validation requested before propagation")
		}
		validations.Add(1)
		tokens.ServeHTTP(w, r)
	}))
	defer caView.Close()
	ca := acmetest.New(t, strings.TrimPrefix(caView.URL, "http://"))
	key, err := acme.GenerateAccountKey()
	if err != nil {
		t.Fatal(err)
	}
	issuer := acme.Issuer{DirectoryURL: ca.DirectoryURL(), AccountKey: key, Solver: acme.HTTP01Solver{
		Challenges: tokens, Transport: acmetest.ChallengeTransport(gateway), Interval: time.Millisecond, Timeout: time.Second}}
	if _, _, _, err := issuer.Issue(t.Context(), "www.example.com"); err != nil {
		t.Fatal(err)
	}
	if probes.Load() != 3 || validations.Load() != 1 {
		t.Fatalf("probes %d, validations %d", probes.Load(), validations.Load())
	}
	rec := httptest.NewRecorder()
	tokens.ServeHTTP(rec, httptest.NewRequest("GET", acme.ChallengePath+"tok-e2e", nil))
	if rec.Code != 404 {
		t.Fatal("token leaked after success")
	}
}

func TestHTTP01WrongBodyTimeoutAndRedirect(t *testing.T) {
	for _, tc := range []struct{ body, redirect string }{
		{"abc.thumbX", ""}, {"abc", ""}, {"", "http://169.254.169.254/private"}, {"", "https://other.example.org/path"},
	} {
		tokens := acme.NewChallenges()
		gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != "example.org" {
				t.Errorf("followed unsafe redirect to %s", r.Host)
			}
			if tc.redirect != "" {
				http.Redirect(w, r, tc.redirect, http.StatusFound)
				return
			}
			_, _ = w.Write([]byte(tc.body))
		}))
		solver := acme.HTTP01Solver{Challenges: tokens, Transport: acmetest.ChallengeTransport(gateway), Timeout: 60 * time.Millisecond, Interval: 5 * time.Millisecond}
		_, err := solver.Setup(t.Context(), "example.org", "abc", "abc.thumb")
		gateway.Close()
		if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "abc.thumb") {
			t.Fatalf("bad propagation result %v", err)
		}
		rec := httptest.NewRecorder()
		tokens.ServeHTTP(rec, httptest.NewRequest("GET", acme.ChallengePath+"abc", nil))
		if rec.Code != 404 {
			t.Fatal("token leaked after timeout")
		}
	}
}

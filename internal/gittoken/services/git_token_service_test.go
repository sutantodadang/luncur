package services

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeGitTokenRepository struct {
	calls  int
	appID  int64
	sealed []byte
	err    error
}

func (f *fakeGitTokenRepository) SetGitToken(_ context.Context, appID int64, sealed []byte) error {
	f.calls++
	f.appID = appID
	f.sealed = sealed
	return f.err
}

type fakeSealer struct {
	calls int
	plain []byte
	out   []byte
	err   error
}

func (f *fakeSealer) Seal(plain []byte) ([]byte, error) {
	f.calls++
	f.plain = plain
	return f.out, f.err
}

func TestSetSealsAndStoresToken(t *testing.T) {
	repo := &fakeGitTokenRepository{}
	sealer := &fakeSealer{out: []byte("sealed")}
	svc := NewService(repo, sealer)
	if err := svc.Set(context.Background(), App{ID: 7, SourceType: "git"}, "ghp_secret"); err != nil {
		t.Fatal(err)
	}
	if string(sealer.plain) != "ghp_secret" || sealer.calls != 1 {
		t.Fatalf("sealer calls=%d plain=%q", sealer.calls, sealer.plain)
	}
	if repo.calls != 1 || repo.appID != 7 || string(repo.sealed) != "sealed" {
		t.Fatalf("repo calls=%d app=%d sealed=%q", repo.calls, repo.appID, repo.sealed)
	}
}

func TestClearStoresNilToken(t *testing.T) {
	repo := &fakeGitTokenRepository{}
	svc := NewService(repo, nil)
	if err := svc.Clear(context.Background(), App{ID: 9, SourceType: "git"}); err != nil {
		t.Fatal(err)
	}
	if repo.calls != 1 || repo.appID != 9 || repo.sealed != nil {
		t.Fatalf("repo calls=%d app=%d sealed=%v", repo.calls, repo.appID, repo.sealed)
	}
}

func TestSetAndClearValidateBeforeCallingAdapters(t *testing.T) {
	repo := &fakeGitTokenRepository{}
	sealer := &fakeSealer{out: []byte("sealed")}
	svc := NewService(repo, sealer)
	if err := svc.Set(context.Background(), App{ID: 1, SourceType: "git", Ejected: true}, "x"); !errors.Is(err, ErrAppEjected) {
		t.Fatalf("set ejected err=%v", err)
	}
	if err := svc.Clear(context.Background(), App{ID: 1, SourceType: "git", Ejected: true}); !errors.Is(err, ErrAppEjected) {
		t.Fatalf("clear ejected err=%v", err)
	}
	if err := svc.Set(context.Background(), App{ID: 1, SourceType: "tarball"}, "x"); !errors.Is(err, ErrGitTokenNeedsGit) {
		t.Fatalf("non-git err=%v", err)
	}
	if repo.calls != 0 || sealer.calls != 0 {
		t.Fatalf("adapters called: repo=%d sealer=%d", repo.calls, sealer.calls)
	}
}

func TestSetSealerUnavailableAndFailures(t *testing.T) {
	repo := &fakeGitTokenRepository{}
	svc := NewService(repo, nil)
	if err := svc.Set(context.Background(), App{ID: 1, SourceType: "git"}, "x"); !errors.Is(err, ErrSealerUnavailable) {
		t.Fatalf("nil sealer err=%v", err)
	}

	svc = NewService(repo, &fakeSealer{err: ErrSealerUnavailable})
	if err := svc.Set(context.Background(), App{ID: 1, SourceType: "git"}, "x"); err != ErrSealerUnavailable {
		t.Fatalf("unavailable sealer err=%v", err)
	}

	svc = NewService(repo, &fakeSealer{err: errors.New("boom")})
	err := svc.Set(context.Background(), App{ID: 1, SourceType: "git"}, "x")
	if err == nil || !strings.Contains(err.Error(), "seal git token: boom") {
		t.Fatalf("seal failure err=%v", err)
	}
	if repo.calls != 0 {
		t.Fatalf("repo called on seal failure: %d", repo.calls)
	}
}

func TestSetAndClearPropagateRepositoryErrors(t *testing.T) {
	repo := &fakeGitTokenRepository{err: errors.New("db down")}
	svc := NewService(repo, &fakeSealer{out: []byte("sealed")})
	if err := svc.Set(context.Background(), App{ID: 1, SourceType: "git"}, "x"); !errors.Is(err, repo.err) {
		t.Fatalf("set repo err=%v", err)
	}
	if err := svc.Clear(context.Background(), App{ID: 1, SourceType: "git"}); !errors.Is(err, repo.err) {
		t.Fatalf("clear repo err=%v", err)
	}
}

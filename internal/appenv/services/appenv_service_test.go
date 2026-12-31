package services

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeAppEnvRepo struct {
	setKey     string
	setValue   []byte
	setAppID   int64
	unsetKey   string
	unsetAppID int64
	replaced   map[string][]byte
	replaceID  int64
	listID     int64
	list       map[string][]byte
	err        error
	setCalls   int
	unsetCalls int
	replCalls  int
}

func (f *fakeAppEnvRepo) SetEnv(_ context.Context, appID int64, key string, sealed []byte) error {
	f.setCalls++
	f.setAppID, f.setKey, f.setValue = appID, key, sealed
	return f.err
}

func (f *fakeAppEnvRepo) UnsetEnv(_ context.Context, appID int64, key string) error {
	f.unsetCalls++
	f.unsetAppID, f.unsetKey = appID, key
	return f.err
}

func (f *fakeAppEnvRepo) ReplaceEnv(_ context.Context, appID int64, vars map[string][]byte) error {
	f.replCalls++
	f.replaceID, f.replaced = appID, vars
	return f.err
}

func (f *fakeAppEnvRepo) ListEnv(_ context.Context, appID int64) (map[string][]byte, error) {
	f.listID = appID
	return f.list, f.err
}

func TestValidateKey(t *testing.T) {
	for _, key := range []string{"DB_URL", "A", "_X1", "ABC_123"} {
		if err := ValidateKey(key); err != nil {
			t.Errorf("ValidateKey(%q) = %v", key, err)
		}
	}
	for _, key := range []string{"", "lowercase", "1ABC", "A-B", "A B"} {
		err := ValidateKey(key)
		var ve *ValidationError
		if !errors.As(err, &ve) || !strings.Contains(err.Error(), "invalid env key") {
			t.Errorf("ValidateKey(%q) = %v, want ValidationError", key, err)
		}
	}
}

func TestSetEnvValidatesBeforeDelegating(t *testing.T) {
	repo := &fakeAppEnvRepo{}
	svc := NewService(repo)
	if err := svc.SetEnv(context.Background(), 1, "bad-key", []byte("x")); err == nil {
		t.Fatal("invalid key accepted")
	}
	if repo.setCalls != 0 {
		t.Fatalf("repo called %d times for invalid key", repo.setCalls)
	}

	if err := svc.SetEnv(context.Background(), 7, "DB_URL", []byte("sealed")); err != nil {
		t.Fatal(err)
	}
	if repo.setCalls != 1 || repo.setAppID != 7 || repo.setKey != "DB_URL" || string(repo.setValue) != "sealed" {
		t.Fatalf("set delegation = id=%d key=%q val=%q calls=%d", repo.setAppID, repo.setKey, repo.setValue, repo.setCalls)
	}
}

func TestReplaceEnvValidatesAllKeysBeforeDelegating(t *testing.T) {
	repo := &fakeAppEnvRepo{}
	svc := NewService(repo)
	if err := svc.ReplaceEnv(context.Background(), 1, map[string][]byte{
		"GOOD":    []byte("ok"),
		"bad-key": []byte("x"),
	}); err == nil {
		t.Fatal("invalid key accepted")
	}
	if repo.replCalls != 0 {
		t.Fatal("repo ReplaceEnv called despite invalid key")
	}

	vars := map[string][]byte{"GOOD": []byte("ok")}
	if err := svc.ReplaceEnv(context.Background(), 3, vars); err != nil {
		t.Fatal(err)
	}
	if repo.replCalls != 1 || repo.replaceID != 3 || len(repo.replaced) != 1 || string(repo.replaced["GOOD"]) != "ok" {
		t.Fatalf("replace delegation = id=%d vars=%v calls=%d", repo.replaceID, repo.replaced, repo.replCalls)
	}
}

func TestUnsetAndListDelegate(t *testing.T) {
	repo := &fakeAppEnvRepo{list: map[string][]byte{"A": []byte("x")}}
	svc := NewService(repo)
	ctx := context.Background()

	if err := svc.UnsetEnv(ctx, 5, "A"); err != nil {
		t.Fatal(err)
	}
	if repo.unsetCalls != 1 || repo.unsetAppID != 5 || repo.unsetKey != "A" {
		t.Fatalf("unset delegation = id=%d key=%q calls=%d", repo.unsetAppID, repo.unsetKey, repo.unsetCalls)
	}
	got, err := svc.ListEnv(ctx, 9)
	if err != nil || string(got["A"]) != "x" || repo.listID != 9 {
		t.Fatalf("list = %v, %v id=%d", got, err, repo.listID)
	}

	boom := errors.New("boom")
	repo.err = boom
	if err := svc.UnsetEnv(ctx, 5, "A"); !errors.Is(err, boom) {
		t.Fatalf("unset err = %v", err)
	}
	if _, err := svc.ListEnv(ctx, 9); !errors.Is(err, boom) {
		t.Fatalf("list err = %v", err)
	}
}

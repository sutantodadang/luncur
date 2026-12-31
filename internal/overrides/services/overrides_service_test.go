package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sutantodadang/luncur/internal/overrides/repositories"
)

type fakeOverridesRepo struct {
	store   map[int64]map[string]string
	setErr  error
	listErr error
	delErr  error
	calls   int
}

func (f *fakeOverridesRepo) SetOverride(_ context.Context, appID int64, kind, patchJSON string) error {
	f.calls++
	if f.setErr != nil {
		return f.setErr
	}
	if f.store == nil {
		f.store = map[int64]map[string]string{}
	}
	if f.store[appID] == nil {
		f.store[appID] = map[string]string{}
	}
	f.store[appID][kind] = patchJSON
	return nil
}

func (f *fakeOverridesRepo) ListOverrides(_ context.Context, appID int64) (map[string]string, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	out := map[string]string{}
	for k, v := range f.store[appID] {
		out[k] = v
	}
	return out, nil
}

func (f *fakeOverridesRepo) DeleteOverride(_ context.Context, appID int64, kind string) error {
	if f.delErr != nil {
		return f.delErr
	}
	if _, ok := f.store[appID][kind]; !ok {
		return repositories.ErrNotFound
	}
	delete(f.store[appID], kind)
	return nil
}

func TestValidateOverrideCases(t *testing.T) {
	bad := []struct {
		kind, patch, want string
	}{
		{"Pod", `{}`, `unsupported kind "Pod"`},
		{"Deployment", `not json`, "override patch must be a JSON object"},
		{"Deployment", `null`, "override patch must be a JSON object"},
		{"Deployment", `{"metadata":{"name":"x"}}`, `override may not set "metadata.name"`},
		{"Deployment", `{"metadata":{"namespace":"x"}}`, `override may not set "metadata.namespace"`},
		{"Deployment", `{"spec":{"template":{"spec":{"hostPath":{}}}}}`, `override may not set "hostPath volumes"`},
		{"Deployment", `{"spec":{"template":{"spec":{"privileged":true}}}}`, `override may not set "privileged"`},
		{"CronJob", `{"spec":{"jobTemplate":{"spec":{"template":{"spec":{"hostNetwork":true}}}}}}`, `override may not set "hostNetwork"`},
		{"Ingress", `{"spec":{"rules":[]}}`, `override may not set "spec.rules"`},
		{"Ingress", `{"spec":{"defaultBackend":{}}}`, `override may not set "spec.defaultBackend"`},
		{"Service", `{"spec":{"externalIPs":["1.2.3.4"]}}`, `override may not set "externalIPs"`},
		{"Service", `{"spec":{"nodePort":80}}`, `override may not set "nodePort"`},
		{"Service", `{"spec":{"type":"NodePort"}}`, `override may not set spec.type NodePort`},
	}
	for _, c := range bad {
		err := ValidateOverride(c.kind, c.patch)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %s: err = %v, want containing %q", c.kind, c.patch, err, c.want)
		}
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Errorf("%s %s: want *ValidationError, got %T", c.kind, c.patch, err)
		}
	}

	good := []struct{ kind, patch string }{
		{"Deployment", `{"spec":{"template":{"spec":{"containers":[{"name":"app"}]}}}}`},
		{"CronJob", `{"spec":{"schedule":"*/10 * * * *"}}`},
		{"Ingress", `{"metadata":{"labels":{"team":"x"}}}`},
		{"Service", `{"spec":{"type":"ClusterIP","ports":[{"port":80}]}}`},
	}
	for _, c := range good {
		if err := ValidateOverride(c.kind, c.patch); err != nil {
			t.Errorf("%s %s: unexpected error %v", c.kind, c.patch, err)
		}
	}
}

func TestServiceSetOverrideValidatesBeforePersisting(t *testing.T) {
	repo := &fakeOverridesRepo{}
	svc := NewService(repo)
	ctx := context.Background()

	if err := svc.SetOverride(ctx, 7, "Pod", `{}`); err == nil {
		t.Fatal("unsupported kind accepted")
	}
	if repo.calls != 0 {
		t.Fatalf("invalid override reached repo %d times", repo.calls)
	}

	if err := svc.SetOverride(ctx, 7, "Deployment", `{"metadata":{"labels":{"a":"b"}}}`); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Overrides(ctx, 7)
	if err != nil {
		t.Fatal(err)
	}
	if got["Deployment"] != `{"metadata":{"labels":{"a":"b"}}}` {
		t.Fatalf("overrides = %v", got)
	}
	if err := svc.DeleteOverride(ctx, 7, "Deployment"); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteOverride(ctx, 7, "Deployment"); !errors.Is(err, repositories.ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
}

func TestServicePropagatesRepositoryErrors(t *testing.T) {
	boom := errors.New("boom")
	repo := &fakeOverridesRepo{setErr: boom, listErr: boom, delErr: boom}
	svc := NewService(repo)
	ctx := context.Background()

	if err := svc.SetOverride(ctx, 1, "Deployment", `{}`); !errors.Is(err, boom) {
		t.Fatalf("set err = %v", err)
	}
	if _, err := svc.Overrides(ctx, 1); !errors.Is(err, boom) {
		t.Fatalf("list err = %v", err)
	}
	if err := svc.DeleteOverride(ctx, 1, "Deployment"); !errors.Is(err, boom) {
		t.Fatalf("delete err = %v", err)
	}
}

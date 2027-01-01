package services

import (
	"context"
	"errors"
	"testing"
)

type fakeUpdater struct {
	got string
	err error
}

func (f *fakeUpdater) SetDeploymentImage(_ context.Context, ns, name, container, image string) error {
	f.got = ns + "/" + name + "/" + container + "/" + image
	return f.err
}

func TestSelfUpdateServiceResolvesAndApplies(t *testing.T) {
	up := &fakeUpdater{}
	svc := NewSelfUpdateService(up, "luncur-system")
	img, err := svc.UpdateServerImage(context.Background(), "v9.9.9", "")
	if err != nil || img != "ghcr.io/sutantodadang/luncur:v9.9.9" || up.got != "luncur-system/luncur/luncur/ghcr.io/sutantodadang/luncur:v9.9.9" {
		t.Fatalf("img=%q updater=%q err=%v", img, up.got, err)
	}
	img, err = svc.UpdateServerImage(context.Background(), "", "custom/image:v1")
	if err != nil || img != "custom/image:v1" {
		t.Fatalf("explicit img=%q err=%v", img, err)
	}
	if _, err := svc.UpdateServerImage(context.Background(), "bad-tag", ""); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("invalid tag err=%v", err)
	}
	up.err = errors.New("patch failed")
	if _, err := svc.UpdateServerImage(context.Background(), "v1.0.0", ""); err == nil {
		t.Fatal("expected updater error")
	}
	svc = NewSelfUpdateService(nil, "luncur-system")
	if _, err := svc.UpdateServerImage(context.Background(), "v1.0.0", ""); !errors.Is(err, ErrKubeUnavailable) {
		t.Fatalf("no kube err=%v", err)
	}
}

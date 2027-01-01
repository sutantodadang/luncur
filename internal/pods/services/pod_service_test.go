package services

import (
	"context"
	"errors"
	"testing"

	"github.com/sutantodadang/luncur/internal/pods/repositories"
)

type fakePodRepo struct {
	pods []repositories.PodInfo
	err  error
}

func (f *fakePodRepo) AppPodInfos(context.Context, string, string) ([]repositories.PodInfo, error) {
	return f.pods, f.err
}

func TestPodService(t *testing.T) {
	pods := []repositories.PodInfo{{Name: "web-1", Phase: "Running"}}
	svc := NewPodQueryService(&fakePodRepo{pods: pods})
	got, err := svc.AppPods(context.Background(), "ns", "web")
	if err != nil || len(got) != 1 || got[0].Name != "web-1" {
		t.Fatalf("pods = %+v err=%v", got, err)
	}
	if _, err := NewPodQueryService(nil).AppPods(context.Background(), "ns", "web"); !errors.Is(err, ErrKubeUnavailable) {
		t.Fatalf("nil kube err=%v", err)
	}
	svc = NewPodQueryService(&fakePodRepo{err: errors.New("kube down")})
	if _, err := svc.AppPods(context.Background(), "ns", "web"); err == nil {
		t.Fatal("expected error")
	}
}

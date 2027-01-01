package repositories

import (
	"context"
	"errors"
	"io"

	"github.com/sutantodadang/luncur/internal/kube"
)

var ErrKubeUnavailable = errors.New("kubernetes is not configured")

type KubeLogRepository struct {
	kube *kube.Client
}

func NewKubeLogRepository(kc *kube.Client) *KubeLogRepository {
	return &KubeLogRepository{kube: kc}
}

func (r *KubeLogRepository) PodsBySelector(ctx context.Context, namespace, selector string) ([]string, error) {
	if r.kube == nil {
		return nil, ErrKubeUnavailable
	}
	return r.kube.AppPodsBySelector(ctx, namespace, selector)
}

func (r *KubeLogRepository) PodLogStream(ctx context.Context, namespace, pod string, follow bool, tailLines, sinceSeconds int64) (io.ReadCloser, error) {
	if r.kube == nil {
		return nil, ErrKubeUnavailable
	}
	return r.kube.PodLogStream(ctx, namespace, pod, follow, tailLines, sinceSeconds)
}

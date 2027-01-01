package repositories

import (
	"context"

	"github.com/sutantodadang/luncur/internal/kube"
)

type KubePodRepository struct {
	client *kube.Client
}

func NewKubePodRepository(client *kube.Client) *KubePodRepository {
	return &KubePodRepository{client: client}
}

func (r *KubePodRepository) AppPodInfos(ctx context.Context, namespace, app string) ([]PodInfo, error) {
	list, err := r.client.AppPodInfos(ctx, namespace, app)
	if err != nil {
		return nil, err
	}
	out := make([]PodInfo, len(list))
	for i, p := range list {
		out[i] = PodInfo{
			Name: p.Name, Phase: p.Phase, Reason: p.Reason, Ready: p.Ready,
			Restarts: p.Restarts, Node: p.Node, StartedAt: p.StartedAt,
			CPUMilli: p.CPUMilli, MemoryMiB: p.MemoryMiB, MetricsOK: p.MetricsOK,
			ExitReason: p.ExitReason, ExitCode: p.ExitCode,
		}
	}
	return out, nil
}

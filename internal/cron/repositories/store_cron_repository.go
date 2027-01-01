package repositories

import (
	"context"
	"errors"

	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/store"
)

// StoreCronRepository combines store persistence and kube cron operations.
type StoreCronRepository struct {
	store *store.Store
	kube  *kube.Client
}

func NewStoreCronRepository(st *store.Store, kc *kube.Client) *StoreCronRepository {
	return &StoreCronRepository{store: st, kube: kc}
}

func (r *StoreCronRepository) SetSuspended(ctx context.Context, appID int64, suspend bool) error {
	return r.store.SetAppSuspended(appID, suspend)
}

func (r *StoreCronRepository) LatestDeploymentLive(ctx context.Context, appID int64) (bool, error) {
	d, err := r.store.LatestDeployment(appID)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return d.Status == "live", nil
}

func (r *StoreCronRepository) TriggerCronJob(ctx context.Context, namespace, app string, stamp int64) (string, error) {
	if r.kube == nil {
		return "", ErrKubeUnavailable
	}
	return r.kube.TriggerCronJob(ctx, namespace, app, stamp)
}

func (r *StoreCronRepository) CronRuns(ctx context.Context, namespace, app string) ([]Run, error) {
	if r.kube == nil {
		return nil, ErrKubeUnavailable
	}
	list, err := r.kube.CronRuns(ctx, namespace, app)
	if err != nil {
		return nil, err
	}
	out := make([]Run, len(list))
	for i, run := range list {
		out[i] = Run{Name: run.Name, Status: run.Status, StartTime: run.StartTime, CompletionTime: run.CompletionT}
	}
	return out, nil
}

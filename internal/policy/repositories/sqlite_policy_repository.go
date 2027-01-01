package repositories

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type SQLitePolicyRepository struct {
	db *sql.DB
}

func NewSQLitePolicyRepository(db *sql.DB) *SQLitePolicyRepository {
	return &SQLitePolicyRepository{db: db}
}

func (r *SQLitePolicyRepository) GetAppPolicy(ctx context.Context, appID int64) (AppPolicy, error) {
	p := AppPolicy{AppID: appID}
	var steps string
	err := r.db.QueryRowContext(ctx,
		`SELECT auto_rollback, rollout_timeout, probe, security, strategy, canary_steps, canary_interval, canary_min_success, bluegreen_keep
		 FROM app_policies WHERE app_id = ?`, appID,
	).Scan(&p.AutoRollback, &p.RolloutTimeout, &p.Probe, &p.Security, &p.Strategy, &steps, &p.CanaryInterval, &p.CanaryMinSuccess, &p.BlueGreenKeep)
	if errors.Is(err, sql.ErrNoRows) {
		return AppPolicy{}, ErrNotFound
	}
	if err != nil {
		return AppPolicy{}, err
	}
	if p.CanarySteps, err = ParseCanarySteps(steps); err != nil {
		p.CanarySteps = DefaultAppPolicy(appID).CanarySteps
	}
	return p, nil
}

func (r *SQLitePolicyRepository) SaveAppPolicy(ctx context.Context, p AppPolicy) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO app_policies (app_id, auto_rollback, rollout_timeout, probe, security, strategy, canary_steps, canary_interval, canary_min_success, bluegreen_keep)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (app_id) DO UPDATE SET
		   auto_rollback = excluded.auto_rollback, rollout_timeout = excluded.rollout_timeout,
		   probe = excluded.probe, security = excluded.security, strategy = excluded.strategy,
		   canary_steps = excluded.canary_steps, canary_interval = excluded.canary_interval,
		   canary_min_success = excluded.canary_min_success, bluegreen_keep = excluded.bluegreen_keep`,
		p.AppID, p.AutoRollback, p.RolloutTimeout, p.Probe, p.Security, p.Strategy,
		FormatCanarySteps(p.CanarySteps), p.CanaryInterval, p.CanaryMinSuccess, p.BlueGreenKeep)
	return err
}

func (r *SQLitePolicyRepository) CopyAppPolicy(ctx context.Context, fromAppID, toAppID int64) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO app_policies (app_id, auto_rollback, rollout_timeout, probe, security, strategy, canary_steps, canary_interval, canary_min_success, bluegreen_keep)
		 SELECT ?, auto_rollback, rollout_timeout, probe, security, strategy, canary_steps, canary_interval, canary_min_success, bluegreen_keep
		 FROM app_policies WHERE app_id = ?`, toAppID, fromAppID)
	return err
}

func (r *SQLitePolicyRepository) GetDeployOutcome(ctx context.Context, deployID string) (DeployOutcome, error) {
	var o DeployOutcome
	err := r.db.QueryRowContext(ctx,
		`SELECT fail_reason, ready_at, ready, want FROM deployment_outcomes WHERE deploy_id = ?`, deployID).
		Scan(&o.FailReason, &o.ReadyAt, &o.Ready, &o.Want)
	if errors.Is(err, sql.ErrNoRows) {
		return DeployOutcome{}, nil
	}
	return o, err
}

func (r *SQLitePolicyRepository) SetDeployProgress(ctx context.Context, deployID string, ready, want int) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO deployment_outcomes (deploy_id, ready, want) VALUES (?, ?, ?)
		 ON CONFLICT (deploy_id) DO UPDATE SET ready = excluded.ready, want = excluded.want`,
		deployID, ready, want)
	return err
}

func (r *SQLitePolicyRepository) SetDeployFailReason(ctx context.Context, deployID, reason string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO deployment_outcomes (deploy_id, fail_reason) VALUES (?, ?)
		 ON CONFLICT (deploy_id) DO UPDATE SET fail_reason = excluded.fail_reason`,
		deployID, reason)
	return err
}

func (r *SQLitePolicyRepository) SetDeployReady(ctx context.Context, deployID string, at time.Time) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO deployment_outcomes (deploy_id, ready_at) VALUES (?, ?)
		 ON CONFLICT (deploy_id) DO UPDATE SET ready_at = excluded.ready_at`,
		deployID, at.UTC().Format(time.RFC3339))
	return err
}

package repositories

import (
	"context"
	"database/sql"
	"errors"
)

type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db}
}

const rolloutCols = `deploy_id, app_id, strategy, step, weight, phase, step_started_at, probes_ok, probes_total, note, updated_at`

func scanRollout(sc rowScanner) (Rollout, error) {
	var r Rollout
	err := sc.Scan(&r.DeployID, &r.AppID, &r.Strategy, &r.Step, &r.Weight, &r.Phase, &r.StepStartedAt, &r.ProbesOK, &r.ProbesTotal, &r.Note, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Rollout{}, ErrNotFound
	}
	return r, err
}

type rowScanner interface{ Scan(dest ...any) error }

func (r *SQLiteRepository) Create(ctx context.Context, deployID string, appID int64, strategy string) (Rollout, error) {
	if _, err := r.db.ExecContext(ctx, `INSERT INTO rollouts (deploy_id, app_id, strategy) VALUES (?, ?, ?)`, deployID, appID, strategy); err != nil {
		return Rollout{}, err
	}
	return r.Get(ctx, deployID)
}

func (r *SQLiteRepository) Get(ctx context.Context, deployID string) (Rollout, error) {
	return scanRollout(r.db.QueryRowContext(ctx, `SELECT `+rolloutCols+` FROM rollouts WHERE deploy_id = ?`, deployID))
}

func (r *SQLiteRepository) Active(ctx context.Context, appID int64) (Rollout, error) {
	return scanRollout(r.db.QueryRowContext(ctx, `SELECT `+rolloutCols+` FROM rollouts
		WHERE app_id = ? AND phase NOT IN ('done','aborted') ORDER BY rowid DESC LIMIT 1`, appID))
}

func (r *SQLiteRepository) SetStep(ctx context.Context, deployID string, step, weight int) error {
	_, err := r.db.ExecContext(ctx, `UPDATE rollouts SET step = ?, weight = ?, phase = 'stepping', probes_ok = 0, probes_total = 0,
		step_started_at = datetime('now'), updated_at = datetime('now') WHERE deploy_id = ?`, step, weight, deployID)
	return err
}

func (r *SQLiteRepository) SetPhase(ctx context.Context, deployID, phase, note string) error {
	_, err := r.db.ExecContext(ctx, `UPDATE rollouts SET phase = ?, note = CASE WHEN ? = '' THEN note ELSE ? END,
		updated_at = datetime('now') WHERE deploy_id = ?`, phase, note, note, deployID)
	return err
}

func (r *SQLiteRepository) RequestPhase(ctx context.Context, deployID, phase string) (bool, error) {
	res, err := r.db.ExecContext(ctx, `UPDATE rollouts SET phase = ?, updated_at = datetime('now')
		WHERE deploy_id = ? AND phase IN ('starting','stepping')`, phase, deployID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (r *SQLiteRepository) AddProbe(ctx context.Context, deployID string, ok bool) error {
	okN := 0
	if ok {
		okN = 1
	}
	_, err := r.db.ExecContext(ctx, `UPDATE rollouts SET probes_ok = probes_ok + ?, probes_total = probes_total + 1,
		updated_at = datetime('now') WHERE deploy_id = ?`, okN, deployID)
	return err
}

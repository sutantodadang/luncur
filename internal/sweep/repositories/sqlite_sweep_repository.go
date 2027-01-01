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

const sweepCols = `id, app_id, metric, direction, max_trials, parallel, early_stop, nodes, framework, seed, status, warning, created_by, created_at`

func scanSweep(row *sql.Row) (Sweep, error) {
	var sw Sweep
	var earlyStop int
	err := row.Scan(&sw.ID, &sw.AppID, &sw.Metric, &sw.Direction, &sw.MaxTrials, &sw.Parallel,
		&earlyStop, &sw.Nodes, &sw.Framework, &sw.Seed, &sw.Status, &sw.Warning, &sw.CreatedBy, &sw.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Sweep{}, ErrNotFound
	}
	sw.EarlyStop = earlyStop != 0
	return sw, err
}

const sweepTrialCols = `id, sweep_id, run_id, params_json, metric_value, metric_step, state, created_at`

func scanSweepTrialRows(rows *sql.Rows) (SweepTrial, error) {
	var tr SweepTrial
	err := rows.Scan(&tr.ID, &tr.SweepID, &tr.RunID, &tr.ParamsJSON, &tr.MetricValue, &tr.MetricStep, &tr.State, &tr.CreatedAt)
	return tr, err
}

// Create inserts a sweep (status "running") plus one pending trial per
// entry in trialParams, in a single transaction, then reads the stored rows.
func (r *SQLiteRepository) Create(ctx context.Context, sw Sweep, id string, trialIDs, trialParams []string) (Sweep, []SweepTrial, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return Sweep{}, nil, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO sweeps (id, app_id, metric, direction, max_trials, parallel, early_stop, nodes, framework, seed, status, created_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'running', ?)`,
		id, sw.AppID, sw.Metric, sw.Direction, sw.MaxTrials, sw.Parallel, sw.EarlyStop, sw.Nodes, sw.Framework, sw.Seed, sw.CreatedBy,
	); err != nil {
		return Sweep{}, nil, err
	}

	for i, params := range trialParams {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO sweep_trials (id, sweep_id, params_json, state) VALUES (?, ?, ?, 'pending')`,
			trialIDs[i], id, params,
		); err != nil {
			return Sweep{}, nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return Sweep{}, nil, err
	}

	got, err := r.Get(ctx, id)
	if err != nil {
		return Sweep{}, nil, err
	}
	trials, err := r.ListTrials(ctx, id)
	if err != nil {
		return Sweep{}, nil, err
	}
	return got, trials, nil
}

func (r *SQLiteRepository) Get(ctx context.Context, id string) (Sweep, error) {
	return scanSweep(r.db.QueryRowContext(ctx, `SELECT `+sweepCols+` FROM sweeps WHERE id = ?`, id))
}

// List returns an app's sweeps, newest first, capped at 50.
func (r *SQLiteRepository) List(ctx context.Context, appID int64) ([]Sweep, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+sweepCols+` FROM sweeps WHERE app_id = ? ORDER BY rowid DESC LIMIT 50`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Sweep
	for rows.Next() {
		var sw Sweep
		var earlyStop int
		if err := rows.Scan(&sw.ID, &sw.AppID, &sw.Metric, &sw.Direction, &sw.MaxTrials, &sw.Parallel,
			&earlyStop, &sw.Nodes, &sw.Framework, &sw.Seed, &sw.Status, &sw.Warning, &sw.CreatedBy, &sw.CreatedAt); err != nil {
			return nil, err
		}
		sw.EarlyStop = earlyStop != 0
		out = append(out, sw)
	}
	return out, rows.Err()
}

// Active returns every sweep with status "running", across all apps — the
// set the server's sweep loop drives each tick.
func (r *SQLiteRepository) Active(ctx context.Context) ([]Sweep, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+sweepCols+` FROM sweeps WHERE status = 'running'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Sweep
	for rows.Next() {
		var sw Sweep
		var earlyStop int
		if err := rows.Scan(&sw.ID, &sw.AppID, &sw.Metric, &sw.Direction, &sw.MaxTrials, &sw.Parallel,
			&earlyStop, &sw.Nodes, &sw.Framework, &sw.Seed, &sw.Status, &sw.Warning, &sw.CreatedBy, &sw.CreatedAt); err != nil {
			return nil, err
		}
		sw.EarlyStop = earlyStop != 0
		out = append(out, sw)
	}
	return out, rows.Err()
}

// Finish marks a sweep terminal. Guarded so a late tick that read the sweep
// while it was running cannot overwrite an already-terminal status.
func (r *SQLiteRepository) Finish(ctx context.Context, id, status string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE sweeps SET status = ? WHERE id = ? AND status NOT IN ('done','stopped','failed')`, status, id)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		var n int
		if err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM sweeps WHERE id = ?`, id).Scan(&n); err == nil && n > 0 {
			return ErrAlreadyFinished
		}
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteRepository) SetWarning(ctx context.Context, id, warning string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE sweeps SET warning = ? WHERE id = ?`, warning, id)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

// ListTrials returns a sweep's trials, oldest first (insertion order).
func (r *SQLiteRepository) ListTrials(ctx context.Context, sweepID string) ([]SweepTrial, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+sweepTrialCols+` FROM sweep_trials WHERE sweep_id = ? ORDER BY rowid ASC`, sweepID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SweepTrial
	for rows.Next() {
		tr, err := scanSweepTrialRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, tr)
	}
	return out, rows.Err()
}

// MarkTrialLaunched transitions a trial pending -> running once its job_runs
// row exists.
func (r *SQLiteRepository) MarkTrialLaunched(ctx context.Context, trialID string, runID int64) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE sweep_trials SET run_id = ?, state = 'running' WHERE id = ? AND state = 'pending'`,
		runID, trialID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		// Distinguish "no such trial" from "trial isn't pending".
		if _, getErr := r.getTrial(ctx, trialID); errors.Is(getErr, ErrNotFound) {
			return ErrNotFound
		}
		return errors.New("trial not pending")
	}
	return nil
}

// FinishTrial transitions a running trial to done, failed, or pruned. A
// pending trial may also go straight to failed so a permanently unlaunchable
// trial does not stay pending forever.
func (r *SQLiteRepository) FinishTrial(ctx context.Context, trialID, state string, value *float64, step *int64) error {
	var v, st any
	if value != nil {
		v = *value
	}
	if step != nil {
		st = *step
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE sweep_trials SET state = ?, metric_value = ?, metric_step = ? WHERE id = ?
		 AND (state = 'running' OR (state = 'pending' AND ? = 'failed'))`,
		state, v, st, trialID, state)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		if _, getErr := r.getTrial(ctx, trialID); errors.Is(getErr, ErrNotFound) {
			return ErrNotFound
		}
		return errors.New("trial not running")
	}
	return nil
}

func (r *SQLiteRepository) getTrial(ctx context.Context, trialID string) (SweepTrial, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+sweepTrialCols+` FROM sweep_trials WHERE id = ?`, trialID)
	if err != nil {
		return SweepTrial{}, err
	}
	defer rows.Close()
	if !rows.Next() {
		return SweepTrial{}, ErrNotFound
	}
	return scanSweepTrialRows(rows)
}

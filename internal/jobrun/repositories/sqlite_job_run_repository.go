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

const jobRunCols = `id, app_id, status, nodes, framework, exit_code, started_at, finished_at`

func (r *SQLiteRepository) Create(ctx context.Context, appID int64, nodes int, framework string) (JobRun, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO job_runs (app_id, status, nodes, framework) VALUES (?, 'running', ?, ?)`,
		appID, nodes, framework)
	if err != nil {
		return JobRun{}, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return JobRun{}, err
	}
	return r.Get(ctx, id)
}

func (r *SQLiteRepository) Get(ctx context.Context, id int64) (JobRun, error) {
	return scanJobRun(r.db.QueryRowContext(ctx, `SELECT `+jobRunCols+` FROM job_runs WHERE id = ?`, id))
}

func scanJobRun(row *sql.Row) (JobRun, error) {
	var run JobRun
	err := row.Scan(&run.ID, &run.AppID, &run.Status, &run.Nodes, &run.Framework, &run.ExitCode, &run.StartedAt, &run.FinishedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return JobRun{}, ErrNotFound
	}
	return run, err
}

func (r *SQLiteRepository) Finish(ctx context.Context, id int64, status string, exitCode *int64) error {
	var code any
	if exitCode != nil {
		code = *exitCode
	}
	res, err := r.db.ExecContext(ctx,
		`UPDATE job_runs SET status = ?, exit_code = ?, finished_at = datetime('now') WHERE id = ?`,
		status, code, id)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteRepository) List(ctx context.Context, appID int64) ([]JobRun, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+jobRunCols+` FROM job_runs WHERE app_id = ? ORDER BY id DESC LIMIT 50`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobRuns(rows)
}

func (r *SQLiteRepository) Running(ctx context.Context) ([]JobRun, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT `+jobRunCols+` FROM job_runs WHERE status = 'running' ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanJobRuns(rows)
}

func scanJobRuns(rows *sql.Rows) ([]JobRun, error) {
	var out []JobRun
	for rows.Next() {
		var run JobRun
		if err := rows.Scan(&run.ID, &run.AppID, &run.Status, &run.Nodes, &run.Framework, &run.ExitCode, &run.StartedAt, &run.FinishedAt); err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

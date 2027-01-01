package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db}
}

// deploySelect selects every Deployment field, outcome included; scan rows
// with scanDeployment. Table alias d — order by d.rowid.
const deploySelect = `SELECT d.id, d.app_id, d.seq, d.status, d.image_ref, d.log_path, d.created_by, d.created_at, d.rolled_back_from,
  COALESCE(o.fail_reason, ''), COALESCE(o.ready_at, '')
  FROM deployments d LEFT JOIN deployment_outcomes o ON o.deploy_id = d.id`

type rowScanner interface{ Scan(dest ...any) error }

func scanDeployment(sc rowScanner) (Deployment, error) {
	var d Deployment
	var img, logp, rolledBackFrom sql.NullString
	err := sc.Scan(&d.ID, &d.AppID, &d.Seq, &d.Status, &img, &logp, &d.CreatedBy, &d.CreatedAt, &rolledBackFrom, &d.FailReason, &d.ReadyAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Deployment{}, ErrNotFound
	}
	if err != nil {
		return Deployment{}, err
	}
	d.ImageRef, d.LogPath = img.String, logp.String
	d.RolledBackFrom = rolledBackFrom.String
	return d, nil
}

func scanDeployments(rows *sql.Rows, err error) ([]Deployment, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Deployment
	for rows.Next() {
		d, err := scanDeployment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func nullableCreatedBy(createdBy int64) any {
	if createdBy == 0 {
		return nil
	}
	return createdBy
}

func (r *SQLiteRepository) Insert(ctx context.Context, p CreateParams) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO deployments (id, app_id, seq, status, image_ref, created_by)
		 VALUES (?, ?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM deployments WHERE app_id = ?), ?, ?, ?)`,
		p.ID, p.AppID, p.AppID, p.Status, p.ImageRef, nullableCreatedBy(p.CreatedBy))
	return err
}

func (r *SQLiteRepository) InsertRollback(ctx context.Context, p CreateParams) error {
	_, err := r.db.ExecContext(ctx, `INSERT INTO deployments (id, app_id, seq, status, image_ref, created_by, rolled_back_from)
		 VALUES (?, ?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM deployments WHERE app_id = ?), 'deploying', ?, ?, ?)`,
		p.ID, p.AppID, p.AppID, p.ImageRef, nullableCreatedBy(p.CreatedBy), p.RolledBackFrom)
	return err
}

func (r *SQLiteRepository) setColumn(ctx context.Context, column, value, id string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE deployments SET `+column+` = ? WHERE id = ?`, value, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteRepository) SetStatus(ctx context.Context, id, status string) error {
	return r.setColumn(ctx, "status", status, id)
}

func (r *SQLiteRepository) SetImage(ctx context.Context, id, imageRef string) error {
	return r.setColumn(ctx, "image_ref", imageRef, id)
}

func (r *SQLiteRepository) SetLog(ctx context.Context, id, logPath string) error {
	return r.setColumn(ctx, "log_path", logPath, id)
}

func (r *SQLiteRepository) Get(ctx context.Context, id string) (Deployment, error) {
	return scanDeployment(r.db.QueryRowContext(ctx, deploySelect+` WHERE d.id = ?`, id))
}

// Latest returns an app's most recently created deployment. Ordered by rowid
// (SQLite's implicit, monotonically-assigned-on-insert column), not id — id
// is an opaque id with no inherent order now.
func (r *SQLiteRepository) Latest(ctx context.Context, appID int64) (Deployment, error) {
	return scanDeployment(r.db.QueryRowContext(ctx, deploySelect+` WHERE d.app_id = ? ORDER BY d.rowid DESC LIMIT 1`, appID))
}

// LatestLive returns an app's most recent live deployment, used when the
// newest deployment row is failed/deploying but the previous release is still
// running and should keep receiving opportunistic syncs.
func (r *SQLiteRepository) LatestLive(ctx context.Context, appID int64) (Deployment, error) {
	return scanDeployment(r.db.QueryRowContext(ctx, deploySelect+` WHERE d.app_id = ? AND d.status = 'live' ORDER BY d.rowid DESC LIMIT 1`, appID))
}

// CountByApp returns an app's total deploy count (history table cap
// notwithstanding — COUNT is exact).
func (r *SQLiteRepository) CountByApp(ctx context.Context, appID int64) (int64, error) {
	var n int64
	err := r.db.QueryRowContext(ctx, `SELECT count(*) FROM deployments WHERE app_id = ?`, appID).Scan(&n)
	return n, err
}

// LatestStatusesForProject returns every app in projectID mapped to its
// latest deployment's status ("" for an app with no deployments yet) — the
// workspace tree's batch twin of calling Latest per app. One query for the
// whole project instead of N+1, via a correlated subquery picking each app's
// newest deployment row by rowid.
func (r *SQLiteRepository) LatestStatusesForProject(ctx context.Context, projectID int64) (map[int64]string, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT a.id, d.status FROM apps a
		 LEFT JOIN deployments d ON d.rowid = (
		   SELECT rowid FROM deployments WHERE app_id = a.id ORDER BY rowid DESC LIMIT 1
		 )
		 WHERE a.project_id = ?`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var appID int64
		var status sql.NullString
		if err := rows.Scan(&appID, &status); err != nil {
			return nil, err
		}
		out[appID] = status.String
	}
	return out, rows.Err()
}

// Stuck returns deployments still 'building' whose created_at is older than
// olderThanMin minutes, newest first (by rowid) — the doctor check's signal
// that a builder job is stuck or the builder image is missing.
func (r *SQLiteRepository) Stuck(ctx context.Context, olderThanMin int) ([]Deployment, error) {
	return scanDeployments(r.db.QueryContext(ctx, deploySelect+` WHERE d.status = 'building' AND d.created_at < datetime('now', ?) ORDER BY d.rowid DESC`,
		fmt.Sprintf("-%d minutes", olderThanMin)))
}

// Unfinished returns every deployment still in 'building' or 'deploying',
// oldest first (by rowid) — the startup reconciliation loop's input for
// resuming or failing deploys orphaned by a server restart.
func (r *SQLiteRepository) Unfinished(ctx context.Context) ([]Deployment, error) {
	return scanDeployments(r.db.QueryContext(ctx, deploySelect+` WHERE d.status IN ('building', 'deploying') ORDER BY d.rowid`))
}

// ListByApp returns an app's deploy history, newest first (by rowid).
// ponytail: hard cap 50 — paging when someone actually has 51 deploys to read.
func (r *SQLiteRepository) ListByApp(ctx context.Context, appID int64) ([]Deployment, error) {
	return scanDeployments(r.db.QueryContext(ctx, deploySelect+` WHERE d.app_id = ? ORDER BY d.rowid DESC LIMIT 50`, appID))
}

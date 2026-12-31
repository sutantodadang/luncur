package repositories

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db}
}

const addonCols = `id, project_id, type, name, version, size_gb, creds_enc, created_at, environment_id`

func (r *SQLiteRepository) scanAddon(row *sql.Row) (Addon, error) {
	var a Addon
	err := row.Scan(&a.ID, &a.ProjectID, &a.Type, &a.Name, &a.Version, &a.SizeGB, &a.CredsEnc, &a.CreatedAt, &a.EnvironmentID)
	if errors.Is(err, sql.ErrNoRows) {
		return Addon{}, ErrNotFound
	}
	return a, err
}

func (r *SQLiteRepository) getByID(ctx context.Context, id int64) (Addon, error) {
	return r.scanAddon(r.db.QueryRowContext(ctx, `SELECT `+addonCols+` FROM addons WHERE id = ?`, id))
}

func (r *SQLiteRepository) Create(ctx context.Context, projectID int64, typ, name, version string, sizeGB int, credsEnc []byte) (Addon, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO addons (project_id, type, name, version, size_gb, creds_enc)
		 VALUES (?, ?, ?, ?, ?, ?)`, projectID, typ, name, version, sizeGB, credsEnc)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return Addon{}, ErrDuplicate
		}
		return Addon{}, err
	}
	id, _ := res.LastInsertId()
	return r.getByID(ctx, id)
}

func (r *SQLiteRepository) Get(ctx context.Context, projectID int64, name string) (Addon, error) {
	return r.scanAddon(r.db.QueryRowContext(ctx,
		`SELECT `+addonCols+` FROM addons WHERE project_id = ? AND name = ?`, projectID, name))
}

func (r *SQLiteRepository) list(ctx context.Context, query string, args ...any) ([]Addon, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Addon
	for rows.Next() {
		var a Addon
		if err := rows.Scan(&a.ID, &a.ProjectID, &a.Type, &a.Name, &a.Version, &a.SizeGB, &a.CredsEnc, &a.CreatedAt, &a.EnvironmentID); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (r *SQLiteRepository) List(ctx context.Context, projectID int64) ([]Addon, error) {
	return r.list(ctx, `SELECT `+addonCols+` FROM addons WHERE project_id = ? ORDER BY id`, projectID)
}

func (r *SQLiteRepository) All(ctx context.Context) ([]Addon, error) {
	return r.list(ctx, `SELECT `+addonCols+` FROM addons ORDER BY id`)
}

func (r *SQLiteRepository) ListForApp(ctx context.Context, appID int64) ([]Addon, error) {
	return r.list(ctx,
		`SELECT a.id, a.project_id, a.type, a.name, a.version, a.size_gb, a.creds_enc, a.created_at, a.environment_id
		 FROM addons a JOIN addon_attachments t ON t.addon_id = a.id
		 WHERE t.app_id = ? ORDER BY a.id`, appID)
}

func (r *SQLiteRepository) ListForEnv(ctx context.Context, envID int64) ([]Addon, error) {
	return r.list(ctx, `SELECT `+addonCols+` FROM addons WHERE environment_id = ? ORDER BY id`, envID)
}

func (r *SQLiteRepository) SetEnvironmentID(ctx context.Context, id, envID int64) error {
	res, err := r.db.ExecContext(ctx, `UPDATE addons SET environment_id = ? WHERE id = ?`, envID, id)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteRepository) SetVersion(ctx context.Context, id int64, version string) error {
	res, err := r.db.ExecContext(ctx, `UPDATE addons SET version = ? WHERE id = ?`, version, id)
	if err != nil {
		return err
	}
	if affected, _ := res.RowsAffected(); affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteRepository) Delete(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM addons WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteRepository) Attach(ctx context.Context, addonID, appID int64) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO addon_attachments (addon_id, app_id) VALUES (?, ?)`, addonID, appID)
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return ErrAlreadyAttached
	}
	return err
}

func (r *SQLiteRepository) Detach(ctx context.Context, addonID, appID int64) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM addon_attachments WHERE addon_id = ? AND app_id = ?`, addonID, appID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteRepository) AppIDsForAddon(ctx context.Context, addonID int64) ([]int64, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT a.id FROM apps a JOIN addon_attachments t ON t.app_id = a.id
		 WHERE t.addon_id = ? ORDER BY a.id`, addonID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

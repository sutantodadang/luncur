package repositories

import (
	"context"
	"database/sql"
)

type SQLiteOverridesRepository struct {
	db *sql.DB
}

func NewSQLiteOverridesRepository(db *sql.DB) *SQLiteOverridesRepository {
	return &SQLiteOverridesRepository{db: db}
}

func (r *SQLiteOverridesRepository) SetOverride(ctx context.Context, appID int64, kind, patchJSON string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO overrides (app_id, kind, patch_json) VALUES (?, ?, ?)
		 ON CONFLICT (app_id, kind) DO UPDATE
		 SET patch_json = excluded.patch_json, updated_at = datetime('now')`,
		appID, kind, patchJSON,
	)
	return err
}

func (r *SQLiteOverridesRepository) ListOverrides(ctx context.Context, appID int64) (map[string]string, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT kind, patch_json FROM overrides WHERE app_id = ?`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var k, p string
		if err := rows.Scan(&k, &p); err != nil {
			return nil, err
		}
		out[k] = p
	}
	return out, rows.Err()
}

func (r *SQLiteOverridesRepository) DeleteOverride(ctx context.Context, appID int64, kind string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM overrides WHERE app_id = ? AND kind = ?`, appID, kind)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

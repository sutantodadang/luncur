package repositories

import (
	"context"
	"database/sql"
)

type SQLiteAppEnvRepository struct {
	db *sql.DB
}

func NewSQLiteAppEnvRepository(db *sql.DB) *SQLiteAppEnvRepository {
	return &SQLiteAppEnvRepository{db: db}
}

func (r *SQLiteAppEnvRepository) SetEnv(ctx context.Context, appID int64, key string, sealed []byte) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO env_vars (app_id, key, value_enc) VALUES (?, ?, ?)
		 ON CONFLICT (app_id, key) DO UPDATE SET value_enc = excluded.value_enc`,
		appID, key, sealed,
	)
	return err
}

func (r *SQLiteAppEnvRepository) UnsetEnv(ctx context.Context, appID int64, key string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM env_vars WHERE app_id = ? AND key = ?`, appID, key)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteAppEnvRepository) ReplaceEnv(ctx context.Context, appID int64, vars map[string][]byte) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit
	if _, err := tx.ExecContext(ctx, `DELETE FROM env_vars WHERE app_id = ?`, appID); err != nil {
		return err
	}
	for k, v := range vars {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO env_vars (app_id, key, value_enc) VALUES (?, ?, ?)`,
			appID, k, v,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *SQLiteAppEnvRepository) ListEnv(ctx context.Context, appID int64) (map[string][]byte, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT key, value_enc FROM env_vars WHERE app_id = ?`, appID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]byte{}
	for rows.Next() {
		var k string
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

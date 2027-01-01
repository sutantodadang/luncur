package repositories

import (
	"context"
	"database/sql"
)

type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db}
}

func (r *SQLiteRepository) ListByApp(ctx context.Context, appID int64) ([]Volume, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, app_id, name, path, size_gb, created_at FROM volumes WHERE app_id = ? ORDER BY name`,
		appID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Volume
	for rows.Next() {
		var v Volume
		if err := rows.Scan(&v.ID, &v.AppID, &v.Name, &v.Path, &v.SizeGB, &v.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (r *SQLiteRepository) Insert(ctx context.Context, appID int64, name, path string, sizeGB int) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO volumes (app_id, name, path, size_gb) VALUES (?, ?, ?, ?)`,
		appID, name, path, sizeGB,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (r *SQLiteRepository) Update(ctx context.Context, appID int64, name, path string, sizeGB int) error {
	_, err := r.db.ExecContext(ctx,
		`UPDATE volumes SET path = ?, size_gb = ? WHERE app_id = ? AND name = ?`,
		path, sizeGB, appID, name,
	)
	return err
}

func (r *SQLiteRepository) Delete(ctx context.Context, appID int64, name string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM volumes WHERE app_id = ? AND name = ?`, appID, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

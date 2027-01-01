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

func (r *SQLiteRepository) Create(ctx context.Context, provider, externalRef, label, gpuName string, numGPUs int, status string) (GPUInstance, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO gpu_instances (provider, external_ref, label, gpu_name, num_gpus, status) VALUES (?, ?, ?, ?, ?, ?)`,
		provider, externalRef, label, gpuName, numGPUs, status,
	)
	if err != nil {
		return GPUInstance{}, fmt.Errorf("insert gpu instance: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return GPUInstance{}, err
	}
	return r.Get(ctx, id)
}

func (r *SQLiteRepository) Get(ctx context.Context, id int64) (GPUInstance, error) {
	row := r.db.QueryRowContext(ctx,
		`SELECT id, provider, external_ref, label, gpu_name, num_gpus, status, created_at FROM gpu_instances WHERE id = ?`, id)
	return scanGPUInstance(row)
}

func (r *SQLiteRepository) List(ctx context.Context) ([]GPUInstance, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, provider, external_ref, label, gpu_name, num_gpus, status, created_at FROM gpu_instances WHERE status != 'destroyed' ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GPUInstance
	for rows.Next() {
		g, err := scanGPUInstance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func (r *SQLiteRepository) MarkDestroyed(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `UPDATE gpu_instances SET status = 'destroyed' WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

type rowScanner interface{ Scan(dest ...any) error }

func scanGPUInstance(r rowScanner) (GPUInstance, error) {
	var g GPUInstance
	err := r.Scan(&g.ID, &g.Provider, &g.ExternalRef, &g.Label, &g.GPUName, &g.NumGPUs, &g.Status, &g.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return GPUInstance{}, ErrNotFound
	}
	if err != nil {
		return GPUInstance{}, err
	}
	return g, nil
}

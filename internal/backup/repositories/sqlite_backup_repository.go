package repositories

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

const backupCols = `id, path, size_bytes, uploaded, created_at`

type SQLiteBackupRepository struct {
	db *sql.DB
}

func NewSQLiteBackupRepository(db *sql.DB) *SQLiteBackupRepository {
	return &SQLiteBackupRepository{db: db}
}

func (r *SQLiteBackupRepository) Create(ctx context.Context, path string, sizeBytes int64, uploaded bool) (Backup, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO backups (path, size_bytes, uploaded) VALUES (?, ?, ?)`,
		path, sizeBytes, uploaded)
	if err != nil {
		return Backup{}, err
	}
	id, _ := res.LastInsertId()
	var b Backup
	err = r.db.QueryRowContext(ctx, `SELECT `+backupCols+` FROM backups WHERE id = ?`, id).
		Scan(&b.ID, &b.Path, &b.SizeBytes, &b.Uploaded, &b.CreatedAt)
	return b, err
}

func (r *SQLiteBackupRepository) List(ctx context.Context) ([]Backup, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+backupCols+` FROM backups ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Backup
	for rows.Next() {
		var b Backup
		if err := rows.Scan(&b.ID, &b.Path, &b.SizeBytes, &b.Uploaded, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (r *SQLiteBackupRepository) Delete(ctx context.Context, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM backups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteBackupRepository) SnapshotDatabase(ctx context.Context, destPath string) error {
	if _, err := r.db.ExecContext(ctx, `VACUUM INTO ?`, destPath); err != nil {
		if _, err2 := r.db.ExecContext(ctx,
			`VACUUM INTO '`+strings.ReplaceAll(destPath, `'`, `''`)+`'`); err2 != nil {
			return fmt.Errorf("db snapshot: %v (bind), %v (inline)", err, err2)
		}
	}
	return nil
}

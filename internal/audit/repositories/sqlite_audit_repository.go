// Package repositories contains the SQLite audit repository.
package repositories

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const maxAuditLimit = 200

// SQLiteAuditRepository stores audit history in the existing luncur SQLite
// schema. It is the default provider; callers may inject another
// AuditRepository through server.Deps for external storage.
type SQLiteAuditRepository struct {
	db *sql.DB
}

func NewSQLiteAuditRepository(db *sql.DB) *SQLiteAuditRepository {
	return &SQLiteAuditRepository{db: db}
}

func (r *SQLiteAuditRepository) Append(ctx context.Context, email, action, target string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO audit_log (user_email, action, target) VALUES (?, ?, ?)`,
		email, action, target,
	)
	if err != nil {
		return fmt.Errorf("insert audit log: %w", err)
	}
	return nil
}

func (r *SQLiteAuditRepository) List(ctx context.Context, q Query) ([]Entry, error) {
	limit, offset := q.Limit, q.Offset
	if limit <= 0 || limit > maxAuditLimit {
		limit = maxAuditLimit
	}
	if offset < 0 {
		offset = 0
	}
	query := `SELECT id, created_at, user_email, action, target FROM audit_log WHERE 1=1`
	var args []any
	if q.User != "" {
		query += ` AND user_email = ?`
		args = append(args, q.User)
	}
	if q.Contains != "" {
		query += ` AND (action || ' ' || target) LIKE ?`
		args = append(args, "%"+q.Contains+"%")
	}
	query += ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.CreatedAt, &e.UserEmail, &e.Action, &e.Target); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (r *SQLiteAuditRepository) Prune(ctx context.Context, before time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM audit_log WHERE created_at < ?`,
		before.UTC().Format("2006-01-02 15:04:05"),
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

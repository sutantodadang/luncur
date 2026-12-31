package repositories

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// SQLiteTokenRepository stores API/session tokens in the luncur SQLite schema.
type SQLiteTokenRepository struct {
	db *sql.DB
}

func NewSQLiteTokenRepository(db *sql.DB) *SQLiteTokenRepository {
	return &SQLiteTokenRepository{db: db}
}

func (r *SQLiteTokenRepository) Create(ctx context.Context, userID int64, hash, name string, expiresAt time.Time) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO api_tokens (user_id, hash, name, expires_at) VALUES (?, ?, ?, ?)`,
		userID, hash, name, expiresAt.UTC().Format("2006-01-02 15:04:05"),
	)
	if err != nil {
		return fmt.Errorf("insert token: %w", err)
	}
	return nil
}

func (r *SQLiteTokenRepository) UserForHash(ctx context.Context, hash string) (User, error) {
	var u User
	err := r.db.QueryRowContext(ctx,
		`SELECT u.id, u.email, u.role FROM api_tokens t
		 JOIN users u ON u.id = t.user_id
		 WHERE t.hash = ? AND (t.expires_at IS NULL OR t.expires_at > datetime('now'))`, hash,
	).Scan(&u.ID, &u.Email, &u.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrAuthFailed
	}
	if err != nil {
		return User{}, err
	}
	// Best-effort timestamp update must never fail authentication.
	_, _ = r.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = datetime('now') WHERE hash = ?`, hash)
	return u, nil
}

func (r *SQLiteTokenRepository) List(ctx context.Context, userID int64) ([]TokenInfo, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, name, created_at, COALESCE(last_used_at, ''), COALESCE(expires_at, '')
		 FROM api_tokens WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TokenInfo
	for rows.Next() {
		var t TokenInfo
		if err := rows.Scan(&t.ID, &t.Name, &t.CreatedAt, &t.LastUsedAt, &t.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (r *SQLiteTokenRepository) Revoke(ctx context.Context, userID, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

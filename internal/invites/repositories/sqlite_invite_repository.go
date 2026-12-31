package repositories

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type SQLiteInviteRepository struct {
	db *sql.DB
}

func NewSQLiteInviteRepository(db *sql.DB) *SQLiteInviteRepository {
	return &SQLiteInviteRepository{db: db}
}

const inviteCols = `token, role, expires_at, COALESCE(created_by, 0), COALESCE(used_by, 0), COALESCE(used_at, '')`

func (r *SQLiteInviteRepository) Create(ctx context.Context, token, role string, createdBy int64, expiresAt time.Time) (Invite, error) {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO invites (token, role, expires_at, created_by) VALUES (?, ?, ?, ?)`,
		token, role, expiresAt.UTC().Format("2006-01-02 15:04:05"), createdBy)
	if err != nil {
		return Invite{}, err
	}
	var inv Invite
	err = r.db.QueryRowContext(ctx, `SELECT token, role, expires_at FROM invites WHERE token = ?`, token).
		Scan(&inv.Token, &inv.Role, &inv.ExpiresAt)
	inv.CreatedBy = createdBy
	return inv, err
}

func (r *SQLiteInviteRepository) List(ctx context.Context) ([]Invite, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+inviteCols+` FROM invites ORDER BY rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Invite
	for rows.Next() {
		var i Invite
		if err := rows.Scan(&i.Token, &i.Role, &i.ExpiresAt, &i.CreatedBy, &i.UsedBy, &i.UsedAt); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (r *SQLiteInviteRepository) GetValid(ctx context.Context, token string) (Invite, error) {
	var i Invite
	err := r.db.QueryRowContext(ctx,
		`SELECT `+inviteCols+` FROM invites
		 WHERE token = ? AND used_by IS NULL AND expires_at > datetime('now')`, token).
		Scan(&i.Token, &i.Role, &i.ExpiresAt, &i.CreatedBy, &i.UsedBy, &i.UsedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Invite{}, ErrNotFound
	}
	return i, err
}

func (r *SQLiteInviteRepository) MarkUsed(ctx context.Context, token string, userID int64) error {
	res, err := r.db.ExecContext(ctx,
		`UPDATE invites SET used_by = ?, used_at = datetime('now')
		 WHERE token = ? AND used_by IS NULL AND expires_at > datetime('now')`, userID, token)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteInviteRepository) Revoke(ctx context.Context, token string) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM invites WHERE token = ?`, token)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

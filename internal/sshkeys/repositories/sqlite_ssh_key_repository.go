package repositories

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// SQLiteSSHKeyRepository stores SSH keys in the luncur SQLite schema.
type SQLiteSSHKeyRepository struct {
	db *sql.DB
}

func NewSQLiteSSHKeyRepository(db *sql.DB) *SQLiteSSHKeyRepository {
	return &SQLiteSSHKeyRepository{db: db}
}

func (r *SQLiteSSHKeyRepository) Create(ctx context.Context, userID int64, name, publicKey, fingerprint string) (SSHKey, error) {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO ssh_keys (user_id, name, public_key, fingerprint) VALUES (?, ?, ?, ?)`,
		userID, name, publicKey, fingerprint,
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return SSHKey{}, ErrDuplicate
		}
		return SSHKey{}, err
	}
	id, _ := res.LastInsertId()
	return SSHKey{ID: id, UserID: userID, Name: name, PublicKey: publicKey, Fingerprint: fingerprint}, nil
}

func (r *SQLiteSSHKeyRepository) List(ctx context.Context, userID int64) ([]SSHKey, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT id, user_id, name, public_key, fingerprint, created_at
		 FROM ssh_keys WHERE user_id = ? ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SSHKey
	for rows.Next() {
		var k SSHKey
		if err := rows.Scan(&k.ID, &k.UserID, &k.Name, &k.PublicKey, &k.Fingerprint, &k.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (r *SQLiteSSHKeyRepository) Delete(ctx context.Context, userID, id int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM ssh_keys WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (r *SQLiteSSHKeyRepository) UserByFingerprint(ctx context.Context, fingerprint string) (User, error) {
	var u User
	err := r.db.QueryRowContext(ctx,
		`SELECT u.id, u.email, u.role FROM ssh_keys k
		 JOIN users u ON u.id = k.user_id WHERE k.fingerprint = ?`, fingerprint,
	).Scan(&u.ID, &u.Email, &u.Role)
	if err == sql.ErrNoRows {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("lookup ssh key owner: %w", err)
	}
	return u, nil
}

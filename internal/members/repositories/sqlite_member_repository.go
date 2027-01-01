package repositories

import (
	"context"
	"database/sql"
	"errors"
)

type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db}
}

// GetUserByEmail looks up a user by normalized email. ErrNotFound when absent.
func (r *SQLiteRepository) GetUserByEmail(ctx context.Context, email string) (User, error) {
	var u User
	err := r.db.QueryRowContext(ctx,
		`SELECT id, email, role FROM users WHERE email = ?`, email,
	).Scan(&u.ID, &u.Email, &u.Role)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	return u, err
}

// Add upserts a membership: re-adding an existing member updates their role.
func (r *SQLiteRepository) Add(ctx context.Context, projectID, userID int64, role string) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO project_members (project_id, user_id, role) VALUES (?, ?, ?)
		 ON CONFLICT (project_id, user_id) DO UPDATE SET role = excluded.role`,
		projectID, userID, role,
	)
	return err
}

func (r *SQLiteRepository) Role(ctx context.Context, projectID, userID int64) (string, error) {
	var role string
	err := r.db.QueryRowContext(ctx,
		`SELECT role FROM project_members WHERE project_id = ? AND user_id = ?`,
		projectID, userID,
	).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return role, err
}

func (r *SQLiteRepository) Remove(ctx context.Context, projectID, userID int64) error {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM project_members WHERE project_id = ? AND user_id = ?`,
		projectID, userID,
	)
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

func (r *SQLiteRepository) IsMember(ctx context.Context, projectID, userID int64) (bool, error) {
	var n int
	err := r.db.QueryRowContext(ctx,
		`SELECT count(*) FROM project_members WHERE project_id = ? AND user_id = ?`,
		projectID, userID,
	).Scan(&n)
	return n > 0, err
}

// ListMembers returns projectID's members (email + role), ordered by email.
func (r *SQLiteRepository) ListMembers(ctx context.Context, projectID int64) ([]User, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT u.id, u.email, u.role FROM users u
		 JOIN project_members m ON m.user_id = u.id WHERE m.project_id = ?
		 ORDER BY u.email`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Email, &u.Role); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// ListProjectsFor returns the projects userID is a member of.
func (r *SQLiteRepository) ListProjectsFor(ctx context.Context, userID int64) ([]Project, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT p.id, p.name, p.k8s_namespace FROM projects p
		 JOIN project_members m ON m.project_id = p.id WHERE m.user_id = ?
		 ORDER BY p.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Project
	for rows.Next() {
		var p Project
		if err := rows.Scan(&p.ID, &p.Name, &p.Namespace); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

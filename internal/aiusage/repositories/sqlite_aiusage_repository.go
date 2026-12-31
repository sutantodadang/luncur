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

func (r *SQLiteRepository) AddUsage(ctx context.Context, day string, userID int64, workflow string, inputTokens, outputTokens int64) error {
	_, err := r.db.ExecContext(ctx,
		`INSERT INTO ai_usage (day, user_id, workflow, input_tokens, output_tokens, requests)
		 VALUES (?, ?, ?, ?, ?, 1)
		 ON CONFLICT (day, user_id, workflow) DO UPDATE SET
		   input_tokens = input_tokens + excluded.input_tokens,
		   output_tokens = output_tokens + excluded.output_tokens,
		   requests = requests + 1`,
		day, userID, workflow, inputTokens, outputTokens)
	return err
}

func (r *SQLiteRepository) TokensForDay(ctx context.Context, day string) (int64, error) {
	var n int64
	err := r.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(input_tokens + output_tokens), 0) FROM ai_usage WHERE day = ?`,
		day).Scan(&n)
	return n, err
}

func (r *SQLiteRepository) ListSince(ctx context.Context, since string) ([]Row, error) {
	rows, err := r.db.QueryContext(ctx,
		`SELECT u.day, COALESCE(us.email, ''), u.workflow, u.input_tokens, u.output_tokens, u.requests
		 FROM ai_usage u LEFT JOIN users us ON us.id = u.user_id
		 WHERE u.day >= ? ORDER BY u.day DESC, u.workflow, us.email`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Row
	for rows.Next() {
		var row Row
		if err := rows.Scan(&row.Day, &row.UserEmail, &row.Workflow, &row.InputTokens, &row.OutputTokens, &row.Requests); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

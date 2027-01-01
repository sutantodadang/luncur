// Package repositories defines AI usage aggregate persistence contracts.
package repositories

import "context"

// Row is one (day, user, workflow) usage aggregate.
type Row struct {
	Day          string `json:"day"`
	UserEmail    string `json:"user,omitempty"`
	Workflow     string `json:"workflow"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	Requests     int64  `json:"requests"`
}

// Repository persists per-day AI token usage aggregates.
type Repository interface {
	AddUsage(ctx context.Context, day string, userID int64, workflow string, inputTokens, outputTokens int64) error
	TokensForDay(ctx context.Context, day string) (int64, error)
	ListSince(ctx context.Context, since string) ([]Row, error)
}

package metrics

import (
	"log/slog"
	"os"
	"strings"
)

// NewLogger returns a structured logger with no request bodies, query strings
// or secret values. Callers pass only allowlisted operational attributes.
func NewLogger(w *os.File) *slog.Logger {
	if w == nil {
		w = os.Stderr
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: slog.LevelInfo}))
}

// SafeRequestID accepts only a bounded alphanumeric token.
func SafeRequestID(id string) string {
	if len(id) == 0 || len(id) > 64 {
		return ""
	}
	for _, c := range id {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
			return ""
		}
	}
	return id
}

// SafeLogValue strips control characters from operational strings.
func SafeLogValue(v string) string {
	v = strings.ReplaceAll(v, "\r", "")
	v = strings.ReplaceAll(v, "\n", "")
	if len(v) > 256 {
		return v[:256]
	}
	return v
}

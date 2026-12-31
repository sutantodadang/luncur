package store

import "github.com/sutantodadang/luncur/internal/cronspec"

// validCronSpec validates s as a standard 5-field cron expression.
func validCronSpec(s string) error {
	return cronspec.ValidSpec(s)
}

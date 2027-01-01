// Package services contains doctor diagnostic policy.
package services

import "context"

// Check is one named diagnostic result: status is "ok", "warn", or "fail".
type Check struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
}

// DoctorService runs the configured set of diagnostics.
type DoctorService interface {
	Run(ctx context.Context) []Check
}

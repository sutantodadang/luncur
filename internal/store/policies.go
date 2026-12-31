package store

import (
	"context"
	"time"

	"github.com/sutantodadang/luncur/internal/policy/repositories"
	"github.com/sutantodadang/luncur/internal/policy/services"
)

type AppPolicy = repositories.AppPolicy
type DeployOutcome = repositories.DeployOutcome

// Policy enums, shared with the server's validation and render.
var (
	PolicyProbes     = repositories.PolicyProbes
	PolicySecurity   = repositories.PolicySecurity
	PolicyStrategies = repositories.PolicyStrategies
)

// DefaultAppPolicy is the policy of an app with no app_policies row.
func DefaultAppPolicy(appID int64) AppPolicy { return repositories.DefaultAppPolicy(appID) }

// ParseCanarySteps parses "10,50" into ascending weights in 1..99.
func ParseCanarySteps(s string) ([]int, error) { return repositories.ParseCanarySteps(s) }

// FormatCanarySteps is ParseCanarySteps' inverse.
func FormatCanarySteps(steps []int) string { return repositories.FormatCanarySteps(steps) }

func (s *Store) policyService() *services.Service {
	return services.NewService(repositories.NewSQLitePolicyRepository(s.db))
}

// GetAppPolicy returns the app's policy, or DefaultAppPolicy when it has
// none stored.
func (s *Store) GetAppPolicy(appID int64) (AppPolicy, error) {
	return s.policyService().GetAppPolicy(context.Background(), appID)
}

// SetAppPolicy validates and upserts the app's policy.
func (s *Store) SetAppPolicy(p AppPolicy) error {
	return s.policyService().SetAppPolicy(context.Background(), p)
}

// CopyAppPolicy copies one app's stored policy to another (preview clones,
// environment copies). No stored policy copies nothing.
func (s *Store) CopyAppPolicy(fromAppID, toAppID int64) error {
	return s.policyService().CopyAppPolicy(context.Background(), fromAppID, toAppID)
}

// GetDeployOutcome returns the deploy's outcome (zero value when none).
func (s *Store) GetDeployOutcome(deployID string) (DeployOutcome, error) {
	return s.policyService().GetDeployOutcome(context.Background(), deployID)
}

// SetDeployProgress records the gate's latest ready/want pod counts.
func (s *Store) SetDeployProgress(deployID string, ready, want int) error {
	return s.policyService().SetDeployProgress(context.Background(), deployID, ready, want)
}

// SetDeployFailReason records why a deploy failed.
func (s *Store) SetDeployFailReason(deployID, reason string) error {
	return s.policyService().SetDeployFailReason(context.Background(), deployID, reason)
}

// SetDeployReady records when a deploy's new pods all became available.
func (s *Store) SetDeployReady(deployID string, at time.Time) error {
	return s.policyService().SetDeployReady(context.Background(), deployID, at)
}

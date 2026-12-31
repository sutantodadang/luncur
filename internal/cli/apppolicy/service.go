// Package apppolicy implements the `luncur app set` rollout-policy domain:
// flag-to-patch translation, API access and human-readable rendering.
package apppolicy

import (
	"fmt"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/client"
)

// Client is the subset of *client.Client the domain needs.
type Client interface {
	SetEnv(string) *client.Client
	GetPolicy(project, app string) (client.AppPolicy, error)
	SetPolicy(project, app string, patch map[string]any) (client.AppPolicy, error)
}

// Options are the policy fields selected via CLI flags; nil means the flag
// was not passed.
type Options struct {
	AutoRollback     *bool
	RolloutTimeout   *time.Duration
	Probe            *string
	Security         *string
	Strategy         *string
	CanarySteps      *string
	CanaryInterval   *time.Duration
	CanaryMinSuccess *int
	BlueGreenKeep    *time.Duration
}

// Patch converts the selected options into the API's partial-update body.
func (o Options) Patch() map[string]any {
	patch := map[string]any{}
	if o.AutoRollback != nil {
		patch["auto_rollback"] = *o.AutoRollback
	}
	if o.RolloutTimeout != nil {
		patch["rollout_timeout"] = int(o.RolloutTimeout.Seconds())
	}
	if o.Probe != nil {
		patch["probe"] = *o.Probe
	}
	if o.Security != nil {
		patch["security"] = *o.Security
	}
	if o.Strategy != nil {
		patch["strategy"] = *o.Strategy
	}
	if o.CanarySteps != nil {
		patch["canary_steps"] = *o.CanarySteps
	}
	if o.CanaryInterval != nil {
		patch["canary_interval"] = int(o.CanaryInterval.Seconds())
	}
	if o.CanaryMinSuccess != nil {
		patch["canary_min_success"] = *o.CanaryMinSuccess
	}
	if o.BlueGreenKeep != nil {
		patch["bluegreen_keep"] = int(o.BlueGreenKeep.Seconds())
	}
	return patch
}

// ParseOnOff parses the --auto-rollback on|off value.
func ParseOnOff(s string) (bool, error) {
	switch strings.ToLower(s) {
	case "on", "true", "yes":
		return true, nil
	case "off", "false", "no":
		return false, nil
	}
	return false, fmt.Errorf("want on or off, got %q", s)
}

// FormatPolicy renders a policy the way `app set` prints it.
func FormatPolicy(p client.AppPolicy) string {
	onOff := map[bool]string{true: "on", false: "off"}
	secs := func(n int) string { return (time.Duration(n) * time.Second).String() }
	var b strings.Builder
	fmt.Fprintf(&b, "auto-rollback:   %s\n", onOff[p.AutoRollback])
	fmt.Fprintf(&b, "rollout-timeout: %s\n", secs(p.RolloutTimeout))
	fmt.Fprintf(&b, "probe:           %s\n", p.Probe)
	fmt.Fprintf(&b, "security:        %s\n", p.Security)
	fmt.Fprintf(&b, "strategy:        %s\n", p.Strategy)
	switch p.Strategy {
	case "canary":
		steps := make([]string, len(p.CanarySteps))
		for i, n := range p.CanarySteps {
			steps[i] = fmt.Sprintf("%d%%", n)
		}
		fmt.Fprintf(&b, "canary:          %s, %s per step, min success %d%%\n", strings.Join(steps, " → "), secs(p.CanaryInterval), p.CanaryMinSuccess)
	case "bluegreen":
		fmt.Fprintf(&b, "bluegreen-keep:  %s\n", secs(p.BlueGreenKeep))
	}
	return b.String()
}

// Service reads or updates an app's policy through a client factory.
type Service struct {
	client func() (Client, error)
}

func NewService(client func() (Client, error)) *Service {
	return &Service{client: client}
}

// Update shows the policy when no options are selected, otherwise applies
// the partial patch and returns the resulting policy.
func (s *Service) Update(project, env, app string, opts Options) (client.AppPolicy, error) {
	c, err := s.client()
	if err != nil {
		return client.AppPolicy{}, err
	}
	c.SetEnv(env)
	patch := opts.Patch()
	if len(patch) == 0 {
		return c.GetPolicy(project, app)
	}
	return c.SetPolicy(project, app, patch)
}

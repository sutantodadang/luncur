package apppolicy

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/client"
)

// Updater is the service seam the command talks to.
type Updater interface {
	Update(project, env, app string, opts Options) (client.AppPolicy, error)
}

// NewCommand builds the `luncur app set` command.
func NewCommand(updater Updater) *cobra.Command {
	var project, env string
	var autoRollback, probe, security, strategy, canarySteps string
	var rolloutTimeout, canaryInterval, bluegreenKeep time.Duration
	var canaryMinSuccess int
	cmd := &cobra.Command{
		Use:   "set <app>",
		Short: "Show or change an app's rollout policy (auto-rollback, probe, security, strategy)",
		Long: `Show or change an app's rollout policy. With no flags, prints it.

  luncur app set web --project shop --auto-rollback off
  luncur app set web --project shop --rollout-timeout 10m
  luncur app set web --project shop --security relaxed
  luncur app set web --project shop --strategy canary --canary-steps 10,50 --canary-interval 2m
  luncur app set web --project shop --strategy bluegreen --bluegreen-keep 10m`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			var opts Options
			if f.Changed("auto-rollback") {
				on, err := ParseOnOff(autoRollback)
				if err != nil {
					return fmt.Errorf("--auto-rollback: %w", err)
				}
				opts.AutoRollback = &on
			}
			if f.Changed("rollout-timeout") {
				opts.RolloutTimeout = &rolloutTimeout
			}
			if f.Changed("probe") {
				opts.Probe = &probe
			}
			if f.Changed("security") {
				opts.Security = &security
			}
			if f.Changed("strategy") {
				opts.Strategy = &strategy
			}
			if f.Changed("canary-steps") {
				opts.CanarySteps = &canarySteps
			}
			if f.Changed("canary-interval") {
				opts.CanaryInterval = &canaryInterval
			}
			if f.Changed("canary-min-success") {
				opts.CanaryMinSuccess = &canaryMinSuccess
			}
			if f.Changed("bluegreen-keep") {
				opts.BlueGreenKeep = &bluegreenKeep
			}
			pol, err := updater.Update(project, env, args[0], opts)
			if err != nil {
				return err
			}
			cmd.Print(FormatPolicy(pol))
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVar(&project, "project", "", "project name")
	cmd.MarkFlagRequired("project")
	f.StringVar(&env, "env", "", "environment (default: the project's default env)")
	f.StringVar(&autoRollback, "auto-rollback", "", "roll back automatically when a rollout fails: on|off")
	f.DurationVar(&rolloutTimeout, "rollout-timeout", 0, "how long new pods may take to become ready (30s-1h)")
	f.StringVar(&probe, "probe", "", "default readiness probe when no health path is set: auto|off")
	f.StringVar(&security, "security", "", "pod security level: baseline|restricted|relaxed")
	f.StringVar(&strategy, "strategy", "", "deploy strategy: rolling|canary|bluegreen")
	f.StringVar(&canarySteps, "canary-steps", "", "canary traffic weights in percent, e.g. 10,50")
	f.DurationVar(&canaryInterval, "canary-interval", 0, "how long each canary step holds")
	f.IntVar(&canaryMinSuccess, "canary-min-success", 0, "minimum probe success rate (percent) a canary step must keep")
	f.DurationVar(&bluegreenKeep, "bluegreen-keep", 0, "how long the old track stays up after a blue-green switch")
	return cmd
}

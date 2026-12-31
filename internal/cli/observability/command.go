package observability

import (
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// NewHealthCommand builds the `luncur health` command.
func NewHealthCommand(svc Service) *cobra.Command {
	var project, path string
	var off bool
	cmd := &cobra.Command{
		Use:   "health <app>",
		Short: "Set or clear an app's HTTP health check path (readiness+liveness probes)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pathSet := cmd.Flags().Changed("path")
			if pathSet == off {
				return fmt.Errorf("specify exactly one of --path or --off")
			}

			value := path
			if off {
				value = ""
			}
			if err := svc.SetHealth(project, args[0], value); err != nil {
				return err
			}

			if value == "" {
				cmd.Println("health check: off")
			} else {
				cmd.Printf("health check: %s\n", value)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project name")
	cmd.MarkFlagRequired("project")
	cmd.Flags().StringVar(&path, "path", "", "HTTP path probed for readiness/liveness (e.g. /healthz)")
	cmd.Flags().BoolVar(&off, "off", false, "clear the health check path")
	return cmd
}

// NewStatusCommand builds the `luncur status` command.
func NewStatusCommand(svc Service) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "status [app]",
		Short: "Show app / deployment status",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			app := ""
			if len(args) == 1 {
				app = args[0]
			}
			st, err := svc.Status(project, app)
			if err != nil {
				return err
			}
			if st.App != nil {
				a := st.App
				m := st.Metrics
				cmd.Printf("app:      %s\nstatus:   %s\nreplicas: %d\nimage:    %s\nurl:      %s\n",
					a.Name, a.Status, a.Replicas, a.Image, a.URL)
				if a.Seq > 0 {
					cmd.Printf("deploy:   #%d\n", a.Seq)
				}
				if m.Available {
					cmd.Printf("cpu:      %dm\nmemory:   %dMi\n", m.CPUMillicores, m.MemoryMiB)
				} else {
					cmd.Printf("metrics:  unavailable\n")
				}
				cmd.Printf("deploys:  %d\n", m.DeployCount)
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tREPLICAS\tURL")
			for _, a := range st.Apps {
				fmt.Fprintf(tw, "%s\t%d\t%s\n", a.Name, a.Replicas, a.URL)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project name")
	cmd.MarkFlagRequired("project")
	return cmd
}

// NewMetricsCommand builds the `luncur metrics` command.
func NewMetricsCommand(svc Service) *cobra.Command {
	var project string
	cmd := &cobra.Command{
		Use:   "metrics <app>",
		Short: "Show an app's sampled CPU/memory history (last ~30m)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			samples, err := svc.Metrics(project, args[0])
			if err != nil {
				return err
			}
			if len(samples) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "no samples yet - the server collects one every 15s.")
				return nil
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "TIME\tCPU\tMEMORY")
			for _, s := range samples {
				at := s.At
				if t, err := time.Parse(time.RFC3339, s.At); err == nil {
					at = t.Local().Format("15:04:05")
				}
				fmt.Fprintf(tw, "%s\t%dm\t%dMi\n", at, s.CPUMillicores, s.MemoryMiB)
			}
			return tw.Flush()
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project name")
	cmd.MarkFlagRequired("project")
	return cmd
}

// NewLogsCommand builds the `luncur logs` command.
func NewLogsCommand(svc Service) *cobra.Command {
	var project, env string
	var deploy string
	var follow bool
	var tail int64
	var since string
	cmd := &cobra.Command{
		Use:   "logs <app>",
		Short: "Print build or runtime logs",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return svc.Logs(project, args[0], env, deploy, follow, tail, since, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project name")
	cmd.MarkFlagRequired("project")
	cmd.Flags().StringVar(&env, "env", "", "environment (default: the project's default env)")
	cmd.Flags().StringVar(&deploy, "deploy", "", "deployment id (build log; omit for runtime logs)")
	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "stream live")
	cmd.Flags().Int64Var(&tail, "tail", 0, "only the last N log lines (0 = all)")
	cmd.Flags().StringVar(&since, "since", "", "only logs newer than this duration, e.g. 15m, 2h")
	return cmd
}

package autoscale

import "github.com/spf13/cobra"

// NewCommand builds the `luncur autoscale` command.
func NewCommand(svc Service) *cobra.Command {
	var project string
	var min, max, cpu int
	var off bool
	cmd := &cobra.Command{
		Use:   "autoscale <app>",
		Short: "Configure HPA autoscaling for an app, or show/disable it",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			minSet := cmd.Flags().Changed("min")
			maxSet := cmd.Flags().Changed("max")
			cpuSet := cmd.Flags().Changed("cpu")

			out, err := svc.Apply(project, args[0], min, max, cpu, minSet, maxSet, cpuSet, off)
			if err != nil {
				return err
			}
			switch out.Action {
			case "off":
				cmd.Println("autoscale off")
			case "show-off":
				cmd.Println("autoscale: off")
			case "show":
				cmd.Printf("autoscale: %d-%d @%d%% cpu\n", out.Min, out.Max, out.CPU)
			case "set":
				cmd.Printf("autoscale set: %d-%d @%d%% cpu\n", out.Min, out.Max, out.CPU)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&project, "project", "", "project name")
	cmd.MarkFlagRequired("project")
	cmd.Flags().IntVar(&min, "min", 0, "minimum replicas")
	cmd.Flags().IntVar(&max, "max", 0, "maximum replicas")
	cmd.Flags().IntVar(&cpu, "cpu", 0, "target CPU utilization percent")
	cmd.Flags().BoolVar(&off, "off", false, "disable autoscale")
	return cmd
}

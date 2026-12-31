package node

import (
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
)

// NewCommand builds the `luncur node` command tree.
func NewCommand(svc Service) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "node",
		Short: "Inspect and join cluster nodes",
	}
	cmd.AddCommand(nodeLsCmd(svc))
	cmd.AddCommand(nodeJoinCommandCmd(svc))
	cmd.AddCommand(nodeCordonCmd(svc, "cordon", "Mark a node unschedulable (running pods stay)"))
	cmd.AddCommand(nodeCordonCmd(svc, "uncordon", "Mark a node schedulable again"))
	cmd.AddCommand(nodeDrainCmd(svc))
	return cmd
}

func nodeCordonCmd(svc Service, action, short string) *cobra.Command {
	return &cobra.Command{
		Use:   action + " <name>",
		Short: short + " (admin)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := svc.NodeAction(args[0], action, false, 0); err != nil {
				return err
			}
			cmd.Printf("%s %sed\n", args[0], action)
			return nil
		},
	}
}

// nodeDrainCmd cordons a node and evicts its pods (disruption budgets
// respected), following progress until the drain finishes.
func nodeDrainCmd(svc Service) *cobra.Command {
	var force, noWait bool
	var timeout time.Duration
	cmd := &cobra.Command{
		Use:   "drain <name>",
		Short: "Cordon a node and evict its pods for maintenance (admin)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := svc.NodeAction(args[0], "drain", force, int(timeout.Seconds())); err != nil {
				return err
			}
			cmd.Printf("draining %s.\n", args[0])
			if noWait {
				return nil
			}
			last := ""
			done, err := svc.WaitDrain(args[0], timeout, func(line string) {
				if line != last {
					cmd.Println(line)
					last = line
				}
			})
			if err != nil {
				return err
			}
			if done {
				cmd.Printf("%s drained - run `luncur node uncordon %s` when maintenance is over\n", args[0], args[0])
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "drain even the only schedulable node (evicts luncur itself)")
	cmd.Flags().BoolVar(&noWait, "no-wait", false, "start the drain and return")
	cmd.Flags().DurationVar(&timeout, "timeout", 5*time.Minute, "how long to retry evictions blocked by disruption budgets")
	return cmd
}

func nodeLsCmd(svc Service) *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List cluster nodes (admin)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			nodes, err := svc.ListNodes()
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tROLE\tSTATUS\tIP\tGPU\tVERSION")
			for _, n := range nodes {
				status := "NotReady"
				if n.Ready {
					status = "Ready"
				}
				if n.Cordoned {
					status += ",SchedulingDisabled"
				}
				gpuCol := "-"
				if n.GPU {
					gpuCol = fmt.Sprintf("%d", n.GPUCapacity)
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", n.Name, n.Role, status, n.IP, gpuCol, n.Version)
			}
			return tw.Flush()
		},
	}
}

func nodeJoinCommandCmd(svc Service) *cobra.Command {
	var ip string
	cmd := &cobra.Command{
		Use:   "join-command",
		Short: "Print the command to join a new VPS to this cluster (run on the server)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			resolvedIP, token, err := svc.JoinInfo(cmd.Context(), ip)
			if err != nil {
				return err
			}
			cmd.Println("run this on the new VPS (as root):")
			cmd.Println()
			cmd.Printf("  luncur join https://%s:6443 --token %s\n", resolvedIP, token)
			return nil
		},
	}
	cmd.Flags().StringVar(&ip, "ip", "", "server's public IP (default: detect from the node)")
	return cmd
}

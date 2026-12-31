package preview

import (
	"fmt"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// NewCommand builds the `luncur preview` command tree. It is the CLI twin of
// the previews REST API: preview environments are ephemeral and branch-scoped,
// distinct from `luncur envs` which manages standing environments.
func NewCommand(svc Service) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "preview",
		Short: "Manage a project's preview environments",
	}

	var lsProject string
	ls := &cobra.Command{
		Use:   "ls",
		Short: "List a project's preview environments",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			previews, err := svc.List(lsProject)
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tBRANCH\tLAST-ACTIVE\tAPPS")
			for _, pv := range previews {
				apps := make([]string, 0, len(pv.Apps))
				for _, a := range pv.Apps {
					apps = append(apps, a.Name+"="+a.URL)
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", pv.Name, pv.SourceBranch, pv.LastActiveAt, strings.Join(apps, ","))
			}
			return tw.Flush()
		},
	}
	ls.Flags().StringVar(&lsProject, "project", "", "project name")
	ls.MarkFlagRequired("project")

	var createProject, createFrom string
	create := &cobra.Command{
		Use:   "create <branch>",
		Short: "Manually create (or re-resolve) a preview environment for a branch",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pv, err := svc.Create(createProject, args[0], createFrom)
			if err != nil {
				return err
			}
			cmd.Printf("created preview %s (branch %s)\n", pv.Name, pv.SourceBranch)
			return nil
		},
	}
	create.Flags().StringVar(&createProject, "project", "", "project name")
	create.MarkFlagRequired("project")
	create.Flags().StringVar(&createFrom, "from", "", "standing environment to clone from (default: the project's preview base env)")

	var rmProject string
	rm := &cobra.Command{
		Use:   "rm <name>",
		Short: "Delete a preview environment",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := svc.Remove(rmProject, args[0]); err != nil {
				return err
			}
			cmd.Printf("removed %s\n", args[0])
			return nil
		},
	}
	rm.Flags().StringVar(&rmProject, "project", "", "project name")
	rm.MarkFlagRequired("project")

	cmd.AddCommand(ls, create, rm)
	return cmd
}

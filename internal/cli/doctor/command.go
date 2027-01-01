package doctor

import (
	"fmt"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// NewCommand builds the `luncur doctor` command. Any failing check makes the
// command exit non-zero (after printing the full table) so it composes with
// scripts/monitoring; warn-only results still exit 0.
func NewCommand(svc Service) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Run one-shot server diagnostics (admin)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			checks, err := svc.Diagnose()
			if err != nil {
				return err
			}

			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "CHECK\tSTATUS\tDETAIL")
			failed := false
			for _, ch := range checks {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", ch.Name, ch.Status, ch.Detail)
				if ch.Status == "fail" {
					failed = true
				}
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			if failed {
				return fmt.Errorf("doctor found failing checks")
			}
			return nil
		},
	}
	return cmd
}

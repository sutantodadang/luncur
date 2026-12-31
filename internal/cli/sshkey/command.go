package sshkey

import (
	"fmt"
	"strconv"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

// NewCommand builds the `luncur ssh-key` command tree.
func NewCommand(svc Service) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "ssh-key",
		Short: "Manage SSH public keys for git push",
	}

	var name string
	add := &cobra.Command{
		Use:   "add [path-to-public-key]",
		Short: "Register a public key",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ""
			if len(args) == 1 {
				path = args[0]
			}
			resolvedName, fp, err := svc.Add(path, name)
			if err != nil {
				return err
			}
			cmd.Printf("added %s (%s)\n", resolvedName, fp)
			return nil
		},
	}
	add.Flags().StringVar(&name, "name", "", "key name (default: hostname)")

	list := &cobra.Command{
		Use:   "list",
		Short: "List registered keys",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			keys, err := svc.List()
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(tw, "ID\tNAME\tFINGERPRINT\tADDED")
			for _, k := range keys {
				fmt.Fprintf(tw, "%d\t%s\t%s\t%s\n", k.ID, k.Name, k.Fingerprint, k.CreatedAt)
			}
			return tw.Flush()
		},
	}

	remove := &cobra.Command{
		Use:   "remove <id>",
		Short: "Remove a key",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("invalid id %q", args[0])
			}
			return svc.Remove(id)
		},
	}

	cmd.AddCommand(add, list, remove)
	return cmd
}

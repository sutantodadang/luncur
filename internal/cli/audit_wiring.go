package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/audit"
)

// auditCmd wires the audit-log domain to the CLI's authenticated API client.
func auditCmd() *cobra.Command {
	return audit.NewCommand(audit.NewService(func() (audit.Client, error) {
		c, err := apiClient()
		if err != nil {
			return nil, err
		}
		return c, nil
	}))
}

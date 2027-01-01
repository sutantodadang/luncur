package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/autoscale"
)

// autoscaleCmd wires the autoscale domain to the CLI's authenticated API
// client.
func autoscaleCmd() *cobra.Command {
	return autoscale.NewCommand(autoscale.NewService(func() (autoscale.Client, error) {
		c, err := apiClient()
		if err != nil {
			return nil, err
		}
		return c, nil
	}))
}

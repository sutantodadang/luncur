package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/sweep"
)

// sweepCmd wires the hyperparameter-sweep domain to the CLI's authenticated
// API client.
func sweepCmd() *cobra.Command {
	return sweep.NewCommand(sweep.NewService(func() (sweep.Client, error) {
		c, err := apiClient()
		if err != nil {
			return nil, err
		}
		return c, nil
	}))
}

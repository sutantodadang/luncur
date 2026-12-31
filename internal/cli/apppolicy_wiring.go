package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/apppolicy"
)

// appSetCmd wires the app rollout-policy domain to the CLI's authenticated
// API client.
func appSetCmd() *cobra.Command {
	return apppolicy.NewCommand(apppolicy.NewService(func() (apppolicy.Client, error) {
		c, err := apiClient()
		if err != nil {
			return nil, err
		}
		return c, nil
	}))
}

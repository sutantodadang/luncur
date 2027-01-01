package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/env"
)

// envCmd wires the app environment-variable domain to the CLI's authenticated
// API client.
func envCmd() *cobra.Command {
	return env.NewCommand(env.NewService(func() (env.Client, error) {
		c, err := apiClient()
		if err != nil {
			return nil, err
		}
		return c, nil
	}))
}

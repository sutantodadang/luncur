package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/token"
)

// tokenCmd wires the API-token domain to the CLI's authenticated API client.
func tokenCmd() *cobra.Command {
	return token.NewCommand(token.NewService(func() (token.Client, error) {
		c, err := apiClient()
		if err != nil {
			return nil, err
		}
		return c, nil
	}))
}

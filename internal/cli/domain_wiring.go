package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/domain"
)

// domainCmd wires the custom-domain domain to the CLI's authenticated API
// client.
func domainCmd() *cobra.Command {
	return domain.NewCommand(domain.NewService(func() (domain.Client, error) {
		c, err := apiClient()
		if err != nil {
			return nil, err
		}
		return c, nil
	}))
}

package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/invite"
)

// inviteCmd wires the registration-invite domain to the CLI's saved server
// config and authenticated API client.
func inviteCmd() *cobra.Command {
	return invite.NewCommand(invite.NewService(
		func() (invite.Client, error) {
			c, err := apiClient()
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		func() (string, error) {
			cfg, err := loadConfig()
			if err != nil {
				return "", err
			}
			return cfg.Server, nil
		},
	))
}

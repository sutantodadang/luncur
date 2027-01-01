package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/webhook"
)

// webhookCmd wires the app webhook domain to the CLI's saved server config
// and authenticated API client.
func webhookCmd() *cobra.Command {
	return webhook.NewCommand(webhook.NewService(
		func() (webhook.Client, error) {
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

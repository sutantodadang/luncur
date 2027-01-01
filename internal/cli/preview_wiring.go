package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/preview"
)

// previewCmd wires the preview-environment domain to the CLI's authenticated
// API client.
func previewCmd() *cobra.Command {
	return preview.NewCommand(preview.NewService(func() (preview.Client, error) {
		c, err := apiClient()
		if err != nil {
			return nil, err
		}
		return c, nil
	}))
}

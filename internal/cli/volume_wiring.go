package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/volume"
)

// volumeCmd wires the persistent-volume domain to the CLI's authenticated API
// client.
func volumeCmd() *cobra.Command {
	return volume.NewCommand(volume.NewService(func() (volume.Client, error) {
		c, err := apiClient()
		if err != nil {
			return nil, err
		}
		return c, nil
	}))
}

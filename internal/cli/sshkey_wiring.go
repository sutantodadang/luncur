package cli

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/sshkey"
)

// sshKeyCmd wires the SSH public-key domain to the CLI's authenticated API
// client and local key files.
func sshKeyCmd() *cobra.Command {
	return sshkey.NewCommand(sshkey.NewService(
		func() (sshkey.Client, error) {
			c, err := apiClient()
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		sshkey.DefaultPubKeyPath,
		os.ReadFile,
		os.Hostname,
	))
}

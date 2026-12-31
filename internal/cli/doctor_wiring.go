package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/doctor"
)

// doctorCmd wires the doctor domain to the CLI's authenticated API client and
// build version.
func doctorCmd() *cobra.Command {
	return doctor.NewCommand(doctor.NewService(
		func() (doctor.Client, error) {
			c, err := apiClient()
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		version,
	))
}

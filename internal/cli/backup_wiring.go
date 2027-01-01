package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/backup"
)

// backupCmd wires the backup domain to the CLI's authenticated API client and
// local archive verifier.
func backupCmd() *cobra.Command {
	return backup.NewCommand(backup.NewService(
		func() (backup.Client, error) {
			c, err := apiClient()
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		func(path string) (backup.Report, error) {
			rep, err := verifyArchive(path)
			if err != nil {
				return backup.Report{}, err
			}
			return backup.Report{
				Files:     rep.Files,
				Tables:    rep.Tables,
				Integrity: rep.Integrity,
				SealerKey: rep.SealerKey,
			}, nil
		},
	))
}

package cli

import (
	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/observability"
)

func observeService() observability.Service {
	return observability.NewService(func() (observability.Client, error) {
		c, err := apiClient()
		if err != nil {
			return nil, err
		}
		return c, nil
	})
}

// healthCmd wires the health-check command to the CLI's authenticated API
// client.
func healthCmd() *cobra.Command {
	return observability.NewHealthCommand(observeService())
}

// statusCmd wires the status command to the CLI's authenticated API client.
func statusCmd() *cobra.Command {
	return observability.NewStatusCommand(observeService())
}

// metricsCmd wires the metrics command to the CLI's authenticated API client.
func metricsCmd() *cobra.Command {
	return observability.NewMetricsCommand(observeService())
}

// logsCmd wires the logs command to the CLI's authenticated API client.
func logsCmd() *cobra.Command {
	return observability.NewLogsCommand(observeService())
}

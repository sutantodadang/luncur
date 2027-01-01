package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sutantodadang/luncur/internal/cli/node"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/up"
)

// nodeCmd wires the cluster-node domain to the CLI's authenticated API client
// and the server-local K3s token/kubeconfig.
func nodeCmd() *cobra.Command {
	return node.NewCommand(node.NewService(
		func() (node.Client, error) {
			c, err := apiClient()
			if err != nil {
				return nil, err
			}
			return c, nil
		},
		func() (string, error) {
			raw, err := os.ReadFile(up.NodeTokenPath)
			if err != nil {
				return "", err
			}
			return strings.TrimSpace(string(raw)), nil
		},
		func(ctx context.Context) (string, error) {
			kc, err := kube.New(up.K3sKubeconfig)
			if err != nil {
				return "", fmt.Errorf("connect to kubernetes: %w (use --ip)", err)
			}
			ip, err := kc.NodeIP(ctx)
			if err != nil {
				return "", fmt.Errorf("detect IP: %w (use --ip)", err)
			}
			return ip, nil
		},
	))
}

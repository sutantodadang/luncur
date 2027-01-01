package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/native"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

func nativeRouteCmd() *cobra.Command {
	root := &cobra.Command{
		Use: "native-route", Short: "Verify live native Gateway routing and backend readiness",
	}
	var namespace, kubeContext, kubeconfig, uid, httpsPath string
	verify := &cobra.Command{
		Use: "verify APPLICATION", Short: "Read-only verify of a current owned Gateway route and ready backends",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if kubeContext == "" || len(validation.IsDNS1123Label(namespace)) != 0 || uid == "" {
				return fmt.Errorf("explicit --context, --namespace and --uid required")
			}
			if httpsPath != "" && (!strings.HasPrefix(httpsPath, "/") || strings.HasPrefix(httpsPath, "//") || strings.ContainsAny(httpsPath, "?# \t\r\n") || len(httpsPath) > 256) {
				return fmt.Errorf("--https-path must be an absolute HTTP health path without query or fragment")
			}
			loading := clientcmd.NewDefaultClientConfigLoadingRules()
			loading.ExplicitPath = kubeconfig
			cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
			if err != nil {
				return fmt.Errorf("kube config: %w", err)
			}
			client, err := dynamic.NewForConfig(cfg)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
			defer cancel()
			report, err := native.VerifyRouteReadiness(ctx, client, namespace, args[0], types.UID(uid))
			if err != nil {
				return err
			}
			result := struct {
				Route       native.RouteReadiness `json:"route"`
				HTTPSProbed bool                  `json:"httpsProbed"`
			}{Route: report}
			if httpsPath != "" {
				httpClient := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
					return http.ErrUseLastResponse
				}}
				for _, hostname := range report.Hostnames {
					if err := probeNativeHTTPS(ctx, httpClient, hostname, httpsPath); err != nil {
						return err
					}
				}
				result.HTTPSProbed = true
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(result)
		},
	}
	verify.Flags().StringVarP(&namespace, "namespace", "n", "", "Explicit Application namespace")
	verify.Flags().StringVar(&kubeContext, "context", "", "Explicit Kubernetes context")
	verify.Flags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path (standard loading rules by default)")
	verify.Flags().StringVar(&uid, "uid", "", "Reviewed Application UID")
	verify.Flags().StringVar(&httpsPath, "https-path", "", "Optional HTTPS GET health path for every declared hostname (TLS verified, no redirects)")
	root.AddCommand(verify)
	return root
}

// probeNativeHTTPS verifies externally reachable TLS and a successful HTTP
// response from this caller's perspective only. It doesn't prove the response
// came from a particular version, replica, or cluster.
func probeNativeHTTPS(ctx context.Context, client *http.Client, host, path string) error {
	u := url.URL{Scheme: "https", Host: host, Path: path}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	response, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("HTTPS probe %s: %w", host, err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("HTTPS probe %s returned status %d", host, response.StatusCode)
	}
	return nil
}

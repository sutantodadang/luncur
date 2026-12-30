package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/nativedashboard"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func nativeDashboardCmd() *cobra.Command {
	var config nativedashboard.Config
	var port int
	var kubeconfig, kubeContext string
	var inCluster bool
	cmd := &cobra.Command{Use: "native-dashboard", Short: "Run the read-only native Kubernetes dashboard on loopback", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := config.Validate(); err != nil {
			return err
		}
		address, err := nativedashboard.ListenAddress(port)
		if err != nil {
			return err
		}
		if inCluster && (kubeconfig != "" || kubeContext != "") {
			return fmt.Errorf("--in-cluster cannot be combined with kubeconfig or context")
		}
		var cfg *rest.Config
		if inCluster {
			cfg, err = rest.InClusterConfig()
		} else {
			loading := clientcmd.NewDefaultClientConfigLoadingRules()
			loading.ExplicitPath = kubeconfig
			cfg, err = clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
		}
		if err != nil {
			return fmt.Errorf("kube config: %w", err)
		}
		client, err := dynamic.NewForConfig(cfg)
		if err != nil {
			return err
		}
		d, err := nativedashboard.New(client, config)
		if err != nil {
			return err
		}
		listener, err := net.Listen("tcp4", address)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		watchCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		watchDone := make(chan struct{})
		go func() { defer close(watchDone); d.Run(watchCtx) }()
		srv := &http.Server{
			Handler:           d.Handler(),
			BaseContext:       func(net.Listener) context.Context { return watchCtx },
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 << 10,
			// A fixed WriteTimeout would close healthy long-lived SSE streams.
			// The streaming handler uses a per-write deadline instead.
		}
		done := make(chan error, 1)
		go func() { done <- srv.Serve(listener) }()
		fmt.Fprintf(cmd.OutOrStdout(), "Native dashboard: http://%s (read-only, loopback only)\n", listener.Addr())
		select {
		case err = <-done:
		case <-ctx.Done():
		}
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		cancel()
		shutdown, halt := context.WithTimeout(context.Background(), 5*time.Second)
		defer halt()
		if shutdownErr := srv.Shutdown(shutdown); shutdownErr != nil {
			_ = srv.Close()
			err = errors.Join(err, shutdownErr)
		}
		select {
		case <-watchDone:
		case <-shutdown.Done():
			return errors.Join(err, fmt.Errorf("dashboard watches did not stop in time"))
		}
		return err
	}}
	flags := cmd.Flags()
	flags.StringVarP(&config.Namespace, "namespace", "n", "luncur-apps", "Application, Release and Deployment namespace")
	flags.StringVar(&config.BuildNamespace, "build-namespace", "", "Optional Build namespace; omit if native builds are disabled")
	flags.IntVar(&port, "port", 8080, "Loopback HTTP port")
	flags.IntVar(&config.MaxClients, "max-clients", 128, "Maximum concurrent event streams per dashboard process")
	flags.StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path (standard loading rules by default)")
	flags.StringVar(&kubeContext, "context", "", "Kubernetes context (default current)")
	flags.BoolVar(&inCluster, "in-cluster", false, "Use the pod's service account; access via kubectl port-forward only")
	return cmd
}

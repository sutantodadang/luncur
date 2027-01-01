package cli

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/metrics"
	"github.com/sutantodadang/luncur/internal/nativedashboard"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func nativeDashboardCmd() *cobra.Command {
	var config nativedashboard.Config
	var port int
	var kubeconfig, kubeContext, teamURL, certFile, keyFile, metricsAddr string
	var inCluster, enableMutations bool
	cmd := &cobra.Command{Use: "native-dashboard", Short: "Run the native Kubernetes dashboard (local or authenticated TLS)", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := config.Validate(); err != nil {
			return err
		}
		address, err := nativedashboard.ListenAddress(port)
		if err != nil {
			return err
		}
		if enableMutations && teamURL == "" {
			return fmt.Errorf("--enable-mutations requires --team-url and authenticated TLS")
		}
		var tlsConfig *tls.Config
		if teamURL != "" {
			if _, err := nativedashboard.TeamOrigin(teamURL); err != nil {
				return err
			}
			if certFile == "" || keyFile == "" {
				return fmt.Errorf("--team-url requires --tls-cert-file and --tls-key-file")
			}
			certificate, err := tls.LoadX509KeyPair(certFile, keyFile)
			if err != nil {
				return fmt.Errorf("team dashboard TLS: %w", err)
			}
			tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{certificate}}
			address = fmt.Sprintf("0.0.0.0:%d", port)
		} else if certFile != "" || keyFile != "" {
			return fmt.Errorf("--tls-cert-file and --tls-key-file require --team-url (local mode stays loopback-only)")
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
		reg := metrics.NewRegistry()
		metrics.InstrumentRestConfig(cfg, reg)
		client, err := dynamic.NewForConfig(cfg)
		if err != nil {
			return err
		}
		d, err := nativedashboard.NewWithMetrics(client, config, reg)
		if err != nil {
			return err
		}
		handler := d.Handler()
		maxHeaderBytes := 8 << 10
		if tlsConfig != nil {
			if enableMutations {
				handler, err = d.TeamMutationHandler(teamURL, cfg)
			} else {
				handler, err = d.TeamHandler(teamURL, cfg)
			}
			if err != nil {
				return err
			}
			maxHeaderBytes = 32 << 10
		}
		listener, err := net.Listen("tcp4", address)
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if metricsAddr != "" {
			go func() {
				if err := metrics.Serve(ctx, metricsAddr, d.Metrics()); err != nil && ctx.Err() == nil {
					log.Printf("dashboard metrics listener: %v", err)
				}
			}()
		}
		watchCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		watchDone := make(chan struct{})
		go func() { defer close(watchDone); d.Run(watchCtx) }()
		srv := &http.Server{
			Handler:           handler,
			TLSConfig:         tlsConfig,
			BaseContext:       func(net.Listener) context.Context { return watchCtx },
			ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: maxHeaderBytes,
			// A fixed WriteTimeout would close healthy long-lived SSE streams.
			// The streaming handler uses a per-write deadline instead.
		}
		done := make(chan error, 1)
		if tlsConfig != nil {
			go func() { done <- srv.ServeTLS(listener, "", "") }()
			mode := "read-only"
			if enableMutations {
				mode = "user-authorized Application mutations"
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Native dashboard: %s (%s, Kubernetes bearer authorization, TLS listener %s)\n", teamURL, mode, listener.Addr())
		} else {
			go func() { done <- srv.Serve(listener) }()
			fmt.Fprintf(cmd.OutOrStdout(), "Native dashboard: http://%s (read-only, loopback only)\n", listener.Addr())
		}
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
	flags.BoolVar(&config.IncludeJobs, "include-jobs", false, "Watch native CronJobs and manual/scheduled Jobs (requires additional namespace list/watch RBAC)")
	flags.StringVar(&config.BuildNamespace, "build-namespace", "", "Optional Build namespace; omit if native builds are disabled")
	flags.IntVar(&port, "port", 8080, "HTTP loopback or authenticated HTTPS port")
	flags.StringVar(&teamURL, "team-url", "", "Opt in to Kubernetes bearer authorization at this public HTTPS origin")
	flags.BoolVar(&enableMutations, "enable-mutations", false, "Enable user-authorized Application mutations in team TLS mode")
	flags.StringVar(&certFile, "tls-cert-file", "", "TLS certificate chain for team mode")
	flags.StringVar(&keyFile, "tls-key-file", "", "TLS private key for team mode")
	flags.IntVar(&config.MaxClients, "max-clients", 128, "Maximum concurrent event streams per dashboard process")
	flags.StringVar(&metricsAddr, "metrics-address", "", "Optional Prometheus metrics listen address (empty disables)")
	flags.StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path (standard loading rules by default)")
	flags.StringVar(&kubeContext, "context", "", "Kubernetes context (default current)")
	flags.BoolVar(&inCluster, "in-cluster", false, "Use the pod's service account for shared watches")
	return cmd
}

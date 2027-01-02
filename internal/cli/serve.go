package cli

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	auditexporters "github.com/sutantodadang/luncur/internal/audit/exporters"
	auditservices "github.com/sutantodadang/luncur/internal/audit/services"
	"github.com/sutantodadang/luncur/internal/build"
	"github.com/sutantodadang/luncur/internal/gitssh"
	"github.com/sutantodadang/luncur/internal/kube"
	"github.com/sutantodadang/luncur/internal/secret"
	"github.com/sutantodadang/luncur/internal/server"
	"github.com/sutantodadang/luncur/internal/store"
	"github.com/sutantodadang/luncur/internal/up"
)

// bootstrapAdmin creates the initial admin from "email:password" iff the
// users table is empty. Idempotent so `luncur serve` restarts are safe.
func bootstrapAdmin(st *store.Store, spec string) error {
	email, password, ok := strings.Cut(spec, ":")
	if !ok || email == "" || password == "" {
		return fmt.Errorf("--bootstrap-admin must be email:password")
	}
	var n int
	if err := st.DB().QueryRow(`SELECT count(*) FROM users`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err := st.CreateUser(email, password, "admin")
	return err
}

func runStartupKubeOperation(timeout time.Duration, operation func(context.Context) error) (time.Duration, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	started := time.Now()
	err := operation(ctx)
	return time.Since(started), err
}

func serveCmd() *cobra.Command {
	var dbPath, listen, bootstrap, kubeconfig, secretKeyFile, externalIP string
	var profile, scopeConfig, metricsAddr string
	var auditExportURL string
	var dataDir, builderImage, registryHost string
	var sshListen, sshHostKeyFile string
	var certProvider, gatewayProvider, acmeEmail string
	const startupKubeOperationTimeout = 10 * time.Second
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the luncur API server",
		RunE: func(cmd *cobra.Command, args []string) error {
			if profile == "" {
				profile = "compat"
			}
			if profile != "compat" && profile != "native" {
				return fmt.Errorf("--profile must be compat or native")
			}
			if profile == "native" {
				if metricsAddr == "" {
					return runNativeProfileServe(cmd.Context(), listen, kubeconfig, scopeConfig, version, externalIP)
				}
				return runNativeProfileServeWithMetrics(cmd.Context(), listen, kubeconfig, scopeConfig, version, externalIP, metricsAddr)
			}
			var auditExporter auditservices.AuditExporter
			if auditExportURL != "" {
				exporter, err := auditexporters.NewHTTPAuditExporter(auditExportURL, nil)
				if err != nil {
					return err
				}
				auditExporter = exporter
			}
			st, err := store.Open(dbPath)
			if err != nil {
				return err
			}
			defer func() { _ = st.Close() }()
			if bootstrap != "" {
				if err := bootstrapAdmin(st, bootstrap); err != nil {
					return err
				}
			}

			keyFile := secretKeyFile
			if keyFile == "" {
				keyFile = filepath.Join(filepath.Dir(dbPath), "luncur.key")
			}
			sealer, err := secret.LoadOrCreate(keyFile)
			if err != nil {
				return err
			}

			if certProvider != "" {
				if err := st.SetSetting("cert_provider", certProvider); err != nil {
					return err
				}
			}
			if gatewayProvider != "" {
				if gatewayProvider != "traefik" && gatewayProvider != "seimbang" {
					return fmt.Errorf("--gateway-provider must be traefik or seimbang")
				}
				if err := st.SetSetting("gateway_provider", gatewayProvider); err != nil {
					return err
				}
			}
			if acmeEmail != "" {
				if err := st.SetSetting("acme_email", acmeEmail); err != nil {
					return err
				}
			}

			var kubeClient *kube.Client
			kc, err := kube.New(kubeconfig)
			if err != nil {
				log.Printf("warning: kubernetes unavailable: %v", err)
			} else {
				kubeClient = kc
			}

			if kubeClient != nil {
				log.Printf("startup: ensure system infra started")
				elapsed, err := runStartupKubeOperation(startupKubeOperationTimeout, func(ctx context.Context) error {
					return build.EnsureSystem(ctx, kubeClient,
						"luncur-system", "luncur-data", "luncur-registry", "registry:2")
				})
				if err != nil {
					log.Printf("warning: ensure system infra failed after %s: %v", elapsed, err)
				} else {
					log.Printf("startup: ensure system infra completed in %s", elapsed)
				}
			}

			// Self-heal the "luncur" ClusterRole on every boot: `luncur
			// update` only swaps the Deployment image, so a release that
			// adds RBAC rules (metrics nodes, PodDisruptionBudgets, ...)
			// otherwise breaks in the field until the operator re-runs
			// `luncur up`. Best-effort — never block or fail boot on RBAC
			// trouble. Note: upgrading from a version without this feature
			// still needs one `luncur up`, since the live ClusterRole won't
			// yet hold the "escalate" rule this call needs to update itself.
			if kubeClient != nil {
				log.Printf("startup: reconcile luncur ClusterRole started")
				var changed bool
				elapsed, err := runStartupKubeOperation(startupKubeOperationTimeout, func(ctx context.Context) error {
					var ensureErr error
					changed, ensureErr = kubeClient.EnsureClusterRole(ctx, up.LuncurClusterRole())
					return ensureErr
				})
				if err != nil {
					log.Printf("rbac self-heal: %v after %s (run 'luncur up' to update permissions)", err, elapsed)
				} else if changed {
					log.Printf("startup: ClusterRole/luncur updated in %s", elapsed)
				} else {
					log.Printf("startup: ClusterRole/luncur already current (%s)", elapsed)
				}
			}

			if kubeClient != nil {
				provider, err := st.GetSetting("cert_provider")
				if err != nil || provider == "" {
					provider = "builtin"
				}
				gv := ""
				switch provider {
				case "traefik":
					gv = "helm.cattle.io/v1"
				case "cert-manager":
					gv = "cert-manager.io/v1"
				}
				if gv != "" {
					log.Printf("startup: checking cert-provider %q prerequisites", provider)
					var ok bool
					elapsed, err := runStartupKubeOperation(startupKubeOperationTimeout, func(ctx context.Context) error {
						var checkErr error
						ok, checkErr = kubeClient.HasGroupVersion(ctx, gv)
						return checkErr
					})
					if err != nil {
						log.Printf("warning: checking cert-provider %q prerequisites failed after %s: %v", provider, elapsed, err)
					} else if !ok {
						log.Printf("warning: cert-provider %q selected but %s is not available on this cluster — certs will not be issued until it is installed", provider, gv)
					} else {
						log.Printf("startup: cert-provider %q prerequisites ready in %s", provider, elapsed)
					}
				}
			}

			log.Printf("luncur serve listening on %s (db %s)", listen, dbPath)
			handler, pushBackend, startCerts := server.NewWithBackend(server.Deps{
				Store:         st,
				Sealer:        sealer,
				Kube:          kubeClient,
				ExternalIP:    externalIP,
				DataDir:       dataDir,
				BuilderImage:  builderImage,
				RegistryHost:  registryHost,
				SecretKeyPath: keyFile,
				Version:       version,
				AuditExporter: auditExporter,
			})
			srv := &http.Server{
				Addr:              listen,
				Handler:           handler,
				ReadHeaderTimeout: 5 * time.Second,
				ReadTimeout:       30 * time.Second,
				WriteTimeout:      30 * time.Second,
				IdleTimeout:       120 * time.Second,
			}

			errCh := make(chan error, 1)
			go func() {
				if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					errCh <- err
				} else {
					errCh <- nil
				}
			}()

			var sshSrv *gitssh.Server
			if sshListen != "" {
				hostKeyPath := sshHostKeyFile
				if hostKeyPath == "" {
					hostKeyPath = filepath.Join(filepath.Dir(dbPath), "luncur_host_key")
				}
				hostKey, err := gitssh.LoadOrCreateHostKey(hostKeyPath)
				if err != nil {
					return fmt.Errorf("ssh host key: %w", err)
				}
				l, err := net.Listen("tcp", sshListen)
				if err != nil {
					return fmt.Errorf("ssh listen: %w", err)
				}
				sshSrv = gitssh.New(hostKey, pushBackend)
				log.Printf("luncur git-ssh listening on %s", sshListen)
				go func() {
					if err := sshSrv.Serve(l); err != nil {
						log.Printf("ssh server: %v", err)
					}
				}()
			}

			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			startCerts(ctx)

			select {
			case err := <-errCh:
				return err
			case <-ctx.Done():
				log.Printf("luncur serve shutting down")
				if sshSrv != nil {
					_ = sshSrv.Close()
				}
				shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				return srv.Shutdown(shutCtx)
			}
		},
	}
	cmd.Flags().StringVar(&profile, "profile", "compat", "server profile: compat (SQLite dashboard) or native (stateless native dashboard)")
	cmd.Flags().StringVar(&scopeConfig, "scope-config", "", "native profile scope mapping YAML/JSON file")
	cmd.Flags().StringVar(&metricsAddr, "metrics-address", "", "Optional private Prometheus metrics listen address (native profile)")
	cmd.Flags().StringVar(&dbPath, "db", "luncur.db", "path to SQLite database")
	cmd.Flags().StringVar(&listen, "listen", ":8080", "listen address")
	cmd.Flags().StringVar(&bootstrap, "bootstrap-admin", "",
		"email:password — create initial admin if no users exist")
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", "",
		"path to kubeconfig (empty tries in-cluster config)")
	cmd.Flags().StringVar(&secretKeyFile, "secret-key-file", "",
		"path to secret sealing key (default luncur.key beside --db)")
	cmd.Flags().StringVar(&externalIP, "external-ip", "", "external IP advertised to clients")
	cmd.Flags().StringVar(&dataDir, "data-dir", "./data", "directory for source-build uploads/state")
	cmd.Flags().StringVar(&builderImage, "builder-image", build.DefaultBuilderImage, "buildkit builder image")
	cmd.Flags().StringVar(&registryHost, "registry-host", "registry.luncur-system:5000", "in-cluster registry host:port")
	cmd.Flags().StringVar(&sshListen, "ssh-listen", ":2222", "git-push SSH listen address (empty disables)")
	cmd.Flags().StringVar(&sshHostKeyFile, "ssh-hostkey-file", "", "SSH host key path (default luncur_host_key beside --db)")
	cmd.Flags().StringVar(&certProvider, "cert-provider", "", "TLS cert provider to persist: builtin, traefik, or cert-manager (empty keeps the existing setting)")
	cmd.Flags().StringVar(&gatewayProvider, "gateway-provider", "", "gateway provider to persist: traefik or seimbang (empty keeps existing setting)")
	cmd.Flags().StringVar(&acmeEmail, "acme-email", "", "email for Let's Encrypt account registration (empty keeps the existing setting)")
	cmd.Flags().StringVar(&auditExportURL, "audit-export-url", "", "optional trusted HTTP audit collector URL (metadata only, async best-effort)")
	return cmd
}

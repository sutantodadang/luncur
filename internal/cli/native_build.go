package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/metrics"
	"github.com/sutantodadang/luncur/internal/nativebuild"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	coordination "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

func buildOperatorCmd() *cobra.Command {
	var config nativebuild.Config
	var kubeconfig, leaseNamespace, leaseName, metricsAddr string
	cmd := &cobra.Command{Use: "build-operator", Short: "Run the optional Kubernetes-native Build controller", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := config.Validate(); err != nil {
			return err
		}
		if len(validation.IsDNS1123Label(leaseNamespace)) != 0 || len(validation.IsDNS1123Subdomain(leaseName)) != 0 {
			return fmt.Errorf("valid lease namespace and name are required")
		}
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		var cfg *rest.Config
		var err error
		if kubeconfig == "" {
			cfg, err = rest.InClusterConfig()
		} else {
			cfg, err = clientcmd.BuildConfigFromFlags("", kubeconfig)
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
		leases, err := coordination.NewForConfig(cfg)
		if err != nil {
			return err
		}
		ctrl, err := nativebuild.NewWithMetrics(client, config, reg)
		if err != nil {
			return err
		}
		if metricsAddr != "" {
			go func() {
				if err := metrics.Serve(ctx, metricsAddr, ctrl.Metrics()); err != nil && ctx.Err() == nil {
					log.Printf("build operator metrics listener: %v", err)
				}
			}()
		}
		return runNativeLeader(ctx, leases, leaseNamespace, leaseName, ctrl.Run, reg)
	}}
	flags := cmd.Flags()
	flags.StringVar(&config.Namespace, "namespace", "", "Build namespace (required)")
	flags.StringVar(&config.RunnerImage, "runner-image", "", "Trusted build client image (required)")
	flags.StringVar(&config.BuildkitAddress, "buildkit-address", "", "Remote BuildKit tcp://host:port endpoint (mTLS required)")
	flags.StringVar(&config.GitHost, "git-host", "github.com", "Approved public Git HTTPS hostname")
	flags.StringVar(&config.RepositoryPrefix, "registry-prefix", "", "Approved output registry/repository prefix (required)")
	flags.StringVar(&config.TLSSecret, "tls-secret", "luncur-buildkit-client", "Build namespace Secret with ca.pem, cert.pem, key.pem")
	flags.StringVar(&config.PrivateGitURL, "private-git-url", "", "Exact administrator-approved credential-free HTTPS repository URL")
	flags.StringVar(&config.GitCredentialSecret, "git-credential-secret", "", "Separate username/token Secret mounted only by the private fetch init container")
	flags.StringVar(&config.RegistrySecret, "registry-secret", "luncur-build-registry", "Fixed Docker config Secret, empty for anonymous push")
	flags.StringVar(&leaseNamespace, "lease-namespace", "luncur-native-system", "Coordination Lease namespace")
	flags.StringVar(&leaseName, "lease-name", "luncur-native-build", "Unique coordination Lease name")
	flags.StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path; default in-cluster")
	flags.StringVar(&metricsAddr, "metrics-address", "", "Optional Prometheus metrics listen address (empty disables)")
	flags.IntVar(&config.Workers, "workers", 2, "Maximum concurrent reconciliations, not builds")
	return cmd
}

func nativeBuildCmd() *cobra.Command {
	var namespace, releaseNamespace, kubeconfig, kubeContext string
	cmd := &cobra.Command{Use: "native-build", Short: "Manage native build results"}
	cmd.PersistentFlags().StringVarP(&namespace, "namespace", "n", "", "Build namespace (required)")
	cmd.PersistentFlags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path (standard loading rules by default)")
	cmd.PersistentFlags().StringVar(&kubeContext, "context", "", "Kubernetes context (default current)")
	release := &cobra.Command{Use: "release BUILD RELEASE", Short: "Create an immutable Release from a successful Build (does not deploy)", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, args []string) error {
		if len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1123Label(releaseNamespace)) != 0 {
			return fmt.Errorf("valid --namespace and --release-namespace are required")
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
		ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
		defer cancel()
		result, err := nativebuild.PublishRelease(ctx, client, namespace, args[0], releaseNamespace, args[1])
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "Release %s/%s created; use native-release promote to select it for an Application\n", result.GetNamespace(), result.GetName())
		return err
	}}
	release.Flags().StringVar(&releaseNamespace, "release-namespace", "", "Destination Application/Release namespace (required)")
	var submit nativebuild.SubmitOptions
	build := &cobra.Command{Use: "submit", Short: "Submit one digest-addressed Git commit build (dry-run by default)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if kubeContext == "" || len(validation.IsDNS1123Label(namespace)) != 0 {
				return fmt.Errorf("explicit --context and --namespace required")
			}
			submit.Namespace = namespace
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
			ctx, cancel := context.WithTimeout(cmd.Context(), 30*time.Second)
			defer cancel()
			result, err := nativebuild.SubmitBuild(ctx, client, submit)
			if err != nil {
				return err
			}
			enc := json.NewEncoder(cmd.OutOrStdout())
			enc.SetIndent("", "  ")
			return enc.Encode(result)
		}}
	build.Flags().StringVar(&submit.GitHost, "git-host", "github.com", "Approved Git HTTPS hostname matching the Build operator")
	build.Flags().StringVar(&submit.Spec.GitURL, "git-url", "", "Credential-free HTTPS Git URL")
	build.Flags().StringVar(&submit.Spec.Commit, "commit", "", "Exact 40-character lowercase commit SHA")
	build.Flags().StringVar(&submit.Spec.Context, "build-context", ".", "Repository-relative Dockerfile context")
	build.Flags().StringVar(&submit.Spec.Repository, "repository", "", "Approved output repository suffix")
	build.Flags().Int64Var(&submit.Spec.TimeoutSeconds, "timeout", 900, "Build deadline in seconds")
	build.Flags().StringVar(&submit.Attempt, "attempt", "", "Optional explicit unique retry identity; never set for ordinary duplicate delivery")
	build.Flags().BoolVar(&submit.Apply, "apply", false, "Create the Build instead of server-side dry-run")
	cmd.AddCommand(release, build)
	return cmd
}

package cli

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/metrics"
	"github.com/sutantodadang/luncur/internal/native"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	coordination "k8s.io/client-go/kubernetes/typed/coordination/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/tools/leaderelection"
	"k8s.io/client-go/tools/leaderelection/resourcelock"
)

// Unlike serve, operator requires no local filesystem/database or registry.
// It is an opt-in runtime for the declarative APIs, installed separately so
// existing Luncur installations are never silently migrated.
func operatorCmd() *cobra.Command {
	var namespace, kubeconfig, leaseNamespace, leaseName, metricsAddr string
	var workers int
	var gateway bool
	cmd := &cobra.Command{Use: "operator", Short: "Run the experimental Kubernetes-native application controller (no Luncur database)", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1123Label(leaseNamespace)) != 0 || len(validation.IsDNS1123Subdomain(leaseName)) != 0 {
			return fmt.Errorf("valid --namespace, --lease-namespace and --lease-name are required")
		}
		if workers < 1 || workers > 32 {
			return fmt.Errorf("--workers must be between 1 and 32")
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
		dyn, err := dynamic.NewForConfig(cfg)
		if err != nil {
			return err
		}
		leases, err := coordination.NewForConfig(cfg)
		if err != nil {
			return err
		}
		ctrl, err := native.NewWithMetrics(dyn, namespace, gateway, workers, reg)
		if err != nil {
			return err
		}
		if metricsAddr != "" {
			go func() {
				if err := metrics.Serve(ctx, metricsAddr, ctrl.Metrics()); err != nil && ctx.Err() == nil {
					log.Printf("operator metrics listener: %v", err)
				}
			}()
		}
		return runNativeLeader(ctx, leases, leaseNamespace, leaseName, ctrl.Run, reg)
	}}
	cmd.Flags().StringVar(&namespace, "namespace", "", "Application namespace to reconcile (required; never all namespaces)")
	cmd.Flags().StringVar(&leaseNamespace, "lease-namespace", "luncur-native-system", "Namespace of the coordination Lease")
	cmd.Flags().StringVar(&leaseName, "lease-name", "luncur-native", "Lease name (unique per watched namespace)")
	cmd.Flags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path; default in-cluster authentication")
	cmd.Flags().StringVar(&metricsAddr, "metrics-address", "", "Optional Prometheus metrics listen address (empty disables)")
	cmd.Flags().IntVar(&workers, "workers", 2, "Maximum parallel application reconciliations")
	cmd.Flags().BoolVar(&gateway, "gateway", false, "Manage HTTPRoutes (requires Gateway API CRDs and RBAC)")
	return cmd
}

// runNativeLeader shares the same failover and shutdown contract across native controllers.
func runNativeLeader(ctx context.Context, leases coordination.CoordinationV1Interface, leaseNamespace, leaseName string, run func(context.Context) error, reg *metrics.Registry) error {
	// Unique identity on process restart, even if the pod/hostname is reused.
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	lock := &resourcelock.LeaseLock{LeaseMeta: metav1.ObjectMeta{Namespace: leaseNamespace, Name: leaseName}, Client: leases, LockConfig: resourcelock.ResourceLockConfig{Identity: host + "_" + string(uuid.NewUUID())}}
	// An exit after loss of leadership forces a fresh informer/controller on
	// restart. Do not release immediately: an API call may still be in flight.
	electionCtx, cancelElection := context.WithCancel(ctx)
	defer cancelElection()
	result := make(chan error, 1)
	started := make(chan struct{})
	var leader *metrics.Gauge
	if reg != nil {
		leader = reg.Gauge("luncur_leader_election_is_leader", "Whether this replica currently holds the controller Lease (1 yes, 0 no).")
		leader.Set(0)
	}
	elector, err := leaderelection.NewLeaderElector(leaderelection.LeaderElectionConfig{Lock: lock, LeaseDuration: 15 * time.Second, RenewDeadline: 10 * time.Second, RetryPeriod: 2 * time.Second, ReleaseOnCancel: false, Name: leaseName, Callbacks: leaderelection.LeaderCallbacks{
		OnStartedLeading: func(leaderCtx context.Context) {
			if leader != nil {
				leader.Set(1)
			}
			close(started)
			result <- run(leaderCtx)
			cancelElection()
		},
		OnStoppedLeading: func() {
			if leader != nil {
				leader.Set(0)
			}
		},
	}})
	if err != nil {
		return err
	}
	elector.Run(electionCtx)
	shouldWait := elector.IsLeader()
	select {
	case <-started:
		shouldWait = true
	default:
	}
	if shouldWait {
		select {
		case err := <-result:
			if err != nil {
				return err
			}
		case <-time.After(35 * time.Second):
			return fmt.Errorf("native controller did not stop after lease ended")
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return fmt.Errorf("native operator lost leadership")
}

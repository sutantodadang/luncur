package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/native"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
)

func nativeJobCmd() *cobra.Command {
	root := &cobra.Command{
		Use: "native-job", Short: "Run a reviewed Release as a native one-shot Kubernetes Job",
	}
	var o native.ManualJobOptions
	var kubeconfig, kubeContext, releaseUID, cpu, memory, cpuLimit, memoryLimit string
	run := &cobra.Command{
		Use: "run RELEASE", Short: "Server-side dry-run of a unique Job (use --apply to create)",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if kubeContext == "" || len(validation.IsDNS1123Label(o.Namespace)) != 0 ||
				len(validation.IsDNS1123Label(o.Name)) != 0 || releaseUID == "" {
				return fmt.Errorf("explicit --context, --namespace, --name and --release-uid are required")
			}
			o.Release = native.ReleaseRef{Name: args[0], UID: types.UID(releaseUID)}
			o.Resources = native.Resources{Requests: map[string]string{"cpu": cpu, "memory": memory}, Limits: map[string]string{}}
			if cpuLimit != "" {
				o.Resources.Limits["cpu"] = cpuLimit
			}
			if memoryLimit != "" {
				o.Resources.Limits["memory"] = memoryLimit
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
			result, err := native.RunManualJob(ctx, client, o)
			if err != nil {
				return err
			}
			encoder := json.NewEncoder(cmd.OutOrStdout())
			encoder.SetIndent("", "  ")
			return encoder.Encode(result)
		},
	}
	run.Flags().StringVarP(&o.Namespace, "namespace", "n", "", "Explicit target namespace")
	run.Flags().StringVar(&kubeContext, "context", "", "Explicit Kubernetes context")
	run.Flags().StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path (standard loading rules by default)")
	run.Flags().StringVar(&o.Name, "name", "", "Unique Job name; never reuse a completed run name")
	run.Flags().StringVar(&releaseUID, "release-uid", "", "Reviewed immutable Release UID")
	run.Flags().StringVar(&cpu, "cpu", "100m", "CPU request")
	run.Flags().StringVar(&memory, "memory", "128Mi", "Memory request")
	run.Flags().StringVar(&cpuLimit, "cpu-limit", "", "CPU limit (optional)")
	run.Flags().StringVar(&memoryLimit, "memory-limit", "", "Memory limit (optional)")
	run.Flags().StringSliceVar(&o.ConfigMapRefs, "configmap", nil, "Existing namespace-local ConfigMap names")
	run.Flags().StringSliceVar(&o.SecretRefs, "secret", nil, "Existing namespace-local Secret names (never read values)")
	run.Flags().StringSliceVar(&o.ImagePullSecrets, "image-pull-secret", nil, "Existing namespace-local image pull secret names")
	run.Flags().Int32Var(&o.GPUCount, "gpu-count", 0, "NVIDIA GPUs (requires tenant quota and configured runtime)")
	run.Flags().Int64Var(&o.ActiveDeadlineSeconds, "deadline", 3600, "Maximum active duration in seconds")
	run.Flags().Int64Var(&o.TTLSeconds, "ttl", 86400, "Seconds to retain a finished Job")
	run.Flags().BoolVar(&o.Apply, "apply", false, "Create the Job instead of server-side dry-run")
	root.AddCommand(run)
	return root
}

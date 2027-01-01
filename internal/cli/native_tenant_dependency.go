package cli

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"
	"github.com/sutantodadang/luncur/internal/nativetenant"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

func tenantDependencyCmd() *cobra.Command {
	var req nativetenant.LegacyDependency
	var kubeconfig, kubeContext, appUID, serviceUID string
	cmd := &cobra.Command{
		Use:   "legacy-dependency APPLICATION",
		Short: "Render reviewable UID-scoped egress to a retained legacy addon (read-only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if kubeContext == "" || req.Namespace == "" || req.LegacyNamespace == "" || req.Service == "" || appUID == "" || serviceUID == "" || req.Port == 0 {
				return fmt.Errorf("explicit context, namespaces, Service, both UIDs and port required")
			}
			req.Application, req.ApplicationUID, req.ServiceUID = args[0], types.UID(appUID), types.UID(serviceUID)
			loading := clientcmd.NewDefaultClientConfigLoadingRules()
			loading.ExplicitPath = kubeconfig
			cfg, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
			if err != nil {
				return fmt.Errorf("kube config: %w", err)
			}
			cfg.Timeout = 15 * time.Second
			kube, err := kubernetes.NewForConfig(cfg)
			if err != nil {
				return err
			}
			dyn, err := dynamic.NewForConfig(cfg)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Minute)
			defer cancel()
			data, err := nativetenant.RenderLegacyDependency(ctx, kube, dyn, req)
			if err != nil {
				return err
			}
			_, err = cmd.OutOrStdout().Write(data)
			return err
		},
	}
	flags := cmd.Flags()
	flags.StringVarP(&req.Namespace, "namespace", "n", "", "Native Application namespace")
	flags.StringVar(&req.LegacyNamespace, "legacy-namespace", "", "Retained legacy addon namespace")
	flags.StringVar(&req.Service, "service", "", "Retained headless addon Service name")
	flags.StringVar(&appUID, "uid", "", "Reviewed native Application UID")
	flags.StringVar(&serviceUID, "service-uid", "", "Reviewed legacy addon Service UID")
	flags.Int32Var(&req.Port, "port", 0, "Reviewed TCP Service and Pod port")
	flags.StringVar(&kubeContext, "context", "", "Explicit Kubernetes context")
	flags.StringVar(&kubeconfig, "kubeconfig", "", "Kubeconfig path (standard loading rules by default)")
	return cmd
}

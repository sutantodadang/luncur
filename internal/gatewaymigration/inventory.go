package gatewaymigration

import (
	"context"
	"encoding/json"
	"fmt"

	netv1 "k8s.io/api/networking/v1"
)

type InventoryReader interface {
	DeploymentGatewayProvider(context.Context) (string, bool, error)
	DeploymentCertProvider(context.Context) (string, bool, error)
	GatewayMigrationDeploymentInfo(context.Context) (image string, args []string, err error)
	GatewayMigrationIngresses(context.Context) ([]netv1.Ingress, error)
	GatewayMigrationTraefikResources(context.Context, func(kind, namespace, name string)) error
	GatewayMigrationNodeCount(context.Context) (int, error)
	GatewayMigrationTraefikService(context.Context) (serviceType, publicAddress string, err error)
	GatewayMigrationTraefikHelmChartConfig(context.Context) (json.RawMessage, bool, error)
	GatewayMigrationGatewayAPIReady(context.Context) (bool, error)
	GatewayMigrationSeimbangNamespaceExists(context.Context) (bool, error)
	GatewayMigrationResourceConflicts(context.Context, []netv1.Ingress, func(kind, namespace, name string)) error
}

func ReadInventory(ctx context.Context, reader InventoryReader, requiredLuncurImage string) (Inventory, error) {
	provider, exists, err := reader.DeploymentGatewayProvider(ctx)
	if err != nil {
		return Inventory{}, fmt.Errorf("read installed gateway provider: %w", err)
	}
	if !exists {
		return Inventory{}, fmt.Errorf("luncur Deployment is not installed")
	}
	image, args, err := reader.GatewayMigrationDeploymentInfo(ctx)
	if err != nil {
		return Inventory{}, err
	}
	certProvider, _, err := reader.DeploymentCertProvider(ctx)
	if err != nil {
		return Inventory{}, fmt.Errorf("read installed certificate provider: %w", err)
	}
	ingresses, err := reader.GatewayMigrationIngresses(ctx)
	if err != nil {
		return Inventory{}, err
	}
	var resources []ResourceRef
	if err := reader.GatewayMigrationTraefikResources(ctx, func(kind, namespace, name string) {
		resources = append(resources, ResourceRef{Kind: kind, Namespace: namespace, Name: name})
	}); err != nil {
		return Inventory{}, err
	}
	nodes, err := reader.GatewayMigrationNodeCount(ctx)
	if err != nil {
		return Inventory{}, err
	}
	serviceType, address, err := reader.GatewayMigrationTraefikService(ctx)
	if err != nil {
		return Inventory{}, err
	}
	helmConfig, helmConfigExists, err := reader.GatewayMigrationTraefikHelmChartConfig(ctx)
	if err != nil {
		return Inventory{}, err
	}
	usesValuesSecrets := false
	if helmConfigExists {
		var config map[string]any
		if err := json.Unmarshal(helmConfig, &config); err != nil {
			return Inventory{}, fmt.Errorf("decode Traefik HelmChartConfig metadata: %w", err)
		}
		if spec, ok := config["spec"].(map[string]any); ok {
			if valuesSecrets, ok := spec["valuesSecrets"].([]any); ok && len(valuesSecrets) != 0 {
				usesValuesSecrets = true
			}
		}
	}
	gatewayAPIReady, err := reader.GatewayMigrationGatewayAPIReady(ctx)
	if err != nil {
		return Inventory{}, err
	}
	seimbangNamespaceExists, err := reader.GatewayMigrationSeimbangNamespaceExists(ctx)
	if err != nil {
		return Inventory{}, err
	}
	var resourceConflicts []ResourceRef
	if gatewayAPIReady {
		if err := reader.GatewayMigrationResourceConflicts(ctx, ingresses, func(kind, namespace, name string) {
			resourceConflicts = append(resourceConflicts, ResourceRef{Kind: kind, Namespace: namespace, Name: name})
		}); err != nil {
			return Inventory{}, err
		}
	}
	return Inventory{
		GatewayProvider: provider, CertProvider: certProvider,
		LuncurImage: image, LuncurArgs: args, RequiredLuncurImage: requiredLuncurImage,
		NodeCount: nodes, PublicAddress: address,
		GatewayAPIReady: gatewayAPIReady, SeimbangNamespaceExists: seimbangNamespaceExists,
		ResourceConflicts: resourceConflicts, TraefikServiceType: serviceType,
		TraefikHelmConfig: helmConfig, TraefikHelmConfigExists: helmConfigExists,
		TraefikConfigUsesValuesSecrets: usesValuesSecrets,
		Ingresses:                      ingresses, TraefikResources: resources,
	}, nil
}

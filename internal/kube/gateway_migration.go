package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	netv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"
)

// ResourceIdentity contains names only. Migration preflight must never inspect
// or print Secret data while reporting unsupported Traefik resources.
type ResourceIdentity struct {
	Kind      string
	Namespace string
	Name      string
}

func (c *Client) GatewayMigrationIngresses(ctx context.Context) ([]netv1.Ingress, error) {
	if c.cs == nil {
		return nil, fmt.Errorf("kubernetes client is unavailable")
	}
	list, err := c.cs.NetworkingV1().Ingresses(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("list Ingress resources: %w", err)
	}
	return list.Items, nil
}

func (c *Client) GatewayMigrationTraefikResources(ctx context.Context, visit func(kind, namespace, name string)) error {
	if c.dyn == nil {
		return fmt.Errorf("dynamic Kubernetes client is unavailable")
	}
	for _, kind := range []string{"IngressRoute", "Middleware", "TraefikService"} {
		list, err := c.dyn.Resource(gvrByKind[kind]).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
		if meta.IsNoMatchError(err) || apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("list Traefik %s resources: %w", kind, err)
		}
		for _, item := range list.Items {
			if visit != nil {
				visit(kind, item.GetNamespace(), item.GetName())
			}
		}
	}
	return nil
}

func (c *Client) GatewayMigrationNodeCount(ctx context.Context) (int, error) {
	if c.cs == nil {
		return 0, fmt.Errorf("kubernetes client is unavailable")
	}
	nodes, err := c.cs.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return 0, fmt.Errorf("list Kubernetes nodes: %w", err)
	}
	return len(nodes.Items), nil
}

func (c *Client) GatewayMigrationTraefikService(ctx context.Context) (string, string, error) {
	if c.cs == nil {
		return "", "", fmt.Errorf("kubernetes client is unavailable")
	}
	svc, err := c.cs.CoreV1().Services("kube-system").Get(ctx, "traefik", metav1.GetOptions{})
	if err != nil {
		return "", "", fmt.Errorf("get kube-system/traefik Service: %w", err)
	}
	address := ""
	if len(svc.Spec.ExternalIPs) != 0 {
		address = svc.Spec.ExternalIPs[0]
	}
	if address == "" && len(svc.Status.LoadBalancer.Ingress) != 0 {
		address = svc.Status.LoadBalancer.Ingress[0].IP
	}
	return string(svc.Spec.Type), address, nil
}

func (c *Client) GatewayMigrationGatewayAPIReady(ctx context.Context) (bool, error) {
	return c.HasGroupVersion(ctx, "gateway.networking.k8s.io/v1")
}

func (c *Client) GatewayMigrationSeimbangNamespaceExists(ctx context.Context) (bool, error) {
	if c.dyn == nil {
		return false, fmt.Errorf("dynamic Kubernetes client is unavailable")
	}
	_, err := c.dyn.Resource(gvrByKind["Namespace"]).Get(ctx, "seimbang-system", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check seimbang-system namespace: %w", err)
	}
	return true, nil
}

const gatewayMigrationOwnerLabel = "luncur.dev/gateway-migration-id"

func (c *Client) GatewayMigrationCreateNamespace(ctx context.Context, migrationID string) error {
	if c.cs == nil || migrationID == "" {
		return fmt.Errorf("kubernetes client and migration ID are required")
	}
	namespace := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name: "seimbang-system",
		Labels: map[string]string{
			"app.kubernetes.io/managed-by":       "luncur",
			"pod-security.kubernetes.io/enforce": "baseline",
			gatewayMigrationOwnerLabel:           migrationID,
		},
	}}
	if _, err := c.cs.CoreV1().Namespaces().Create(ctx, namespace, metav1.CreateOptions{}); err != nil {
		return fmt.Errorf("create migration-owned seimbang-system namespace: %w", err)
	}
	return nil
}

func (c *Client) GatewayMigrationDeleteNamespace(ctx context.Context, migrationID string) error {
	if c.cs == nil || migrationID == "" {
		return fmt.Errorf("kubernetes client and migration ID are required")
	}
	resource := c.cs.CoreV1().Namespaces()
	namespace, err := resource.Get(ctx, "seimbang-system", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("get seimbang-system namespace before rollback cleanup: %w", err)
	}
	if namespace.Labels[gatewayMigrationOwnerLabel] != migrationID {
		return fmt.Errorf("refuse to delete seimbang-system namespace not owned by migration %s", migrationID)
	}
	if err := resource.Delete(ctx, "seimbang-system", metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete migration-owned seimbang-system namespace: %w", err)
	}
	for {
		_, err := resource.Get(ctx, "seimbang-system", metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("wait for migration-owned seimbang-system namespace deletion: %w", err)
		}
		if err := waitMigrationPoll(ctx, 500*time.Millisecond, "namespace deletion seimbang-system"); err != nil {
			return err
		}
	}
}

// GatewayMigrationResourceConflicts checks names only; no Secret objects are read.
func (c *Client) GatewayMigrationResourceConflicts(ctx context.Context, ingresses []netv1.Ingress, visit func(kind, namespace, name string)) error {
	if c.dyn == nil {
		return fmt.Errorf("dynamic Kubernetes client is unavailable")
	}
	for _, ingress := range ingresses {
		checks := []ResourceIdentity{
			{Kind: "Gateway", Namespace: ingress.Namespace, Name: ingress.Name},
			{Kind: "HTTPRoute", Namespace: ingress.Namespace, Name: ingress.Name},
		}
		if len(ingress.Spec.TLS) != 0 {
			checks = append(checks,
				ResourceIdentity{Kind: "Role", Namespace: ingress.Namespace, Name: "seimbang-secret-reader"},
				ResourceIdentity{Kind: "RoleBinding", Namespace: ingress.Namespace, Name: "seimbang-secret-reader"},
			)
		}
		for _, ref := range checks {
			_, err := c.dyn.Resource(gvrByKind[ref.Kind]).Namespace(ref.Namespace).Get(ctx, ref.Name, metav1.GetOptions{})
			if apierrors.IsNotFound(err) {
				continue
			}
			if err != nil {
				return fmt.Errorf("check migration resource %s %s/%s: %w", ref.Kind, ref.Namespace, ref.Name, err)
			}
			if visit != nil {
				visit(ref.Kind, ref.Namespace, ref.Name)
			}
		}
	}
	return nil
}

func (c *Client) GatewayMigrationDeployment(ctx context.Context) (*unstructured.Unstructured, error) {
	if c.dyn == nil {
		return nil, fmt.Errorf("dynamic Kubernetes client is unavailable")
	}
	deployment, err := c.dyn.Resource(gvrByKind["Deployment"]).Namespace("luncur-system").Get(ctx, "luncur", metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("get luncur-system/luncur Deployment: %w", err)
	}
	return deployment, nil
}

func (c *Client) GatewayMigrationDeploymentInfo(ctx context.Context) (string, []string, error) {
	deployment, err := c.GatewayMigrationDeployment(ctx)
	if err != nil {
		return "", nil, err
	}
	containers, _, err := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "containers")
	if err != nil {
		return "", nil, fmt.Errorf("read Luncur Deployment containers: %w", err)
	}
	for _, raw := range containers {
		container, ok := raw.(map[string]any)
		if !ok || container["name"] != "luncur" {
			continue
		}
		image, _, err := unstructured.NestedString(container, "image")
		if err != nil {
			return "", nil, err
		}
		args, _, err := unstructured.NestedStringSlice(container, "args")
		if err != nil {
			return "", nil, err
		}
		return image, args, nil
	}
	return "", nil, fmt.Errorf("luncur container is missing from Deployment")
}

func (c *Client) GatewayMigrationTraefikHelmChartConfig(ctx context.Context) (json.RawMessage, bool, error) {
	if c.dyn == nil {
		return nil, false, fmt.Errorf("dynamic Kubernetes client is unavailable")
	}
	config, err := c.dyn.Resource(gvrByKind["HelmChartConfig"]).Namespace("kube-system").Get(ctx, "traefik", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("get kube-system/HelmChartConfig/traefik: %w", err)
	}
	clean := config.DeepCopy()
	clean.Object["status"] = nil
	metadata, _, _ := unstructured.NestedMap(clean.Object, "metadata")
	for _, key := range []string{"resourceVersion", "uid", "managedFields", "creationTimestamp", "generation"} {
		delete(metadata, key)
	}
	clean.Object["metadata"] = metadata
	data, err := json.Marshal(clean.Object)
	if err != nil {
		return nil, false, fmt.Errorf("encode Traefik HelmChartConfig: %w", err)
	}
	return data, true, nil
}

func (c *Client) GatewayMigrationSetTraefikServiceType(ctx context.Context, serviceType string) error {
	if serviceType != "ClusterIP" && serviceType != "LoadBalancer" {
		return fmt.Errorf("unsupported Traefik Service type %q", serviceType)
	}
	configJSON, exists, err := c.GatewayMigrationTraefikHelmChartConfig(ctx)
	if err != nil {
		return err
	}
	config := map[string]any{
		"apiVersion": "helm.cattle.io/v1", "kind": "HelmChartConfig",
		"metadata": map[string]any{"name": "traefik", "namespace": "kube-system"},
		"spec":     map[string]any{},
	}
	if exists {
		if err := json.Unmarshal(configJSON, &config); err != nil {
			return fmt.Errorf("decode existing Traefik HelmChartConfig: %w", err)
		}
	}
	spec, _ := config["spec"].(map[string]any)
	if spec == nil {
		spec = map[string]any{}
		config["spec"] = spec
	}
	valuesContent, _ := spec["valuesContent"].(string)
	values := map[string]any{}
	if strings.TrimSpace(valuesContent) != "" {
		if err := yaml.Unmarshal([]byte(valuesContent), &values); err != nil {
			return fmt.Errorf("decode existing Traefik valuesContent: %w", err)
		}
	}
	serviceValues, _ := values["service"].(map[string]any)
	if serviceValues == nil {
		serviceValues = map[string]any{}
		values["service"] = serviceValues
	}
	serviceValues["type"] = serviceType
	updatedValues, err := yaml.Marshal(values)
	if err != nil {
		return fmt.Errorf("encode Traefik valuesContent: %w", err)
	}
	spec["valuesContent"] = string(updatedValues)
	data, err := json.Marshal(config)
	if err != nil {
		return err
	}
	return c.gatewayMigrationUpsertHelmConfig(ctx, data)
}

func (c *Client) GatewayMigrationRestoreTraefikHelmChartConfig(ctx context.Context, data json.RawMessage, existed bool) error {
	if !existed {
		return c.DeleteObject(ctx, "kube-system", "HelmChartConfig", "traefik")
	}
	var config map[string]any
	if err := json.Unmarshal(data, &config); err != nil {
		return fmt.Errorf("decode saved Traefik HelmChartConfig: %w", err)
	}
	return c.gatewayMigrationUpsertHelmConfig(ctx, data)
}

func (c *Client) gatewayMigrationUpsertHelmConfig(ctx context.Context, data []byte) error {
	var object map[string]any
	if err := json.Unmarshal(data, &object); err != nil {
		return fmt.Errorf("decode Traefik HelmChartConfig: %w", err)
	}
	config := &unstructured.Unstructured{Object: object}
	resource := c.dyn.Resource(gvrByKind["HelmChartConfig"]).Namespace("kube-system")
	existing, err := resource.Get(ctx, "traefik", metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		if _, err := resource.Create(ctx, config, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create Traefik HelmChartConfig: %w", err)
		}
		return nil
	}
	if err != nil {
		return err
	}
	config.SetResourceVersion(existing.GetResourceVersion())
	if _, err := resource.Update(ctx, config, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update Traefik HelmChartConfig: %w", err)
	}
	return nil
}

func (c *Client) GatewayMigrationWaitTraefikServiceType(ctx context.Context, want string, poll time.Duration) error {
	if c.cs == nil {
		return fmt.Errorf("kubernetes client is unavailable")
	}
	if poll <= 0 {
		poll = time.Second
	}
	for {
		svc, err := c.cs.CoreV1().Services("kube-system").Get(ctx, "traefik", metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get Traefik Service while waiting for type %s: %w", want, err)
		}
		if string(svc.Spec.Type) == want {
			active := want == "LoadBalancer"
			ready, err := c.GatewayMigrationServiceLBReady(ctx, "kube-system", "traefik", active)
			if err != nil {
				return err
			}
			if ready {
				return nil
			}
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("wait for Traefik Service type %s: %w", want, ctx.Err())
		case <-timer.C:
		}
	}
}

func (c *Client) GatewayMigrationServiceLBReady(ctx context.Context, namespace, service string, wantActive bool) (bool, error) {
	if c.cs == nil {
		return false, fmt.Errorf("kubernetes client is unavailable")
	}
	pods, err := c.cs.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: "svccontroller.k3s.cattle.io/svcname=" + service,
	})
	if err != nil {
		return false, fmt.Errorf("list ServiceLB pods for %s/%s: %w", namespace, service, err)
	}
	if !wantActive {
		return len(pods.Items) == 0, nil
	}
	if len(pods.Items) == 0 {
		return false, nil
	}
	for _, pod := range pods.Items {
		ready := false
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
				ready = true
				break
			}
		}
		if !ready {
			return false, nil
		}
	}
	return true, nil
}

func (c *Client) GatewayMigrationService(ctx context.Context, namespace, name string) (serviceType, clusterIP, externalIP string, err error) {
	if c.cs == nil {
		return "", "", "", fmt.Errorf("kubernetes client is unavailable")
	}
	svc, err := c.cs.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return "", "", "", fmt.Errorf("get Service %s/%s: %w", namespace, name, err)
	}
	if len(svc.Status.LoadBalancer.Ingress) != 0 {
		externalIP = svc.Status.LoadBalancer.Ingress[0].IP
	}
	return string(svc.Spec.Type), svc.Spec.ClusterIP, externalIP, nil
}

func (c *Client) GatewayMigrationWaitGatewayClass(ctx context.Context, name string, poll time.Duration) error {
	if poll <= 0 {
		poll = time.Second
	}
	for {
		class, err := c.dyn.Resource(gvrByKind["GatewayClass"]).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get GatewayClass %s: %w", name, err)
		}
		conditions, _, _ := unstructured.NestedSlice(class.Object, "status", "conditions")
		ready, failure := migrationConditions(conditions, []string{"Accepted"})
		if failure != "" {
			return fmt.Errorf("GatewayClass %s %s", name, failure)
		}
		if ready {
			return nil
		}
		if err := waitMigrationPoll(ctx, poll, "GatewayClass "+name); err != nil {
			return err
		}
	}
}

func (c *Client) GatewayMigrationWaitGateway(ctx context.Context, namespace, name string, poll time.Duration) error {
	if poll <= 0 {
		poll = time.Second
	}
	for {
		gateway, err := c.dyn.Resource(gvrByKind["Gateway"]).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("get Gateway %s/%s: %w", namespace, name, err)
		}
		listeners, _, err := unstructured.NestedSlice(gateway.Object, "status", "listeners")
		if err != nil {
			return fmt.Errorf("read Gateway %s/%s status: %w", namespace, name, err)
		}
		allReady := len(listeners) != 0
		for _, raw := range listeners {
			listener, ok := raw.(map[string]any)
			if !ok {
				allReady = false
				continue
			}
			conditions, _, _ := unstructured.NestedSlice(listener, "conditions")
			ready, failure := migrationConditions(conditions, []string{"Accepted", "Programmed"})
			if failure != "" {
				return fmt.Errorf("gateway %s/%s %s", namespace, name, failure)
			}
			allReady = allReady && ready
		}
		if allReady {
			return nil
		}
		if err := waitMigrationPoll(ctx, poll, "Gateway "+namespace+"/"+name); err != nil {
			return err
		}
	}
}

func migrationConditions(conditions []any, required []string) (bool, string) {
	found := make(map[string]string, len(required))
	for _, raw := range conditions {
		condition, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := condition["type"].(string)
		status, _ := condition["status"].(string)
		if _, ok := found[kind]; !ok {
			found[kind] = status
		}
		if status == "False" {
			reason, _ := condition["reason"].(string)
			message, _ := condition["message"].(string)
			return false, fmt.Sprintf("%s=False (%s): %s", kind, reason, message)
		}
	}
	for _, kind := range required {
		if found[kind] != "True" {
			return false, ""
		}
	}
	return true, ""
}

func waitMigrationPoll(ctx context.Context, poll time.Duration, resource string) error {
	timer := time.NewTimer(poll)
	select {
	case <-ctx.Done():
		timer.Stop()
		return fmt.Errorf("wait for %s: %w", resource, ctx.Err())
	case <-timer.C:
		return nil
	}
}

func (c *Client) GatewayMigrationWaitServiceLB(ctx context.Context, namespace, service string, wantActive bool, poll time.Duration) error {
	if poll <= 0 {
		poll = time.Second
	}
	for {
		ready, err := c.GatewayMigrationServiceLBReady(ctx, namespace, service, wantActive)
		if err != nil {
			return err
		}
		if ready {
			return nil
		}
		timer := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return fmt.Errorf("wait for ServiceLB pods of %s/%s active=%t: %w", namespace, service, wantActive, ctx.Err())
		case <-timer.C:
		}
	}
}

func (c *Client) GatewayMigrationSetLuncurProvider(ctx context.Context, provider string) error {
	if provider != "traefik" && provider != "seimbang" {
		return fmt.Errorf("gateway provider must be traefik or seimbang")
	}
	deployment, err := c.GatewayMigrationDeployment(ctx)
	if err != nil {
		return err
	}
	containers, _, err := unstructured.NestedSlice(deployment.Object, "spec", "template", "spec", "containers")
	if err != nil {
		return fmt.Errorf("read Luncur Deployment containers: %w", err)
	}
	found := false
	for _, raw := range containers {
		container, ok := raw.(map[string]any)
		if !ok || container["name"] != "luncur" {
			continue
		}
		args, _, err := unstructured.NestedStringSlice(container, "args")
		if err != nil {
			return err
		}
		for i := 0; i < len(args); i++ {
			if args[i] == "--gateway-provider" && i+1 < len(args) {
				args[i+1] = provider
				found = true
				i++
			} else if strings.HasPrefix(args[i], "--gateway-provider=") {
				args[i] = "--gateway-provider=" + provider
				found = true
			}
		}
		if !found {
			args = append(args, "--gateway-provider", provider)
			found = true
		}
		argsObject := make([]any, len(args))
		for i, arg := range args {
			argsObject[i] = arg
		}
		container["args"] = argsObject
		break
	}
	if !found {
		return fmt.Errorf("luncur container is missing from Deployment")
	}
	if err := unstructured.SetNestedSlice(deployment.Object, containers, "spec", "template", "spec", "containers"); err != nil {
		return fmt.Errorf("set Luncur Deployment containers: %w", err)
	}
	if _, err := c.dyn.Resource(gvrByKind["Deployment"]).Namespace("luncur-system").Update(ctx, deployment, metav1.UpdateOptions{}); err != nil {
		return fmt.Errorf("update Luncur gateway provider: %w", err)
	}
	return nil
}

func (c *Client) GatewayMigrationWaitDeployment(ctx context.Context, namespace, name string, poll time.Duration) error {
	if poll <= 0 {
		poll = time.Second
	}
	var lastDeployment *unstructured.Unstructured
	for {
		deployment, err := c.dyn.Resource(gvrByKind["Deployment"]).Namespace(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return fmt.Errorf("get Deployment %s/%s while waiting for rollout: %w", namespace, name, err)
		}
		if err == nil {
			lastDeployment = deployment
			desired, found, nestedErr := unstructured.NestedInt64(deployment.Object, "spec", "replicas")
			if nestedErr != nil {
				return fmt.Errorf("read Deployment %s/%s desired replicas: %w", namespace, name, nestedErr)
			}
			if !found {
				desired = 1
			}
			observed, _, _ := unstructured.NestedInt64(deployment.Object, "status", "observedGeneration")
			updated, _, _ := unstructured.NestedInt64(deployment.Object, "status", "updatedReplicas")
			ready, _, _ := unstructured.NestedInt64(deployment.Object, "status", "readyReplicas")
			available, _, _ := unstructured.NestedInt64(deployment.Object, "status", "availableReplicas")
			if observed >= deployment.GetGeneration() && updated >= desired && ready >= desired && available >= desired {
				return nil
			}
		}
		if err := waitMigrationPoll(ctx, poll, "Deployment rollout "+namespace+"/"+name); err != nil {
			return fmt.Errorf("%w (%s)", err, gatewayMigrationDeploymentProgress(lastDeployment))
		}
	}
}

func gatewayMigrationDeploymentProgress(deployment *unstructured.Unstructured) string {
	if deployment == nil {
		return "Deployment has not appeared"
	}
	desired, found, _ := unstructured.NestedInt64(deployment.Object, "spec", "replicas")
	if !found {
		desired = 1
	}
	observed, _, _ := unstructured.NestedInt64(deployment.Object, "status", "observedGeneration")
	updated, _, _ := unstructured.NestedInt64(deployment.Object, "status", "updatedReplicas")
	ready, _, _ := unstructured.NestedInt64(deployment.Object, "status", "readyReplicas")
	available, _, _ := unstructured.NestedInt64(deployment.Object, "status", "availableReplicas")
	conditions, _, _ := unstructured.NestedSlice(deployment.Object, "status", "conditions")
	var summaries []string
	for _, raw := range conditions {
		condition, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		kind, _ := condition["type"].(string)
		status, _ := condition["status"].(string)
		reason, _ := condition["reason"].(string)
		if kind != "" {
			summaries = append(summaries, fmt.Sprintf("%s=%s(%s)", kind, status, reason))
		}
	}
	return fmt.Sprintf("Deployment generation %d/%d; replicas updated=%d ready=%d available=%d desired=%d; conditions=%s",
		observed, deployment.GetGeneration(), updated, ready, available, desired, strings.Join(summaries, ","))
}

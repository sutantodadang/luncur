// Package native implements the database-free, declarative Luncur operator.
// Kubernetes is the source of truth; no server/store dependencies are used.
package native

import (
	"fmt"
	"path"
	"strings"

	"github.com/sutantodadang/luncur/internal/cronspec"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	Group      = "luncur.dev"
	Version    = "v1alpha1"
	Kind       = "Application"
	APIVersion = Group + "/" + Version
	manager    = "luncur-native"
	// GPUResource, GPURuntimeClass and GPUNodeLabel match the legacy NVIDIA workload contract.
	GPUResource     = "nvidia.com/gpu"
	GPURuntimeClass = "nvidia"
	GPUNodeLabel    = "luncur.dev/gpu"
	MaxGPUCount     = 64
	uidLabel        = Group + "/application-uid"
	managedLabel    = "app.kubernetes.io/managed-by"
)

var (
	ApplicationGVR = schema.GroupVersionResource{Group: Group, Version: Version, Resource: "applications"}
	ReleaseGVR     = schema.GroupVersionResource{Group: Group, Version: Version, Resource: "releases"}
	deploymentGVR  = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	serviceGVR     = schema.GroupVersionResource{Version: "v1", Resource: "services"}
	hpaGVR         = schema.GroupVersionResource{Group: "autoscaling", Version: "v2", Resource: "horizontalpodautoscalers"}
	pdbGVR         = schema.GroupVersionResource{Group: "policy", Version: "v1", Resource: "poddisruptionbudgets"}
	cronGVR        = schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "cronjobs"}
	routeGVR       = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
)

type Scaling struct {
	MinReplicas int32 `json:"minReplicas"`
	MaxReplicas int32 `json:"maxReplicas"`
	TargetCPU   int32 `json:"targetCPU"`
}

type Route struct {
	GatewayName      string   `json:"gatewayName"`
	GatewayNamespace string   `json:"gatewayNamespace,omitempty"`
	Hostnames        []string `json:"hostnames"`
}

type Resources struct {
	Requests map[string]string `json:"requests,omitempty"`
	Limits   map[string]string `json:"limits,omitempty"`
}

// VolumeMount references an independently provisioned PVC. The controller
// never creates, adopts, resizes or deletes the claim.
type VolumeMount struct {
	Name      string `json:"name"`
	ClaimName string `json:"claimName"`
	MountPath string `json:"mountPath"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

type CronSpec struct {
	Schedule                string `json:"schedule"`
	TimeZone                string `json:"timeZone,omitempty"`
	Suspended               bool   `json:"suspended,omitempty"`
	StartingDeadlineSeconds int64  `json:"startingDeadlineSeconds,omitempty"`
}

type RolloutSpec struct {
	Strategy        string `json:"strategy,omitempty"`
	Steps           []int  `json:"steps,omitempty"`
	IntervalSeconds int32  `json:"intervalSeconds,omitempty"`
	KeepSeconds     int32  `json:"keepSeconds,omitempty"`
	Decision        string `json:"decision,omitempty"`
}

type Spec struct {
	Image            string        `json:"image,omitempty"`
	ReleaseRef       *ReleaseRef   `json:"releaseRef,omitempty"`
	Kind             string        `json:"kind,omitempty"`
	Cron             *CronSpec     `json:"cron,omitempty"`
	Port             int32         `json:"port,omitempty"`
	ServicePort      int32         `json:"servicePort,omitempty"`
	HealthPath       string        `json:"healthPath,omitempty"`
	PreStopSleep     int32         `json:"preStopSleepSeconds,omitempty"`
	DeployStamp      string        `json:"deployStamp,omitempty"`
	SecurityProfile  string        `json:"securityProfile,omitempty"`
	Rollout          *RolloutSpec  `json:"rollout,omitempty"`
	GPUCount         int32         `json:"gpuCount,omitempty"`
	Spread           bool          `json:"spread,omitempty"`
	Replicas         *int32        `json:"replicas,omitempty"`
	Resources        Resources     `json:"resources,omitempty"`
	Scaling          *Scaling      `json:"scaling,omitempty"`
	Route            *Route        `json:"route,omitempty"`
	ConfigMapRefs    []string      `json:"configMapRefs,omitempty"`
	SecretRefs       []string      `json:"secretRefs,omitempty"`
	ImagePullSecrets []string      `json:"imagePullSecrets,omitempty"`
	VolumeMounts     []VolumeMount `json:"volumeMounts,omitempty"`
}

func (s Spec) servicePort() int32 {
	if s.ServicePort != 0 {
		return s.ServicePort
	}
	return s.Port
}

func (s Spec) replicas() int64 {
	if s.Replicas == nil {
		return 1
	}
	return int64(*s.Replicas)
}

func decodeSpec(app *unstructured.Unstructured, routes bool) (Spec, error) {
	var s Spec
	data, found, err := unstructured.NestedMap(app.Object, "spec")
	if err != nil || !found {
		return s, fmt.Errorf("spec is required")
	}
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(data, &s); err != nil {
		return s, fmt.Errorf("invalid application spec: %w", err)
	}
	if len(validation.IsDNS1035Label(app.GetName())) != 0 || len(app.GetName()) > 55 {
		return s, fmt.Errorf("application name must be a DNS label starting with a letter and at most 55 characters")
	}
	if app.GetUID() == "" || app.GetNamespace() == "" {
		return s, fmt.Errorf("application must be persisted in a namespace")
	}
	_, hasImage := data["image"]
	return validateSpec(s, app.GetName(), hasImage, routes)
}

// validateSpec is shared by declarative Applications and explicit manual Jobs.
func validateSpec(s Spec, name string, hasImage, routes bool) (Spec, error) {
	if s.Kind == "" {
		s.Kind = "web"
	}
	if s.Kind != "web" && s.Kind != "worker" && s.Kind != "cron" {
		return s, fmt.Errorf("kind must be web, worker or cron")
	}
	if s.Kind == "cron" {
		if len(name) > 45 || s.Cron == nil || s.replicas() != 1 || s.Scaling != nil || len(s.VolumeMounts) > 0 || s.Spread {
			return s, fmt.Errorf("cron requires schedule, name <=45 characters, and no replica scaling, spread or PVC mounts")
		}
		if len(s.Cron.Schedule) > 128 || cronspec.ValidSpec(s.Cron.Schedule) != nil {
			return s, fmt.Errorf("invalid standard five-field cron schedule")
		}
		if s.Cron.StartingDeadlineSeconds != 0 && (s.Cron.StartingDeadlineSeconds < 10 || s.Cron.StartingDeadlineSeconds > 86400) {
			return s, fmt.Errorf("cron starting deadline must be 10–86400 seconds")
		}
		if s.Cron.TimeZone != "" && (len(s.Cron.TimeZone) > 64 || strings.ContainsAny(s.Cron.TimeZone, " \t\r\n") || s.Cron.TimeZone == "Local") {
			return s, fmt.Errorf("invalid cron time zone")
		}
	} else if s.Cron != nil {
		return s, fmt.Errorf("cron configuration requires kind cron")
	}
	// A release is an immutable, UID-pinned reference in the same namespace.
	// Direct images remain supported for existing Applications.
	if hasImage == (s.ReleaseRef != nil) {
		return s, fmt.Errorf("exactly one of image or releaseRef is required")
	}
	if hasImage && (strings.TrimSpace(s.Image) == "" || len(s.Image) > 512 || strings.ContainsAny(s.Image, " \t\n\r")) {
		return s, fmt.Errorf("a valid container image is required")
	}
	if s.ReleaseRef != nil && !s.ReleaseRef.valid() {
		return s, fmt.Errorf("releaseRef requires a valid name and UID")
	}
	if s.DeployStamp != "" && (len(s.DeployStamp) > 128 || strings.ContainsAny(s.DeployStamp, " \t\r\n")) {
		return s, fmt.Errorf("deployStamp must be a non-whitespace token up to 128 characters")
	}
	if s.SecurityProfile != "" && s.SecurityProfile != "restricted" && s.SecurityProfile != "baseline" {
		return s, fmt.Errorf("securityProfile must be restricted or baseline")
	}
	if s.Kind == "web" && (s.Port < 1 || s.Port > 65535) {
		return s, fmt.Errorf("web applications require port 1–65535")
	}
	if s.ServicePort < 0 || s.ServicePort > 65535 {
		return s, fmt.Errorf("invalid service port")
	}
	if s.HealthPath != "" && (len(s.HealthPath) > 256 || !strings.HasPrefix(s.HealthPath, "/") || strings.ContainsAny(s.HealthPath, " \t\r\n")) {
		return s, fmt.Errorf("healthPath must be an absolute HTTP path up to 256 characters")
	}
	if s.PreStopSleep < 0 || s.PreStopSleep > 25 {
		return s, fmt.Errorf("preStopSleepSeconds must be between 0 and 25")
	}
	if s.Kind != "web" && (s.Port != 0 || s.Route != nil || s.ServicePort != 0 || s.HealthPath != "" || s.PreStopSleep != 0 || s.Rollout != nil) {
		return s, fmt.Errorf("non-web applications cannot specify web-only fields")
	}
	if r := s.Rollout; r != nil {
		if r.Strategy != "canary" && r.Strategy != "bluegreen" {
			return s, fmt.Errorf("rollout strategy must be canary or bluegreen")
		}
		if len(r.Steps) == 0 || len(r.Steps) > 10 {
			return s, fmt.Errorf("rollout needs 1-10 steps")
		}
		last := 0
		for _, step := range r.Steps {
			if step <= last || step > 100 {
				return s, fmt.Errorf("rollout steps must be increasing values in 1..100")
			}
			last = step
		}
		if r.IntervalSeconds < 0 || r.IntervalSeconds > 86400 || r.KeepSeconds < 0 || r.KeepSeconds > 86400 {
			return s, fmt.Errorf("rollout durations are out of range")
		}
		if r.Decision != "" && r.Decision != "promote" && r.Decision != "abort" {
			return s, fmt.Errorf("rollout decision must be promote or abort")
		}
		if s.Kind == "web" && s.Route == nil && len(r.Steps) > 1 {
			return s, fmt.Errorf("multi-step rollout requires a route")
		}
	}
	if s.GPUCount < 0 || s.GPUCount > MaxGPUCount {
		return s, fmt.Errorf("gpuCount must be between 0 and %d", MaxGPUCount)
	}
	if s.replicas() < 0 || s.replicas() > 1000 {
		return s, fmt.Errorf("replicas must be between 0 and 1000")
	}
	if s.Resources.Requests == nil {
		s.Resources.Requests = map[string]string{}
	}
	if s.Resources.Requests["cpu"] == "" {
		s.Resources.Requests["cpu"] = "100m"
	}
	if s.Resources.Requests["memory"] == "" {
		s.Resources.Requests["memory"] = "128Mi"
	}
	for _, values := range []map[string]string{s.Resources.Requests, s.Resources.Limits} {
		for k, v := range values {
			if k != "cpu" && k != "memory" {
				return s, fmt.Errorf("only cpu and memory resource quantities are supported")
			}
			q, err := resource.ParseQuantity(v)
			if err != nil || q.Sign() <= 0 {
				return s, fmt.Errorf("invalid %s resource quantity", k)
			}
			values[k] = q.String()
		}
	}
	for k, v := range s.Resources.Limits {
		limit, _ := resource.ParseQuantity(v)
		request, _ := resource.ParseQuantity(s.Resources.Requests[k])
		if limit.Cmp(request) < 0 {
			return s, fmt.Errorf("%s limit cannot be below request", k)
		}
	}
	if sc := s.Scaling; sc != nil && (sc.MinReplicas < 1 || sc.MaxReplicas < sc.MinReplicas || sc.MaxReplicas > 1000 || sc.TargetCPU < 1 || sc.TargetCPU > 100) {
		return s, fmt.Errorf("invalid scaling bounds or CPU target")
	}
	for _, refs := range [][]string{s.ConfigMapRefs, s.SecretRefs, s.ImagePullSecrets} {
		if len(refs) > 32 {
			return s, fmt.Errorf("at most 32 references of each kind are supported")
		}
		for _, name := range refs {
			if len(validation.IsDNS1123Subdomain(name)) != 0 {
				return s, fmt.Errorf("invalid configuration reference")
			}
		}
	}
	if err := ValidateVolumeMounts(s.VolumeMounts, s.replicas(), s.Scaling != nil); err != nil {
		return s, err
	}
	if r := s.Route; r != nil {
		if !routes {
			return s, fmt.Errorf("routing is disabled; enable Gateway API support on the operator")
		}
		if len(validation.IsDNS1123Subdomain(r.GatewayName)) != 0 || (r.GatewayNamespace != "" && len(validation.IsDNS1123Label(r.GatewayNamespace)) != 0) || len(r.Hostnames) == 0 || len(r.Hostnames) > 16 {
			return s, fmt.Errorf("route needs a valid Gateway reference and 1–16 hostnames")
		}
		for _, host := range r.Hostnames {
			if len(validation.IsDNS1123Subdomain(host)) != 0 {
				return s, fmt.Errorf("invalid route hostname")
			}
		}
	}
	return s, nil
}

// ValidateVolumeMounts deliberately does not infer or promise a PVC's access
// mode. Writable claims use one replica and Recreate. Read-only volumes may
// scale only if the independently provisioned storage supports it.
func ValidateVolumeMounts(mounts []VolumeMount, replicas int64, autoscaling bool) error {
	if len(mounts) > 16 {
		return fmt.Errorf("at most 16 existing PVC mounts are supported")
	}
	names, claims, paths := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, m := range mounts {
		if len(validation.IsDNS1123Label(m.Name)) != 0 || len(validation.IsDNS1123Subdomain(m.ClaimName)) != 0 || names[m.Name] || claims[m.ClaimName] || paths[m.MountPath] {
			return fmt.Errorf("PVC mounts require unique valid names, claims and paths")
		}
		if len(m.MountPath) > 256 || !strings.HasPrefix(m.MountPath, "/") || path.Clean(m.MountPath) != m.MountPath || m.MountPath == "/" || strings.ContainsAny(m.MountPath, " \t\r\n") {
			return fmt.Errorf("PVC mount path must be a canonical absolute non-root path")
		}
		for _, reserved := range []string{"/proc", "/sys", "/dev", "/var/run/secrets", "/run/secrets"} {
			if m.MountPath == reserved || strings.HasPrefix(m.MountPath, reserved+"/") {
				return fmt.Errorf("reserved PVC mount path")
			}
		}
		for other := range paths {
			if strings.HasPrefix(m.MountPath, other+"/") || strings.HasPrefix(other, m.MountPath+"/") {
				return fmt.Errorf("overlapping PVC mount paths")
			}
		}
		if !m.ReadOnly && (autoscaling || replicas > 1) {
			return fmt.Errorf("writable PVC mounts require at most one replica and no autoscaling")
		}
		names[m.Name], claims[m.ClaimName], paths[m.MountPath] = true, true, true
	}
	return nil
}

// Every child has an immutable UID selector and controller reference. Names
// never overlap existing Luncur objects unless they intentionally use our
// prefix, in which case the reconciler refuses to adopt them.
func childName(app *unstructured.Unstructured) string { return "native-" + app.GetName() }

func child(app *unstructured.Unstructured, apiVersion, kind string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": apiVersion, "kind": kind,
		"metadata": map[string]any{"name": childName(app), "namespace": app.GetNamespace(),
			"labels":          map[string]any{managedLabel: manager, uidLabel: string(app.GetUID())},
			"ownerReferences": []any{map[string]any{"apiVersion": APIVersion, "kind": Kind, "name": app.GetName(), "uid": string(app.GetUID()), "controller": true}},
		}, "spec": spec,
	}}
}

func ownedBy(obj, app *unstructured.Unstructured) bool {
	ref := metav1.GetControllerOf(obj)
	return ref != nil && ref.APIVersion == APIVersion && ref.Kind == Kind && ref.Name == app.GetName() && ref.UID == app.GetUID()
}

func labels(app *unstructured.Unstructured) map[string]any {
	return map[string]any{uidLabel: string(app.GetUID()), managedLabel: manager, "app.kubernetes.io/name": app.GetName()}
}

func stringsMap(m map[string]string) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func renderPodSpec(s Spec, workloadLabels map[string]any) map[string]any {
	res := map[string]any{"requests": stringsMap(s.Resources.Requests)}
	if len(s.Resources.Limits) > 0 {
		res["limits"] = stringsMap(s.Resources.Limits)
	}
	if s.GPUCount > 0 {
		res["requests"].(map[string]any)[GPUResource] = fmt.Sprint(s.GPUCount)
		if res["limits"] == nil {
			res["limits"] = map[string]any{}
		}
		res["limits"].(map[string]any)[GPUResource] = fmt.Sprint(s.GPUCount)
	}
	containerSecurity := map[string]any{"allowPrivilegeEscalation": false, "runAsNonRoot": true, "capabilities": map[string]any{"drop": []any{"ALL"}}}
	podSecurity := map[string]any{"runAsNonRoot": true, "seccompProfile": map[string]any{"type": "RuntimeDefault"}}
	if s.SecurityProfile == "baseline" {
		containerSecurity = map[string]any{"allowPrivilegeEscalation": false, "capabilities": map[string]any{"drop": []any{"NET_RAW"}}}
		podSecurity = map[string]any{"seccompProfile": map[string]any{"type": "RuntimeDefault"}}
	}
	container := map[string]any{"name": "app", "image": s.Image, "resources": res, "securityContext": containerSecurity}
	if s.Kind == "web" {
		container["ports"] = []any{map[string]any{"name": "http", "containerPort": int64(s.Port)}}
		container["readinessProbe"] = map[string]any{"tcpSocket": map[string]any{"port": "http"}, "periodSeconds": int64(5), "failureThreshold": int64(3)}
		if s.HealthPath != "" {
			probe := func(period, failures, delay int64) map[string]any {
				return map[string]any{"httpGet": map[string]any{"port": "http", "path": s.HealthPath}, "periodSeconds": period, "failureThreshold": failures, "initialDelaySeconds": delay}
			}
			container["readinessProbe"] = probe(5, 3, 0)
			container["livenessProbe"] = probe(20, 3, 15)
			container["startupProbe"] = probe(2, 30, 0)
		}
		if s.PreStopSleep > 0 {
			container["lifecycle"] = map[string]any{"preStop": map[string]any{"sleep": map[string]any{"seconds": int64(s.PreStopSleep)}}}
		}
	}
	var env []any
	for _, name := range s.ConfigMapRefs {
		env = append(env, map[string]any{"configMapRef": map[string]any{"name": name}})
	}
	for _, name := range s.SecretRefs {
		env = append(env, map[string]any{"secretRef": map[string]any{"name": name}})
	}
	if len(env) > 0 {
		container["envFrom"] = env
	}
	pod := map[string]any{"automountServiceAccountToken": false, "securityContext": podSecurity, "containers": []any{container}}
	if s.GPUCount > 0 {
		pod["runtimeClassName"] = GPURuntimeClass
		pod["nodeSelector"] = map[string]any{GPUNodeLabel: "true"}
	}
	if len(s.VolumeMounts) > 0 {
		var volumes, mounts []any
		for _, m := range s.VolumeMounts {
			volumes = append(volumes, map[string]any{"name": m.Name, "persistentVolumeClaim": map[string]any{"claimName": m.ClaimName, "readOnly": m.ReadOnly}})
			mounts = append(mounts, map[string]any{"name": m.Name, "mountPath": m.MountPath, "readOnly": m.ReadOnly})
		}
		pod["volumes"] = volumes
		container["volumeMounts"] = mounts
	}
	if s.Spread {
		var constraints []any
		for _, key := range []string{"kubernetes.io/hostname", "topology.kubernetes.io/zone"} {
			constraints = append(constraints, map[string]any{"maxSkew": int64(1), "topologyKey": key, "whenUnsatisfiable": "ScheduleAnyway", "labelSelector": map[string]any{"matchLabels": workloadLabels}})
		}
		pod["topologySpreadConstraints"] = constraints
	}
	if len(s.ImagePullSecrets) > 0 {
		refs := []any{}
		for _, name := range s.ImagePullSecrets {
			refs = append(refs, map[string]any{"name": name})
		}
		pod["imagePullSecrets"] = refs
	}
	return pod
}

func renderDeployment(app *unstructured.Unstructured, s Spec) *unstructured.Unstructured {
	pod := renderPodSpec(s, labels(app))
	templateMeta := map[string]any{"labels": labels(app)}
	if s.DeployStamp != "" {
		templateMeta["annotations"] = map[string]any{"luncur.dev/deploy": s.DeployStamp}
	}
	spec := map[string]any{"selector": map[string]any{"matchLabels": labels(app)}, "template": map[string]any{"metadata": templateMeta, "spec": pod}, "revisionHistoryLimit": int64(5), "progressDeadlineSeconds": int64(600), "strategy": map[string]any{"type": "RollingUpdate", "rollingUpdate": map[string]any{"maxUnavailable": int64(0), "maxSurge": int64(1)}}}
	if len(s.VolumeMounts) > 0 {
		spec["strategy"] = map[string]any{"type": "Recreate"}
	}
	if s.Scaling == nil {
		spec["replicas"] = s.replicas()
	}
	return child(app, "apps/v1", "Deployment", spec)
}

func renderService(app *unstructured.Unstructured, s Spec) *unstructured.Unstructured {
	return child(app, "v1", "Service", map[string]any{"type": "ClusterIP", "selector": labels(app), "ports": []any{map[string]any{"name": "http", "port": int64(s.servicePort()), "targetPort": "http", "protocol": "TCP"}}})
}

// Match legacy disruption protection without blocking single-replica drains.
func disruptionBudgetRequired(s Spec) bool {
	if s.Kind == "cron" {
		return false
	}
	floor := s.replicas()
	if s.Scaling != nil {
		floor = int64(s.Scaling.MinReplicas)
	}
	return floor >= 2
}

func renderPDB(app *unstructured.Unstructured) *unstructured.Unstructured {
	return child(app, "policy/v1", "PodDisruptionBudget", map[string]any{
		"maxUnavailable": int64(1),
		"selector":       map[string]any{"matchLabels": labels(app)},
	})
}

func renderHPA(app *unstructured.Unstructured, s Spec) *unstructured.Unstructured {
	sc := s.Scaling
	return child(app, "autoscaling/v2", "HorizontalPodAutoscaler", map[string]any{"scaleTargetRef": map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "name": childName(app)}, "minReplicas": int64(sc.MinReplicas), "maxReplicas": int64(sc.MaxReplicas), "metrics": []any{map[string]any{"type": "Resource", "resource": map[string]any{"name": "cpu", "target": map[string]any{"type": "Utilization", "averageUtilization": int64(sc.TargetCPU)}}}}})
}

func renderRoute(app *unstructured.Unstructured, s Spec) *unstructured.Unstructured {
	parent := map[string]any{"name": s.Route.GatewayName, "group": "gateway.networking.k8s.io", "kind": "Gateway"}
	if s.Route.GatewayNamespace != "" {
		parent["namespace"] = s.Route.GatewayNamespace
	}
	hosts := []any{}
	for _, host := range s.Route.Hostnames {
		hosts = append(hosts, host)
	}
	return child(app, "gateway.networking.k8s.io/v1", "HTTPRoute", map[string]any{"parentRefs": []any{parent}, "hostnames": hosts, "rules": []any{map[string]any{"backendRefs": []any{map[string]any{"name": childName(app), "port": int64(s.servicePort()), "weight": int64(1)}}}}})
}

// CronJob is reconciled once per desired change; Kubernetes owns scheduling,
// execution, Job status and bounded history. No per-schedule timer is needed.
func renderCronJob(app *unstructured.Unstructured, s Spec) *unstructured.Unstructured {
	dep := renderDeployment(app, s)
	tmpl, _, _ := unstructured.NestedMap(dep.Object, "spec", "template")
	pod := tmpl["spec"].(map[string]any)
	pod["restartPolicy"] = "OnFailure"
	deadline := s.Cron.StartingDeadlineSeconds
	if deadline == 0 {
		deadline = 60
	}
	spec := map[string]any{
		"schedule": s.Cron.Schedule, "suspend": s.Cron.Suspended, "concurrencyPolicy": "Forbid",
		"startingDeadlineSeconds": deadline, "successfulJobsHistoryLimit": int64(3), "failedJobsHistoryLimit": int64(3),
		"jobTemplate": map[string]any{"metadata": map[string]any{"labels": labels(app)}, "spec": map[string]any{"backoffLimit": int64(2), "template": tmpl}},
	}
	if s.Cron.TimeZone != "" {
		spec["timeZone"] = s.Cron.TimeZone
	}
	return child(app, "batch/v1", "CronJob", spec)
}

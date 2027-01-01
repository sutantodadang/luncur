// Package nativemigration plans and stages explicit legacy workload migrations.
// It never reads SQLite, changes legacy resources, or transfers data by itself.
package nativemigration

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/sutantodadang/luncur/internal/cronspec"
	"github.com/sutantodadang/luncur/internal/native"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv2 "k8s.io/api/autoscaling/v2"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	annotationPlan   = "luncur.dev/migration-plan"
	annotationSource = "luncur.dev/migration-source"
	migrationManager = "luncur-native-migration"
)

type Request struct {
	SourceNamespace string `json:"sourceNamespace"`
	TargetNamespace string `json:"targetNamespace"`
	Name            string `json:"name"`
	// Image is an independently verified digest pin of the same repository.
	Image           string `json:"verifiedImage,omitempty"`
	ReleaseName     string `json:"releaseName,omitempty"`
	RestoredVolumes bool   `json:"restoredVolumes,omitempty"`
	WorkloadKind    string `json:"workloadKind,omitempty"`
}

type Reference struct {
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	SourceVersion string `json:"sourceVersion"`
	TargetVersion string `json:"targetVersion"`
}

type VolumeClaim struct {
	Name           string `json:"name"`
	SourceIdentity string `json:"sourceIdentity"`
	TargetIdentity string `json:"targetIdentity"`
	SourcePV       string `json:"sourcePV"`
	TargetPV       string `json:"targetPV"`
	SourceCapacity string `json:"sourceCapacity"`
	TargetCapacity string `json:"targetCapacity"`
}

type Plan struct {
	Version              int           `json:"version"`
	Request              Request       `json:"request"`
	SourceUID            string        `json:"sourceUID"`
	SourceNamespaceUID   string        `json:"sourceNamespaceUID"`
	TargetNamespaceUID   string        `json:"targetNamespaceUID"`
	SourceGeneration     int64         `json:"sourceGeneration"`
	SourceServiceVersion string        `json:"sourceServiceVersion,omitempty"`
	SourcePDBVersion     string        `json:"sourcePDBVersion,omitempty"`
	SourceHPAVersion     string        `json:"sourceHPAVersion,omitempty"`
	SourceImage          string        `json:"sourceImage"`
	Desired              native.Spec   `json:"desiredAfterManualCutover"`
	References           []Reference   `json:"references,omitempty"`
	VolumeClaims         []VolumeClaim `json:"volumeClaims,omitempty"`
	Blockers             []string      `json:"blockers"`
	Warnings             []string      `json:"warnings"`
	ID                   string        `json:"planID"`
}

func (r Request) validateNamespaces() error {
	for _, ns := range []string{r.SourceNamespace, r.TargetNamespace} {
		if len(validation.IsDNS1123Label(ns)) != 0 || ns == "default" || strings.HasPrefix(ns, "kube-") || ns == "luncur-native-system" || ns == "luncur-system" {
			return fmt.Errorf("explicit non-system source and target namespaces required")
		}
	}
	if r.SourceNamespace == r.TargetNamespace {
		return fmt.Errorf("source and target namespace must differ")
	}
	return nil
}

func (r Request) validate() error {
	if r.ReleaseName != "" && len(validation.IsDNS1123Subdomain(r.ReleaseName)) != 0 {
		return fmt.Errorf("target Release name must be a DNS subdomain")
	}
	if r.WorkloadKind != "" && r.WorkloadKind != "deployment" && r.WorkloadKind != "cron" {
		return fmt.Errorf("workload kind must be deployment or cron")
	}
	if r.WorkloadKind == "cron" && len(r.Name) > 45 {
		return fmt.Errorf("cron application name must not exceed 45 characters")
	}
	if err := r.validateNamespaces(); err != nil {
		return err
	}
	if len(r.Name) > 55 || len(validation.IsDNS1035Label(r.Name)) != 0 {
		return fmt.Errorf("application name must be a DNS label beginning with a letter (max 55 characters)")
	}
	return nil
}

func (p *Plan) block(message string) { p.Blockers = append(p.Blockers, message) }
func (p *Plan) warn(message string)  { p.Warnings = append(p.Warnings, message) }
func (p *Plan) seal() error {
	p.ID = ""
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	p.ID = fmt.Sprintf("%x", sha256.Sum256(raw))
	return nil
}

var digestImage = regexp.MustCompile(`^[^@\s]+@sha256:[a-f0-9]{64}$`)

func repository(image string) string {
	image = strings.SplitN(image, "@", 2)[0]
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return image
}

// translate is pure. It maps only the supported Deployment shape and reports
// any unhandled configuration instead of silently dropping it.
func translate(r Request, dep *appsv1.Deployment, svc *corev1.Service, hpa *autoscalingv2.HorizontalPodAutoscaler) Plan {
	p := Plan{Version: 1, Request: r, SourceUID: string(dep.UID), SourceGeneration: dep.Generation, Blockers: []string{}, Warnings: []string{}}
	if r.WorkloadKind == "cron" {
		p.warn("Target is staged as a suspended CronJob. Existing legacy Jobs, history, policies and data remain under administrator control.")
	} else {
		p.warn("Target is staged at zero replicas, without autoscaling or public routes. Traffic, DNS/TLS, policies, legacy metadata and data remain under administrator control.")
	}
	p.warn("Native pods enforce non-root, restricted capabilities and no service-account token; test image compatibility before cutover.")
	p.warn("Service name changes to native-<application>; review service DNS, tenant NetworkPolicies, dependencies and client configuration.")
	if dep.Labels["app.kubernetes.io/managed-by"] != "luncur" || dep.Labels["app.kubernetes.io/name"] != r.Name || dep.UID == "" || dep.DeletionTimestamp != nil {
		p.block("source must be a live legacy Luncur-managed Deployment")
	}
	if dep.Spec.Selector == nil || len(dep.Spec.Selector.MatchExpressions) != 0 || !reflect.DeepEqual(dep.Spec.Selector.MatchLabels, map[string]string{"app.kubernetes.io/name": r.Name}) {
		p.block("custom Deployment selector requires manual migration")
	}
	if dep.Spec.Strategy.RollingUpdate != nil {
		u := dep.Spec.Strategy.RollingUpdate
		if u.MaxSurge != nil && *u.MaxSurge != intstr.FromInt32(1) || u.MaxUnavailable != nil && *u.MaxUnavailable != intstr.FromInt32(0) {
			p.block("custom rolling update strategy requires manual migration")
		}
	}
	if dep.Spec.Paused || dep.Spec.MinReadySeconds != 0 {
		p.block("paused, Recreate or custom minReadySeconds Deployment requires manual migration")
	}
	ps := dep.Spec.Template.Spec.DeepCopy()
	if len(ps.Containers) != 1 {
		p.block("exactly one application container is supported")
		return p
	}
	c := ps.Containers[0].DeepCopy()
	p.SourceImage = c.Image
	p.Desired.Image = c.Image
	if r.Image != "" {
		if !digestImage.MatchString(r.Image) || repository(r.Image) != repository(c.Image) || (digestImage.MatchString(c.Image) && c.Image != r.Image) {
			p.block("verified image must pin the same source repository and cannot replace an existing digest")
		} else {
			p.Desired.Image = r.Image
			if r.Image != c.Image {
				p.warn("Operator-supplied digest has not been verified against running Pods by this tool.")
			}
		}
	}
	if !digestImage.MatchString(p.Desired.Image) || len(p.Desired.Image) > 512 {
		p.block("source image is not digest-pinned; independently verify the running image digest and use --image")
	}
	replicas := int32(1)
	if dep.Spec.Replicas != nil {
		replicas = *dep.Spec.Replicas
	}
	p.Desired.Replicas = &replicas
	if replicas < 0 || replicas > 1000 {
		p.block("replicas outside native range")
	}
	p.Desired.Kind = "worker"
	if len(c.Ports) > 0 {
		p.Desired.Kind = "web"
		if len(c.Ports) != 1 || c.Ports[0].ContainerPort < 1 || c.Ports[0].ContainerPort > 65535 || (c.Ports[0].Protocol != "" && c.Ports[0].Protocol != corev1.ProtocolTCP) || c.Ports[0].HostPort != 0 || c.Ports[0].HostIP != "" {
			p.block("only one TCP container port without host binding is supported")
		} else {
			p.Desired.Port = c.Ports[0].ContainerPort
		}
	}
	if p.Desired.Kind == "web" {
		if svc == nil {
			p.block("source web Service missing")
		} else {
			p.SourceServiceVersion = identity(svc)
			if p.SourceServiceVersion == "" {
				p.block("source Service lacks persisted identity")
			}
			if svc.DeletionTimestamp != nil || svc.Spec.Type != "" && svc.Spec.Type != corev1.ServiceTypeClusterIP || svc.Spec.ClusterIP == "None" || len(svc.Spec.Ports) != 1 || len(svc.Spec.ExternalIPs) != 0 || svc.Spec.SessionAffinity == corev1.ServiceAffinityClientIP || !reflect.DeepEqual(svc.Spec.Selector, map[string]string{"app.kubernetes.io/name": r.Name}) {
				p.block("custom Service topology, selectors or affinity must be migrated manually")
			} else {
				port := svc.Spec.Ports[0]
				name := c.Ports[0].Name
				if port.Port < 1 || port.Port > 65535 || (port.Protocol != "" && port.Protocol != corev1.ProtocolTCP) || (port.TargetPort != intstr.FromInt32(p.Desired.Port) && (name == "" || port.TargetPort != intstr.FromString(name))) {
					p.block("source Service port mapping cannot be represented")
				} else {
					p.Desired.ServicePort = port.Port
				}
			}
		}
	} else if svc != nil {
		p.block("worker with a Service requires manual migration")
	}
	if hpa != nil {
		p.SourceHPAVersion = fmt.Sprintf("%s:%d", hpa.UID, hpa.Generation)
		if hpa.UID == "" {
			p.block("source HPA lacks persisted identity")
		}
		m := hpa.Spec.Metrics
		if hpa.DeletionTimestamp != nil || hpa.Spec.ScaleTargetRef.APIVersion != "apps/v1" || hpa.Spec.ScaleTargetRef.Kind != "Deployment" || hpa.Spec.ScaleTargetRef.Name != r.Name || hpa.Spec.Behavior != nil || hpa.Spec.MinReplicas == nil || len(m) != 1 || m[0].Type != autoscalingv2.ResourceMetricSourceType || m[0].Resource == nil || m[0].Resource.Name != corev1.ResourceCPU || m[0].Resource.Target.Type != autoscalingv2.UtilizationMetricType || m[0].Resource.Target.AverageUtilization == nil {
			p.block("only standard CPU utilization HPA is supported")
		} else {
			p.Desired.Scaling = &native.Scaling{MinReplicas: *hpa.Spec.MinReplicas, MaxReplicas: hpa.Spec.MaxReplicas, TargetCPU: *m[0].Resource.Target.AverageUtilization}
			s := p.Desired.Scaling
			if s.MinReplicas < 1 || s.MaxReplicas < s.MinReplicas || s.MaxReplicas > 1000 || s.TargetCPU < 1 || s.TargetCPU > 100 {
				p.block("source HPA bounds outside native range")
			}
		}
	}
	translateGPU(&p, ps, c)
	p.Desired.Resources.Requests = quantities(c.Resources.Requests, &p)
	p.Desired.Resources.Limits = quantities(c.Resources.Limits, &p)
	if len(c.Resources.Claims) != 0 {
		p.block("dynamic resource claims unsupported")
	}
	if p.Desired.Resources.Requests["cpu"] == "" || p.Desired.Resources.Requests["memory"] == "" {
		p.warn("Native default CPU/memory requests fill missing source requests.")
	}
	for _, name := range []string{"cpu", "memory"} {
		request := p.Desired.Resources.Requests[name]
		if request == "" {
			if name == "cpu" {
				request = "100m"
			} else {
				request = "128Mi"
			}
		}
		if limit := p.Desired.Resources.Limits[name]; limit != "" {
			reqQty, e1 := resource.ParseQuantity(request)
			limitQty, e2 := resource.ParseQuantity(limit)
			if e1 != nil || e2 != nil || limitQty.Cmp(reqQty) < 0 {
				p.block("resource limit smaller than native request: " + name)
			}
		}
	}
	secretSeen := false
	for _, ref := range c.EnvFrom {
		if ref.Prefix != "" || (ref.ConfigMapRef != nil) == (ref.SecretRef != nil) {
			p.block("unsupported envFrom prefix or reference")
			continue
		}
		if ref.ConfigMapRef != nil {
			if secretSeen || ref.ConfigMapRef.Optional != nil && *ref.ConfigMapRef.Optional {
				p.block("optional or interleaved ConfigMap envFrom cannot be preserved")
			}
			p.Desired.ConfigMapRefs = append(p.Desired.ConfigMapRefs, ref.ConfigMapRef.Name)
		} else {
			secretSeen = true
			if ref.SecretRef.Optional != nil && *ref.SecretRef.Optional {
				p.block("optional Secret envFrom cannot be preserved")
			}
			p.Desired.SecretRefs = append(p.Desired.SecretRefs, ref.SecretRef.Name)
		}
	}
	for _, ref := range ps.ImagePullSecrets {
		p.Desired.ImagePullSecrets = append(p.Desired.ImagePullSecrets, ref.Name)
	}
	for _, refs := range [][]string{p.Desired.ConfigMapRefs, p.Desired.SecretRefs, p.Desired.ImagePullSecrets} {
		if len(refs) > 32 {
			p.block("too many configuration references")
		}
		for _, name := range refs {
			if len(validation.IsDNS1123Subdomain(name)) != 0 {
				p.block("invalid configuration reference name")
			}
		}
	}
	probeConfig(&p, c)
	if c.Lifecycle != nil {
		l := c.Lifecycle
		if p.Desired.Kind == "web" && l.PostStart == nil && l.PreStop != nil && l.PreStop.Sleep != nil && l.PreStop.Sleep.Seconds > 0 && l.PreStop.Sleep.Seconds <= 25 && l.PreStop.Exec == nil && l.PreStop.HTTPGet == nil && l.PreStop.TCPSocket == nil {
			p.Desired.PreStopSleep = int32(l.PreStop.Sleep.Seconds)
		} else {
			p.block("custom container lifecycle unsupported")
		}
	}
	if len(ps.TopologySpreadConstraints) != 0 {
		if standardSpread(ps.TopologySpreadConstraints, r.Name) {
			p.Desired.Spread = true
		} else {
			p.block("custom topology spread unsupported")
		}
	}
	if ps.PriorityClassName == "luncur-app" || r.WorkloadKind == "cron" && ps.PriorityClassName == "luncur-batch" {
		p.warn("Legacy workload PriorityClass is not copied; review priority policy in target namespace.")
	} else if ps.PriorityClassName != "" {
		p.block("custom PriorityClass unsupported")
	}
	if len(ps.Volumes) != 0 || len(c.VolumeMounts) != 0 || len(c.VolumeDevices) != 0 {
		if !r.RestoredVolumes {
			p.block("PVC migration requires --restored-volumes and separately verified backup/restore")
		}
		translateVolumes(&p, ps, c)
		if len(p.Desired.VolumeMounts) > 0 {
			p.warn("PVC contents are not inspected; verify independent restore and final data sync after legacy quiescence before activation. Native uses Recreate and never owns claims.")
		}
	}
	if dep.Spec.Strategy.Type == appsv1.RecreateDeploymentStrategyType && len(p.Desired.VolumeMounts) == 0 {
		p.block("Recreate Deployment without supported PVC mounts requires manual migration")
	}
	if len(c.Env) != 0 || len(c.Command) != 0 || len(c.Args) != 0 || c.WorkingDir != "" {
		p.block("inline env, command, arguments or working directory overrides require manual migration")
	}
	// Any unrecognized non-default fields are blockers. Do not dump them,
	// since inline environment values/custom annotations may contain secrets.
	// Security changes may only be toward the native restricted profile.
	if !safeSecurity(ps, c) {
		p.block("custom or privileged pod security settings require manual migration")
	}
	c.Name, c.Image, c.ImagePullPolicy = "", "", ""
	c.Ports, c.Resources, c.EnvFrom, c.Env, c.Command, c.Args = nil, corev1.ResourceRequirements{}, nil, nil, nil, nil
	c.WorkingDir, c.VolumeMounts, c.VolumeDevices, c.Lifecycle, c.SecurityContext = "", nil, nil, nil, nil
	c.ReadinessProbe, c.LivenessProbe, c.StartupProbe = nil, nil, nil
	if c.TerminationMessagePath == "/dev/termination-log" {
		c.TerminationMessagePath = ""
	}
	if c.TerminationMessagePolicy == corev1.TerminationMessageReadFile {
		c.TerminationMessagePolicy = ""
	}
	if !reflect.DeepEqual(*c, corev1.Container{}) {
		p.block("unrecognized container settings require manual migration")
	}
	ps.Containers, ps.Volumes, ps.ImagePullSecrets, ps.TopologySpreadConstraints = nil, nil, nil, nil
	ps.SecurityContext, ps.AutomountServiceAccountToken, ps.PriorityClassName = nil, nil, ""
	if ps.RestartPolicy == corev1.RestartPolicyAlways {
		ps.RestartPolicy = ""
	}
	if ps.DNSPolicy == corev1.DNSClusterFirst {
		ps.DNSPolicy = ""
	}
	if ps.SchedulerName == corev1.DefaultSchedulerName {
		ps.SchedulerName = ""
	}
	if ps.ServiceAccountName == "default" {
		ps.ServiceAccountName = ""
	}
	if ps.DeprecatedServiceAccount == "default" {
		ps.DeprecatedServiceAccount = ""
	}
	if ps.EnableServiceLinks != nil && *ps.EnableServiceLinks {
		ps.EnableServiceLinks = nil
	}
	if ps.PreemptionPolicy != nil && *ps.PreemptionPolicy == corev1.PreemptLowerPriority {
		ps.PreemptionPolicy = nil
	}
	if ps.TerminationGracePeriodSeconds != nil && *ps.TerminationGracePeriodSeconds == 30 {
		ps.TerminationGracePeriodSeconds = nil
	}
	if !reflect.DeepEqual(*ps, corev1.PodSpec{}) {
		p.block("unrecognized pod settings (e.g. service account, sidecar, scheduler or node placement) require manual migration")
	}
	for k := range dep.Spec.Template.Labels {
		if k != "app.kubernetes.io/name" && k != "app.kubernetes.io/managed-by" {
			p.block("custom pod labels require manual migration")
			break
		}
	}
	for k := range dep.Spec.Template.Annotations {
		if k != "luncur.dev/deploy" && k != "kubectl.kubernetes.io/restartedAt" {
			p.block("custom pod annotations require manual migration")
			break
		}
	}
	return p
}

// The legacy NVIDIA shape is deliberately narrow: match equal integer
// request/limit and its exact runtime class and node selector. Reject any
// custom accelerator or scheduling contract rather than dropping it.
func translateGPU(p *Plan, ps *corev1.PodSpec, c *corev1.Container) {
	req, rq := c.Resources.Requests[corev1.ResourceName(native.GPUResource)]
	lim, lq := c.Resources.Limits[corev1.ResourceName(native.GPUResource)]
	if !rq && !lq {
		return
	}
	count, exact := req.AsInt64()
	if !rq || !lq || !exact || count < 1 || count > native.MaxGPUCount || req.Cmp(lim) != 0 ||
		ps.RuntimeClassName == nil || *ps.RuntimeClassName != native.GPURuntimeClass ||
		!reflect.DeepEqual(ps.NodeSelector, map[string]string{native.GPUNodeLabel: "true"}) {
		p.block("custom GPU resource, runtime or placement requires manual migration")
		return
	}
	p.Desired.GPUCount = int32(count)
	delete(c.Resources.Requests, corev1.ResourceName(native.GPUResource))
	delete(c.Resources.Limits, corev1.ResourceName(native.GPUResource))
	ps.RuntimeClassName, ps.NodeSelector = nil, nil
	p.warn("GPU workload requires the independently provisioned NVIDIA runtime, device plugin, compatible image and target namespace GPU quota.")
}

func quantities(list corev1.ResourceList, p *Plan) map[string]string {
	if len(list) == 0 {
		return nil
	}
	out := map[string]string{}
	for name, q := range list {
		if (name != corev1.ResourceCPU && name != corev1.ResourceMemory) || q.Sign() <= 0 {
			p.block("unsupported resource quantity (e.g. custom accelerator or ephemeral storage)")
			continue
		}
		out[string(name)] = q.String()
	}
	return out
}

func standardSpread(items []corev1.TopologySpreadConstraint, name string) bool {
	if len(items) != 2 {
		return false
	}
	seen := map[string]bool{}
	for _, item := range items {
		if seen[item.TopologyKey] || (item.TopologyKey != "kubernetes.io/hostname" && item.TopologyKey != "topology.kubernetes.io/zone") || item.MaxSkew != 1 || item.WhenUnsatisfiable != corev1.ScheduleAnyway || item.LabelSelector == nil || !reflect.DeepEqual(item.LabelSelector.MatchLabels, map[string]string{"app.kubernetes.io/name": name}) || len(item.LabelSelector.MatchExpressions) != 0 || item.MinDomains != nil || (item.NodeAffinityPolicy != nil && *item.NodeAffinityPolicy != corev1.NodeInclusionPolicyHonor) || (item.NodeTaintsPolicy != nil && *item.NodeTaintsPolicy != corev1.NodeInclusionPolicyIgnore) || len(item.MatchLabelKeys) != 0 {
			return false
		}
		seen[item.TopologyKey] = true
	}
	return true
}

func safeSecurity(ps *corev1.PodSpec, c *corev1.Container) bool {
	if ps.SecurityContext != nil {
		sc := ps.SecurityContext.DeepCopy()
		if sc.SeccompProfile != nil && sc.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
			return false
		}
		sc.SeccompProfile, sc.RunAsNonRoot = nil, nil
		if !reflect.DeepEqual(*sc, corev1.PodSecurityContext{}) {
			return false
		}
	}
	if c.SecurityContext != nil {
		sc := c.SecurityContext.DeepCopy()
		if sc.Privileged != nil && *sc.Privileged {
			return false
		}
		if sc.AllowPrivilegeEscalation != nil && *sc.AllowPrivilegeEscalation {
			return false
		}
		if caps := sc.Capabilities; caps != nil {
			for _, a := range caps.Add {
				if a != "NET_BIND_SERVICE" {
					return false
				}
			}
			for _, d := range caps.Drop {
				if d != "ALL" && d != "NET_RAW" {
					return false
				}
			}
		}
		sc.Capabilities, sc.AllowPrivilegeEscalation, sc.Privileged, sc.RunAsNonRoot = nil, nil, nil, nil
		if !reflect.DeepEqual(*sc, corev1.SecurityContext{}) {
			return false
		}
	}
	return true
}

func probeConfig(p *Plan, c *corev1.Container) {
	r, l, s := c.ReadinessProbe, c.LivenessProbe, c.StartupProbe
	if r == nil && l == nil && s == nil {
		if p.Desired.Kind == "web" {
			p.warn("Native adds TCP readiness probe.")
		}
		return
	}
	if p.Desired.Kind != "web" || r == nil {
		p.block("custom worker or incomplete probes unsupported")
		return
	}
	port := intstr.FromInt32(p.Desired.Port)
	standard := func(pr *corev1.Probe, period, fails, delay int32) bool {
		return pr != nil && pr.PeriodSeconds == period && pr.FailureThreshold == fails && pr.InitialDelaySeconds == delay && (pr.TimeoutSeconds == 0 || pr.TimeoutSeconds == 1) && (pr.SuccessThreshold == 0 || pr.SuccessThreshold == 1) && pr.TerminationGracePeriodSeconds == nil && pr.Exec == nil && pr.GRPC == nil
	}
	if r.TCPSocket != nil && r.TCPSocket.Port == port && r.TCPSocket.Host == "" && r.HTTPGet == nil && l == nil && s == nil && standard(r, 5, 3, 0) {
		return
	}
	if r.HTTPGet == nil {
		p.block("custom probes unsupported")
		return
	}
	path := r.HTTPGet.Path
	http := func(pr *corev1.Probe, period, fails, delay int32) bool {
		return standard(pr, period, fails, delay) && pr.TCPSocket == nil && pr.HTTPGet != nil && pr.HTTPGet.Port == port && pr.HTTPGet.Path == path && pr.HTTPGet.Host == "" && (pr.HTTPGet.Scheme == "" || pr.HTTPGet.Scheme == corev1.URISchemeHTTP) && len(pr.HTTPGet.HTTPHeaders) == 0
	}
	if strings.HasPrefix(path, "/") && len(path) <= 256 && !strings.ContainsAny(path, " \t\r\n") && http(r, 5, 3, 0) && http(l, 20, 3, 15) && http(s, 2, 30, 0) {
		p.Desired.HealthPath = path
		return
	}
	p.block("custom health probes must be migrated manually")
}

func translateVolumes(p *Plan, ps *corev1.PodSpec, c *corev1.Container) {
	if len(c.VolumeDevices) != 0 {
		p.block("raw block volumes are unsupported")
	}
	claims := map[string]*corev1.PersistentVolumeClaimVolumeSource{}
	for _, v := range ps.Volumes {
		pvc := v.PersistentVolumeClaim
		copy := v.VolumeSource
		copy.PersistentVolumeClaim = nil
		if pvc == nil || !reflect.DeepEqual(copy, corev1.VolumeSource{}) || pvc.ClaimName == "" || claims[v.Name] != nil {
			p.block("only explicitly referenced PVC volumes are supported")
			continue
		}
		claims[v.Name] = pvc
	}
	for _, m := range c.VolumeMounts {
		v := claims[m.Name]
		if v == nil || m.SubPath != "" || m.SubPathExpr != "" || m.MountPropagation != nil || m.RecursiveReadOnly != nil {
			p.block("unsupported PVC mount options")
			continue
		}
		p.Desired.VolumeMounts = append(p.Desired.VolumeMounts, native.VolumeMount{Name: m.Name, ClaimName: v.ClaimName, MountPath: m.MountPath, ReadOnly: m.ReadOnly || v.ReadOnly})
		delete(claims, m.Name)
	}
	if len(claims) > 0 {
		p.block("unmounted or unsupported source PVCs require manual migration")
	}
	replicas := int64(1)
	if p.Desired.Replicas != nil {
		replicas = int64(*p.Desired.Replicas)
	}
	if err := native.ValidateVolumeMounts(p.Desired.VolumeMounts, replicas, p.Desired.Scaling != nil); err != nil {
		p.block(err.Error())
	}
}

func translateCron(r Request, cj *batchv1.CronJob) Plan {
	one := int32(1)
	// Reuse the Deployment pod/config mapper, not the legacy SQL model.
	// Cron-specific fields are validated below; no source writes occur.
	d := &appsv1.Deployment{ObjectMeta: cj.ObjectMeta, Spec: appsv1.DeploymentSpec{
		Replicas: &one, Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app.kubernetes.io/name": r.Name}},
		Template: *cj.Spec.JobTemplate.Spec.Template.DeepCopy(),
	}}
	if d.Spec.Template.Spec.RestartPolicy == corev1.RestartPolicyOnFailure {
		d.Spec.Template.Spec.RestartPolicy = corev1.RestartPolicyAlways
	}
	p := translate(r, d, nil, nil)
	p.Desired.Kind = "cron"
	suspended := cj.Spec.Suspend != nil && *cj.Spec.Suspend
	cron := &native.CronSpec{Schedule: cj.Spec.Schedule, Suspended: suspended}
	if cj.Spec.TimeZone != nil {
		cron.TimeZone = *cj.Spec.TimeZone
	}
	if cj.Spec.StartingDeadlineSeconds != nil {
		cron.StartingDeadlineSeconds = *cj.Spec.StartingDeadlineSeconds
	} else {
		p.warn("Native CronJob uses a bounded 60-second missed-run deadline; legacy had no deadline.")
	}
	p.Desired.Cron = cron
	p.warn("Native schedules do not import prior Job history; suspend legacy scheduling and wait for every active Job/Pod before activation.")
	if len(cj.Spec.Schedule) > 128 || cronspec.ValidSpec(cj.Spec.Schedule) != nil || len(r.Name) > 45 {
		p.block("source cron schedule or name outside native bounds")
	}
	if cj.Spec.ConcurrencyPolicy != batchv1.ForbidConcurrent || cj.Spec.SuccessfulJobsHistoryLimit == nil || *cj.Spec.SuccessfulJobsHistoryLimit != 3 || cj.Spec.FailedJobsHistoryLimit == nil || *cj.Spec.FailedJobsHistoryLimit != 3 {
		p.block("custom cron concurrency or history policies require manual migration")
	}
	if cron.StartingDeadlineSeconds != 0 && (cron.StartingDeadlineSeconds < 10 || cron.StartingDeadlineSeconds > 86400) {
		p.block("source cron deadline outside native range")
	}
	if len(p.Desired.VolumeMounts) > 0 || p.Desired.Spread || p.Desired.Port != 0 {
		p.block("scheduled workloads do not support these volumes, spread or web ports")
	}
	j := cj.Spec.JobTemplate.Spec.DeepCopy()
	if j.BackoffLimit == nil || *j.BackoffLimit != 2 || j.Template.Spec.RestartPolicy != corev1.RestartPolicyOnFailure {
		p.block("unsupported cron retry or restart settings")
	}
	j.Template = corev1.PodTemplateSpec{}
	j.BackoffLimit = nil
	// Kubernetes may explicitly default these JobTemplate fields.
	if j.Parallelism != nil && *j.Parallelism == 1 {
		j.Parallelism = nil
	}
	if j.Completions != nil && *j.Completions == 1 {
		j.Completions = nil
	}
	if j.CompletionMode != nil && *j.CompletionMode == batchv1.NonIndexedCompletion {
		j.CompletionMode = nil
	}
	if j.Suspend != nil && !*j.Suspend {
		j.Suspend = nil
	}
	if j.ManualSelector != nil && !*j.ManualSelector {
		j.ManualSelector = nil
	}
	if j.PodReplacementPolicy != nil && *j.PodReplacementPolicy == batchv1.TerminatingOrFailed {
		j.PodReplacementPolicy = nil
	}
	if j.ManagedBy != nil && *j.ManagedBy == batchv1.JobControllerName {
		j.ManagedBy = nil
	}
	if !reflect.DeepEqual(*j, batchv1.JobSpec{}) {
		p.block("custom JobTemplate settings require manual migration")
	}
	if len(cj.Spec.JobTemplate.Annotations) != 0 || !reflect.DeepEqual(cj.Spec.JobTemplate.Labels, map[string]string{"app.kubernetes.io/name": r.Name, "app.kubernetes.io/managed-by": "luncur"}) {
		p.block("custom JobTemplate metadata requires manual migration")
	}
	return p
}

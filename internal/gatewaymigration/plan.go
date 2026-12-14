// Package gatewaymigration plans, executes, and rolls back supported gateway cutovers.
package gatewaymigration

import (
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"

	netv1 "k8s.io/api/networking/v1"

	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/up"
)

const managedByLabel = "app.kubernetes.io/managed-by"

type ResourceRef struct {
	Kind      string
	Namespace string
	Name      string
}

func (r ResourceRef) String() string {
	if r.Namespace == "" {
		return r.Kind + "/" + r.Name
	}
	return r.Kind + " " + r.Namespace + "/" + r.Name
}

type Inventory struct {
	GatewayProvider                string
	CertProvider                   string
	LuncurImage                    string
	LuncurArgs                     []string
	RequiredLuncurImage            string
	NodeCount                      int
	PublicAddress                  string
	GatewayAPIReady                bool
	SeimbangNamespaceExists        bool
	ResourceConflicts              []ResourceRef
	TraefikServiceType             string
	TraefikHelmConfigExists        bool
	TraefikHelmConfig              json.RawMessage
	TraefikConfigUsesValuesSecrets bool
	Ingresses                      []netv1.Ingress
	TraefikResources               []ResourceRef
}

type IngressPlan struct {
	Resource   ResourceRef
	Hosts      []string
	TLSSecrets []string
	Probes     []ProbeTarget
	Objects    []render.Object
}

type ProbeTarget struct {
	Host  string
	Path  string
	HTTPS bool
}

type Plan struct {
	PublicAddress string
	Ingresses     []IngressPlan
	Hosts         []string
	TLSSecrets    []string
	RouteCount    int
	Probes        []ProbeTarget
	Blockers      []string
}

// BuildPlan validates that every current route can be staged on Seimbang.
// It has no side effects and never reads Secret values.
func BuildPlan(inventory Inventory) Plan {
	plan := Plan{PublicAddress: inventory.PublicAddress}
	block := func(message string) { plan.Blockers = append(plan.Blockers, message) }
	if inventory.GatewayProvider != "traefik" {
		block(fmt.Sprintf("installed gateway provider is %q; migration requires traefik", inventory.GatewayProvider))
	}
	if inventory.CertProvider != "builtin" {
		block(fmt.Sprintf("certificate provider %q is not supported by this migration", inventory.CertProvider))
	}
	if inventory.RequiredLuncurImage != "" && inventory.LuncurImage != inventory.RequiredLuncurImage {
		block(fmt.Sprintf("upgrade Luncur first: Deployment image is %q; migration requires %q", inventory.LuncurImage, inventory.RequiredLuncurImage))
	}
	if inventory.NodeCount != 1 {
		block(fmt.Sprintf("migration supports one K3s node; found %d", inventory.NodeCount))
	}
	if net.ParseIP(inventory.PublicAddress) == nil {
		block(fmt.Sprintf("public address %q is not an IP address", inventory.PublicAddress))
	}
	if inventory.TraefikServiceType != "LoadBalancer" {
		block(fmt.Sprintf("kube-system/traefik Service type is %q; expected LoadBalancer", inventory.TraefikServiceType))
	}
	if inventory.TraefikConfigUsesValuesSecrets {
		block("Traefik HelmChartConfig uses valuesSecrets; service-type override requires manual review")
	}
	if !inventory.GatewayAPIReady {
		block("Gateway API v1.6.0 CRDs are unavailable")
	}
	if inventory.SeimbangNamespaceExists {
		block("seimbang-system namespace already exists; migration refuses to overwrite existing Seimbang resources")
	}
	if len(inventory.ResourceConflicts) != 0 {
		conflicts := make([]string, 0, len(inventory.ResourceConflicts))
		for _, resource := range inventory.ResourceConflicts {
			conflicts = append(conflicts, resource.String())
		}
		sort.Strings(conflicts)
		block("migration resource names already exist: " + strings.Join(conflicts, ", "))
	}
	if len(inventory.TraefikResources) != 0 {
		resources := make([]string, 0, len(inventory.TraefikResources))
		for _, resource := range inventory.TraefikResources {
			resources = append(resources, resource.String())
		}
		sort.Strings(resources)
		block("active Traefik custom resources require manual migration: " + strings.Join(resources, ", "))
	}
	if len(inventory.Ingresses) == 0 {
		block("no Ingress resources found to migrate")
	}

	allHosts := map[string]struct{}{}
	allSecrets := map[string]struct{}{}
	for _, ingress := range inventory.Ingresses {
		ref := ResourceRef{Kind: "Ingress", Namespace: ingress.Namespace, Name: ingress.Name}
		if ingress.Labels[managedByLabel] != "luncur" {
			block(fmt.Sprintf("%s is not managed by Luncur", ref))
			continue
		}
		for annotation := range ingress.Annotations {
			if annotation == "kubectl.kubernetes.io/last-applied-configuration" || annotation == "cert-manager.io/cluster-issuer" {
				continue
			}
			block(fmt.Sprintf("%s has unsupported annotation %q", ref, annotation))
		}
		objects, err := up.IngressToGateway(ingress)
		if err != nil {
			block(fmt.Sprintf("%s cannot be represented by Gateway API: %v", ref, err))
			continue
		}
		entry := IngressPlan{Resource: ref, Objects: objects}
		tlsHosts := map[string]struct{}{}
		for _, tls := range ingress.Spec.TLS {
			if tls.SecretName == "" {
				continue
			}
			secret := ingress.Namespace + "/" + tls.SecretName
			allSecrets[secret] = struct{}{}
			entry.TLSSecrets = append(entry.TLSSecrets, secret)
			for _, host := range tls.Hosts {
				if host == "" {
					continue
				}
				if strings.HasPrefix(host, "*.") {
					block(fmt.Sprintf("%s uses wildcard TLS host %q; provide a concrete probe host before migration", ref, host))
				}
				allHosts[host] = struct{}{}
				tlsHosts[host] = struct{}{}
			}
		}
		for _, rule := range ingress.Spec.Rules {
			if rule.Host != "" {
				if strings.HasPrefix(rule.Host, "*.") {
					block(fmt.Sprintf("%s uses wildcard host %q; provide a concrete probe host before migration", ref, rule.Host))
				}
				allHosts[rule.Host] = struct{}{}
				entry.Hosts = append(entry.Hosts, rule.Host)
				if rule.HTTP != nil {
					for _, path := range rule.HTTP.Paths {
						probePath := path.Path
						if probePath == "" {
							probePath = "/"
						}
						entry.Probes = append(entry.Probes, ProbeTarget{Host: rule.Host, Path: probePath})
						if _, ok := tlsHosts[rule.Host]; ok {
							entry.Probes = append(entry.Probes, ProbeTarget{Host: rule.Host, Path: probePath, HTTPS: true})
						}
					}
				}
			}
		}
		entry.Probes = uniqueProbes(entry.Probes)
		if len(entry.Probes) == 0 {
			block(fmt.Sprintf("%s has no concrete host/path for a migration probe", ref))
		}
		plan.Probes = append(plan.Probes, entry.Probes...)
		for _, object := range objects {
			if object.Kind == "HTTPRoute" {
				plan.RouteCount++
			}
		}
		sort.Strings(entry.Hosts)
		sort.Strings(entry.TLSSecrets)
		plan.Ingresses = append(plan.Ingresses, entry)
	}
	plan.Probes = uniqueProbes(plan.Probes)
	for host := range allHosts {
		plan.Hosts = append(plan.Hosts, host)
	}
	for secret := range allSecrets {
		plan.TLSSecrets = append(plan.TLSSecrets, secret)
	}
	sort.Strings(plan.Hosts)
	sort.Strings(plan.TLSSecrets)
	sort.Strings(plan.Blockers)
	return plan
}

func uniqueProbes(probes []ProbeTarget) []ProbeTarget {
	seen := make(map[ProbeTarget]struct{}, len(probes))
	out := make([]ProbeTarget, 0, len(probes))
	for _, probe := range probes {
		if probe.Host == "" || strings.HasPrefix(probe.Host, "*.") {
			continue
		}
		if probe.Path == "" {
			probe.Path = "/"
		}
		if _, ok := seen[probe]; ok {
			continue
		}
		seen[probe] = struct{}{}
		out = append(out, probe)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host < out[j].Host
		}
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return !out[i].HTTPS && out[j].HTTPS
	})
	return out
}

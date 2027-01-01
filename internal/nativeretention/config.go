// Package nativeretention renders optional external retention integration
// configuration. It installs no agent and performs no external requests.
package nativeretention

import (
	"fmt"
	"net/url"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

type obj = map[string]any

func namespaceValid(ns string) bool {
	return len(validation.IsDNS1123Label(ns)) == 0 && ns != "default" && !strings.HasPrefix(ns, "kube-")
}

// AuditPolicy produces an API server policy file, not an API resource. In a
// shared cluster merge these rules into the administrator's existing policy.
// No request or response bodies (including secrets) are collected.
func AuditPolicy(namespace string) ([]byte, error) {
	if !namespaceValid(namespace) {
		return nil, fmt.Errorf("explicit dedicated workload namespace required")
	}
	verbs := []string{"create", "update", "patch", "delete", "deletecollection"}
	policyNames := []string{"luncur-release-application." + namespace, "luncur-release-artifact." + namespace}
	return yaml.Marshal(obj{
		"apiVersion": "audit.k8s.io/v1", "kind": "Policy", "omitStages": []string{"RequestReceived"},
		"rules": []obj{
			{"level": "Metadata", "namespaces": []string{namespace}, "verbs": verbs, "resources": []obj{
				{"group": "luncur.dev", "resources": []string{"applications", "releases", "builds"}},
				{"group": "rbac.authorization.k8s.io", "resources": []string{"roles", "rolebindings"}},
				{"group": "", "resources": []string{"secrets", "configmaps", "serviceaccounts"}},
				{"group": "networking.k8s.io", "resources": []string{"networkpolicies"}},
			}},
			{"level": "Metadata", "verbs": verbs, "resources": []obj{
				{"group": "admissionregistration.k8s.io", "resources": []string{"validatingadmissionpolicies", "validatingadmissionpolicybindings"}, "resourceNames": policyNames},
				{"group": "", "resources": []string{"namespaces"}, "resourceNames": []string{namespace}},
			}},
			{"level": "None"},
		},
	})
}

type CollectorConfig struct {
	Namespace string
	Audit     bool
	Endpoint  string
}

// Collector emits a standalone OpenTelemetry Collector Contrib configuration
// for either one namespace's container stdout/stderr or the administrator's
// audit log file. Audit and workload logs must use separate credentials and
// collectors. The bearer token is supplied through a secret environment var.
func Collector(c CollectorConfig) ([]byte, error) {
	u, err := url.Parse(c.Endpoint)
	if err != nil || u == nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Contains(c.Endpoint, "$") {
		return nil, fmt.Errorf("an HTTPS OTLP base endpoint without embedded credentials, query or fragment is required")
	}
	if c.Audit && c.Namespace != "" || !c.Audit && !namespaceValid(c.Namespace) {
		return nil, fmt.Errorf("select one workload namespace or the dedicated audit source, not both")
	}
	id := "filelog/workloads"
	dir := "/var/lib/luncur-retention/workloads/" + c.Namespace
	receiver := obj{
		"include":  []string{"/var/log/pods/" + c.Namespace + "_*/*/*.log"},
		"exclude":  []string{"/var/log/pods/*/otel-collector/*.log"},
		"start_at": "end", "include_file_path": true, "include_file_name": false,
		"storage": "file_storage", "max_log_size": "256KiB",
		"operators":        []obj{{"type": "container", "id": "container-parser"}},
		"retry_on_failure": obj{"enabled": true, "max_elapsed_time": "10m"},
	}
	if c.Audit {
		id, dir = "filelog/audit", "/var/lib/luncur-retention/audit"
		receiver = obj{
			"include":  []string{"/var/log/kubernetes/audit/audit.log"},
			"start_at": "end", "include_file_path": true, "include_file_name": false,
			"storage": "file_storage", "max_log_size": "256KiB",
			"operators":        []obj{{"type": "json_parser", "parse_to": "body"}},
			"retry_on_failure": obj{"enabled": true, "max_elapsed_time": "10m"},
		}
	}
	return yaml.Marshal(obj{
		"extensions": obj{"file_storage": obj{"directory": dir}},
		"receivers":  obj{id: receiver},
		"processors": obj{
			"memory_limiter": obj{"check_interval": "1s", "limit_mib": 128, "spike_limit_mib": 32},
			"batch":          obj{"send_batch_size": 512, "send_batch_max_size": 512, "timeout": "5s"},
		},
		"exporters": obj{"otlphttp/retention": obj{
			"endpoint":         strings.TrimSuffix(c.Endpoint, "/"),
			"headers":          obj{"Authorization": "Bearer ${env:LUNCUR_RETENTION_TOKEN}"},
			"timeout":          "15s",
			"sending_queue":    obj{"enabled": true, "storage": "file_storage", "queue_size": 1000, "num_consumers": 2},
			"retry_on_failure": obj{"enabled": true, "initial_interval": "5s", "max_interval": "30s", "max_elapsed_time": "10m"},
		}},
		"service": obj{"extensions": []string{"file_storage"}, "pipelines": obj{
			"logs": obj{"receivers": []string{id}, "processors": []string{"memory_limiter", "batch"}, "exporters": []string{"otlphttp/retention"}},
		}},
	})
}

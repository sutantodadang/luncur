package nativeretention

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestNativeRetentionAudit(t *testing.T) {
	raw, err := AuditPolicy("acme-prod")
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := yaml.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out["apiVersion"] != "audit.k8s.io/v1" || out["kind"] != "Policy" {
		t.Fatal("not an audit policy")
	}
	rules := out["rules"].([]any)
	for i, r := range rules {
		level := r.(map[string]any)["level"]
		if i == len(rules)-1 {
			if level != "None" {
				t.Fatal("no explicit fallback")
			}
		} else if level != "Metadata" {
			t.Fatal("audit may capture bodies")
		}
	}
	if bytes.Contains(raw, []byte("RequestResponse")) || !bytes.Contains(raw, []byte("acme-prod")) {
		t.Fatal("unsafe policy")
	}
	if _, err := AuditPolicy("kube-system"); err == nil {
		t.Fatal("system namespace accepted")
	}
}

func TestNativeRetentionCollector(t *testing.T) {
	for _, c := range []CollectorConfig{{Namespace: "acme", Endpoint: "https://logs.example.com/otlp"}, {Audit: true, Endpoint: "https://audit.example.com/otlp"}} {
		raw, err := Collector(c)
		if err != nil {
			t.Fatal(err)
		}
		s := string(raw)
		for _, want := range []string{"file_storage", "max_log_size: 256KiB", "queue_size: 1000", "limit_mib: 128", "Bearer ${env:LUNCUR_RETENTION_TOKEN}", "retry_on_failure:"} {
			if !strings.Contains(s, want) {
				t.Fatalf("missing %s", want)
			}
		}
		if c.Audit {
			if strings.Contains(s, "/var/log/pods/") || !strings.Contains(s, "/var/log/kubernetes/audit/audit.log") {
				t.Fatal("mixed audit/workload files")
			}
		} else if strings.Contains(s, "/var/log/kubernetes/audit") || !strings.Contains(s, "/var/log/pods/acme_*/*/*.log") {
			t.Fatal("unscoped log path")
		}
	}
	for _, c := range []CollectorConfig{
		{Namespace: "acme", Endpoint: "http://logs.example.com"}, {Namespace: "acme", Endpoint: "https://user:pass@logs.example.com"}, {Namespace: "acme", Endpoint: "https://logs.example.com?token=secret"},
		{Namespace: "*", Endpoint: "https://logs.example.com"}, {Namespace: "acme", Audit: true, Endpoint: "https://logs.example.com"},
		{Endpoint: "https://logs.example.com"},
	} {
		if _, err := Collector(c); err == nil {
			t.Fatalf("unsafe config accepted: %+v", c)
		}
	}
}

// Optional CI validation with the actual collector binary, not just YAML
// parsing. Validation makes no network connection to either endpoint.
func TestNativeRetentionCollectorValidate(t *testing.T) {
	image := os.Getenv("LUNCUR_OTEL_VALIDATE_IMAGE")
	if image == "" {
		t.Skip("collector validation image not configured")
	}
	for _, config := range []CollectorConfig{{Namespace: "fixture", Endpoint: "https://logs.example.com"}, {Audit: true, Endpoint: "https://audit.example.com"}} {
		raw, err := Collector(config)
		if err != nil {
			t.Fatal(err)
		}
		// Production explicitly provisions a writable persistent directory.
		// Model that requirement in validation with a disposable mount;
		// the collector image runs as an unprivileged user.
		dir := "/var/lib/luncur-retention/workloads/fixture"
		if config.Audit {
			dir = "/var/lib/luncur-retention/audit"
		}
		cmd := exec.CommandContext(t.Context(), "docker", "run", "--rm", "--network=none", "--tmpfs", dir+":rw,mode=1777", "-e", "LUNCUR_RETENTION_TOKEN=fixture", "-e", "TEST_CONFIG="+string(raw), image, "validate", "--config=env:TEST_CONFIG")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("collector configuration: %v: %s", err, out)
		}
	}
}

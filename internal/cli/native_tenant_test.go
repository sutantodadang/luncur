package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestNativeTenantRender(t *testing.T) {
	cmd := newRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"native-tenant", "render", "team-acme", "--operator-image=registry.example/luncur:dev", "--writer-group=oidc:acme"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"kind: Namespace", "name: team-acme", "kind: NetworkPolicy", "kind: ResourceQuota", "oidc:acme", "kind: Deployment", "--namespace=team-acme"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in manifest", want)
		}
	}
}

func TestNativeTenantInvalidRender(t *testing.T) {
	cmd := newRoot()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"native-tenant", "render", "team-acme"})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "operator image") || out.Len() != 0 {
		t.Fatalf("missing operator image accepted: %v; %s", err, out.String())
	}
}

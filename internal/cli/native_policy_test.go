package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestNativePolicyCommand(t *testing.T) {
	cmd := nativePolicyCmd()
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"render", "acme-prod", "--publisher-group=oidc:pub", "--approver-group=oidc:approve", "--registry-prefix=registry.example.com/acme/"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"kind: ValidatingAdmissionPolicy", "kind: ValidatingAdmissionPolicyBinding", "kind: RoleBinding", "registry.example.com/acme/"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q", want)
		}
	}
}

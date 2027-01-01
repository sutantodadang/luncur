package cli

import (
	"strings"
	"testing"
)

func TestNativeDashboardFlags(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"native-dashboard", "--enable-mutations"}, "requires --team-url"},
		{[]string{"native-dashboard", "--namespace="}, "valid application namespace"},
		{[]string{"native-dashboard", "--port=0"}, "dashboard port"},
		{[]string{"native-dashboard", "--max-clients=0"}, "maximum clients"},
		{[]string{"native-dashboard", "--in-cluster", "--context=other"}, "--in-cluster cannot"},
		{[]string{"native-dashboard", "--team-url=http://dashboard.example.com"}, "canonical HTTPS"},
		{[]string{"native-dashboard", "--team-url=https://dashboard.example.com"}, "requires --tls-cert-file"},
		{[]string{"native-dashboard", "--tls-cert-file=x"}, "require --team-url"},
		{[]string{"native-dashboard", "--team-url=https://dashboard.example.com", "--tls-cert-file=missing", "--tls-key-file=missing"}, "team dashboard TLS"},
	} {
		cmd := newRoot()
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: %v, want %s", tc.args, err, tc.want)
		}
	}
}

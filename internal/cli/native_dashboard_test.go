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
		{[]string{"native-dashboard", "--namespace="}, "valid application namespace"},
		{[]string{"native-dashboard", "--port=0"}, "dashboard port"},
		{[]string{"native-dashboard", "--max-clients=0"}, "maximum clients"},
		{[]string{"native-dashboard", "--in-cluster", "--context=other"}, "--in-cluster cannot"},
	} {
		cmd := newRoot()
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: %v, want %s", tc.args, err, tc.want)
		}
	}
}

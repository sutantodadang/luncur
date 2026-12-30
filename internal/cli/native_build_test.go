package cli

import (
	"strings"
	"testing"
)

func TestNativeBuildCommandsValidateBeforeConnecting(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"build-operator"}, "valid build namespace"},
		{[]string{"build-operator", "--namespace=builds", "--runner-image=builder:v1", "--buildkit-address=unix:///var/run/docker.sock"}, "mTLS required"},
		{[]string{"native-build", "release", "build", "release", "-n", "builds"}, "--release-namespace"},
	} {
		cmd := newRoot()
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%v: wanted %q, got %v", tc.args, tc.want, err)
		}
	}
}

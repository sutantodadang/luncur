package cli

import (
	"strings"
	"testing"
)

func TestNativeVolumeRequiresExplicitRecoveryInputs(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"snapshot", "data"}, "--claim-uid"},
		{[]string{"snapshot", "data", "--claim-uid=uid", "--name=backup", "--snapshot-class=retain"}, "--confirm-quiesced"},
		{[]string{"snapshot", "data", "--claim-uid=uid", "--name=backup", "--snapshot-class=retain", "--confirm-quiesced"}, "--context"},
		{[]string{"restore", "backup"}, "--snapshot-uid"},
		{[]string{"restore", "backup", "--snapshot-uid=uid", "--name=new", "--storage-class=csi", "--size=1Gi", "--access-mode=ReadWriteOnce"}, "--context"},
	} {
		cmd := nativeVolumeCmd()
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		cmd.SetArgs(tc.args)
		if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("expected %s for %v, got %v", tc.want, tc.args, err)
		}
	}
}

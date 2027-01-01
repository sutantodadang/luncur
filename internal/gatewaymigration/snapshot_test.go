package gatewaymigration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestSaveAndLoadSnapshot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "migration-state")
	want := Snapshot{
		Version: 1, Phase: PhasePrepared, CreatedAt: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
		PublicAddress: "46.250.231.108", TraefikServiceType: "LoadBalancer",
		Ingresses: []json.RawMessage{json.RawMessage(`{"kind":"Ingress","metadata":{"name":"web"}}`)},
	}
	if err := SaveSnapshot(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != want.Version || got.Phase != want.Phase || got.PublicAddress != want.PublicAddress || len(got.Ingresses) != 1 {
		t.Fatalf("snapshot = %+v, want %+v", got, want)
	}
	want.Phase = PhaseStaged
	if err := SaveSnapshot(dir, want); err != nil {
		t.Fatal(err)
	}
	got, err = LoadSnapshot(dir)
	if err != nil || got.Phase != PhaseStaged {
		t.Fatalf("updated snapshot phase = %q, err=%v", got.Phase, err)
	}
	if runtime.GOOS != "windows" {
		for _, path := range []string{dir, filepath.Join(dir, snapshotFileName)} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm()&0o077 != 0 {
				t.Fatalf("%s permissions = %o, want no group/other access", path, info.Mode().Perm())
			}
		}
	}
}

func TestLoadSnapshotRejectsCorruption(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := SaveSnapshot(dir, Snapshot{Version: 1, Phase: PhasePrepared}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, snapshotFileName)
	if err := os.WriteFile(path, []byte(`{"snapshot":{"version":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadSnapshot(dir); err == nil {
		t.Fatal("corrupt snapshot loaded successfully")
	}
}

func TestSaveSnapshotRejectsUnsupportedVersionOrPhase(t *testing.T) {
	for _, snapshot := range []Snapshot{
		{Version: 2, Phase: PhasePrepared},
		{Version: 1, Phase: "unknown"},
	} {
		if err := SaveSnapshot(t.TempDir(), snapshot); err == nil {
			t.Fatalf("unsupported snapshot accepted: %+v", snapshot)
		}
	}
}

func TestSaveSnapshotRejectsBroadDirectoryPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not expose POSIX directory permissions")
	}
	dir := filepath.Join(t.TempDir(), "broad")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := SaveSnapshot(dir, Snapshot{Version: 1, Phase: PhasePrepared}); err == nil {
		t.Fatal("snapshot accepted in group/world-accessible directory")
	}
}

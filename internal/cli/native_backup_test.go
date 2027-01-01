package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadApplicationBackupStrictAndBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "backup.json")
	for _, data := range []string{`{"unexpected":true}`, `{} {}`, strings.Repeat("x", maxApplicationBackupBytes+1)} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readApplicationBackup(path); err == nil {
			t.Fatal("accepted an invalid or oversized archive")
		}
	}
}

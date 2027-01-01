package gatewaymigration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const snapshotFileName = "snapshot.json"

type Phase string

const (
	PhasePrepared   Phase = "prepared"
	PhaseStaged     Phase = "staged"
	PhaseCutover    Phase = "cutover"
	PhaseCommitted  Phase = "committed"
	PhaseRolledBack Phase = "rolled-back"
)

type Snapshot struct {
	Version            int               `json:"version"`
	Phase              Phase             `json:"phase"`
	CreatedAt          time.Time         `json:"createdAt"`
	MigrationID        string            `json:"migrationId,omitempty"`
	PublicAddress      string            `json:"publicAddress,omitempty"`
	TraefikServiceType string            `json:"traefikServiceType,omitempty"`
	LuncurImage        string            `json:"luncurImage,omitempty"`
	LuncurArgs         []string          `json:"luncurArgs,omitempty"`
	TraefikHelmConfig  json.RawMessage   `json:"traefikHelmConfig,omitempty"`
	Ingresses          []json.RawMessage `json:"ingresses,omitempty"`
	SeimbangResources  []ResourceRef     `json:"seimbangResources,omitempty"`
	CreatedResources   []ResourceRef     `json:"createdResources,omitempty"`
	ProbeBaseline      []ProbeStatus     `json:"probeBaseline,omitempty"`
}

type ProbeStatus struct {
	Target ProbeTarget `json:"target"`
	Status int         `json:"status"`
}

type snapshotEnvelope struct {
	SHA256   string          `json:"sha256"`
	Snapshot json.RawMessage `json:"snapshot"`
}

func (s Snapshot) validate() error {
	if s.Version != 1 {
		return fmt.Errorf("unsupported migration snapshot version %d", s.Version)
	}
	switch s.Phase {
	case PhasePrepared, PhaseStaged, PhaseCutover, PhaseCommitted, PhaseRolledBack:
		return nil
	default:
		return fmt.Errorf("unsupported migration snapshot phase %q", s.Phase)
	}
}

// SaveSnapshot writes state atomically under a private directory. Snapshot
// fields contain only Kubernetes resource manifests and references; callers
// must never add Secret data.
func SaveSnapshot(dir string, snapshot Snapshot) error {
	if err := snapshot.validate(); err != nil {
		return err
	}
	if err := ensurePrivateDirectory(dir); err != nil {
		return err
	}
	payload, err := json.Marshal(snapshot)
	if err != nil {
		return fmt.Errorf("encode migration snapshot: %w", err)
	}
	digest := sha256.Sum256(payload)
	envelope, err := json.MarshalIndent(snapshotEnvelope{SHA256: hex.EncodeToString(digest[:]), Snapshot: payload}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode migration snapshot envelope: %w", err)
	}
	return writePrivateAtomic(filepath.Join(dir, snapshotFileName), envelope)
}

func LoadSnapshot(dir string) (Snapshot, error) {
	if err := validatePrivateDirectory(dir); err != nil {
		return Snapshot{}, err
	}
	path := filepath.Join(dir, snapshotFileName)
	info, err := os.Lstat(path)
	if err != nil {
		return Snapshot{}, fmt.Errorf("inspect migration snapshot: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return Snapshot{}, fmt.Errorf("migration snapshot must not be a symlink")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read migration snapshot: %w", err)
	}
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return Snapshot{}, fmt.Errorf("decode migration snapshot envelope: %w", err)
	}
	var snapshot Snapshot
	if err := json.Unmarshal(envelope.Snapshot, &snapshot); err != nil {
		return Snapshot{}, fmt.Errorf("decode migration snapshot: %w", err)
	}
	if err := snapshot.validate(); err != nil {
		return Snapshot{}, err
	}
	canonical, err := json.Marshal(snapshot)
	if err != nil {
		return Snapshot{}, fmt.Errorf("canonicalize migration snapshot: %w", err)
	}
	digest := sha256.Sum256(canonical)
	if envelope.SHA256 != hex.EncodeToString(digest[:]) {
		return Snapshot{}, fmt.Errorf("migration snapshot checksum mismatch")
	}
	return snapshot, nil
}

func ensurePrivateDirectory(dir string) error {
	if dir == "" {
		return fmt.Errorf("migration snapshot directory is required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create migration snapshot directory: %w", err)
	}
	return validatePrivateDirectory(dir)
}

func validatePrivateDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect migration snapshot directory: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("migration snapshot path must be a real directory")
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("migration snapshot directory permissions %o are too broad; require mode 0700", info.Mode().Perm())
	}
	return nil
}

func writePrivateAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	file, err := os.CreateTemp(dir, ".snapshot-*.tmp")
	if err != nil {
		return fmt.Errorf("create migration snapshot temp file: %w", err)
	}
	tempPath := file.Name()
	defer os.Remove(tempPath)
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		return fmt.Errorf("secure migration snapshot temp file: %w", err)
	}
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write migration snapshot: %w", err)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync migration snapshot: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close migration snapshot: %w", err)
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("migration snapshot destination must not be a symlink")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			return fmt.Errorf("replace migration snapshot: %w", err)
		}
		if retryErr := os.Rename(tempPath, path); retryErr != nil {
			return fmt.Errorf("publish migration snapshot: %w", retryErr)
		}
	}
	if dirFile, err := os.Open(dir); err == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}

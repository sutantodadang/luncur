package services

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/backup/repositories"
	"github.com/sutantodadang/luncur/internal/s3"
)

var errNoS3 = errors.New("s3 not configured")

// BackupManagementService owns archive creation, retention, addon dump/restore
// and scheduled-backup due policy.
type BackupManagementService struct {
	deps Dependencies
}

func NewBackupManagementService(deps Dependencies) *BackupManagementService {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	return &BackupManagementService{deps: deps}
}

func (s *BackupManagementService) Create(ctx context.Context, upload bool) (repositories.Backup, []string, error) {
	if s.deps.DataDir == "" {
		return repositories.Backup{}, nil, ErrNoDataDir
	}
	dir := filepath.Join(s.deps.DataDir, "backups")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return repositories.Backup{}, nil, err
	}
	stamp := "luncur-" + s.deps.Now().UTC().Format("20060102-150405")
	name := stamp + ".tar.gz"
	path := filepath.Join(dir, name)
	for i := 2; ; i++ {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			break
		}
		name = fmt.Sprintf("%s-%d.tar.gz", stamp, i)
		path = filepath.Join(dir, name)
	}

	var warnings []string
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return repositories.Backup{}, nil, err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	var members []string
	addMember := func(name string, b []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(b)), ModTime: s.deps.Now().UTC()}); err != nil {
			return err
		}
		if _, err := tw.Write(b); err != nil {
			return err
		}
		members = append(members, name)
		return nil
	}
	fail := func(err error) (repositories.Backup, []string, error) {
		_ = tw.Close()
		_ = gz.Close()
		_ = f.Close()
		_ = os.Remove(path)
		return repositories.Backup{}, warnings, err
	}

	dbTmp := filepath.Join(dir, ".snapshot-"+name+".db")
	defer os.Remove(dbTmp)
	if err := s.deps.Repository.SnapshotDatabase(ctx, dbTmp); err != nil {
		return fail(err)
	}
	dbBytes, err := os.ReadFile(dbTmp)
	if err != nil {
		return fail(err)
	}
	if err := addMember("luncur.db", dbBytes); err != nil {
		return fail(err)
	}

	if s.deps.SecretKeyPath != "" {
		if kb, err := os.ReadFile(s.deps.SecretKeyPath); err == nil {
			if err := addMember("luncur.key", kb); err != nil {
				return fail(err)
			}
		} else {
			warnings = append(warnings, fmt.Sprintf("sealer key unreadable: %v", err))
		}
	}

	if s.deps.Data != nil {
		if addons, err := s.deps.Data.AllAddons(ctx); err != nil {
			warnings = append(warnings, fmt.Sprintf("list addons: %v", err))
		} else if len(addons) > 0 && s.pod() == nil {
			warnings = append(warnings, "addon dumps skipped: kubernetes exec unavailable")
		} else {
			for _, ad := range addons {
				data, member, err := s.DumpAddon(ctx, ad)
				if err != nil {
					warnings = append(warnings, fmt.Sprintf("addon %s: %v", ad.Name, err))
					continue
				}
				if err := addMember(member, data); err != nil {
					return fail(err)
				}
			}
		}
	}

	manifest, err := json.MarshalIndent(map[string]any{
		"created_at": s.deps.Now().UTC().Format(time.RFC3339),
		"warnings":   warnings,
		"members":    members,
	}, "", "  ")
	if err != nil {
		return fail(err)
	}
	if err := addMember("manifest.json", manifest); err != nil {
		return fail(err)
	}
	if err := tw.Close(); err != nil {
		return fail(err)
	}
	if err := gz.Close(); err != nil {
		return fail(err)
	}
	if err := f.Close(); err != nil {
		return fail(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return repositories.Backup{}, warnings, err
	}

	uploaded := false
	if upload {
		switch err := s.uploadBackup(ctx, path); {
		case err == nil:
			uploaded = true
		case errors.Is(err, errNoS3):
		default:
			warnings = append(warnings, fmt.Sprintf("s3 upload: %v", err))
		}
	}
	b, err := s.deps.Repository.Create(ctx, path, info.Size(), uploaded)
	if err != nil {
		return repositories.Backup{}, warnings, err
	}
	return b, warnings, nil
}

func (s *BackupManagementService) List(ctx context.Context) ([]repositories.Backup, error) {
	return s.deps.Repository.List(ctx)
}

func (s *BackupManagementService) ScheduledDue(ctx context.Context) (bool, error) {
	if s.deps.Data == nil {
		return false, nil
	}
	if v, err := s.deps.Data.Setting(ctx, "backup_schedule"); err != nil || v != "daily" {
		return false, nil
	}
	rows, err := s.deps.Repository.List(ctx)
	if err != nil {
		return false, err
	}
	if len(rows) > 0 {
		if last, err := time.Parse("2006-01-02 15:04:05", rows[0].CreatedAt); err == nil &&
			s.deps.Now().UTC().Sub(last) < 24*time.Hour {
			return false, nil
		}
	}
	return true, nil
}

func (s *BackupManagementService) Prune(ctx context.Context) (int, error) {
	keep := 7
	if s.deps.Data != nil {
		if v, err := s.deps.Data.Setting(ctx, "backup_keep"); err == nil {
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				keep = n
			}
		}
	}
	rows, err := s.deps.Repository.List(ctx)
	if err != nil {
		return 0, err
	}
	if len(rows) <= keep {
		return 0, nil
	}
	cl, prefix, s3Err := s.s3Client(ctx)
	removed := 0
	for _, b := range rows[keep:] {
		if err := os.Remove(b.Path); err != nil && !os.IsNotExist(err) {
			log.Printf("prune backup %d: %v", b.ID, err)
		}
		if b.Uploaded && s3Err == nil {
			if err := cl.Delete(ctx, prefix+"/"+filepath.Base(b.Path)); err != nil {
				log.Printf("prune remote backup %d: %v", b.ID, err)
			}
		}
		if err := s.deps.Repository.Delete(ctx, b.ID); err != nil {
			return removed, err
		}
		removed++
	}
	return removed, nil
}

func (s *BackupManagementService) AddonNamespace(ctx context.Context, ad repositories.Addon) (string, error) {
	if s.deps.Data == nil {
		return "", fmt.Errorf("backup data store unavailable")
	}
	if ad.EnvironmentID != 0 {
		env, err := s.deps.Data.EnvironmentByID(ctx, ad.EnvironmentID)
		if err != nil {
			return "", err
		}
		return env.Namespace, nil
	}
	p, err := s.deps.Data.ProjectByID(ctx, ad.ProjectID)
	if err != nil {
		return "", err
	}
	return p.Namespace, nil
}

func (s *BackupManagementService) pod() PodExecutor {
	if s.deps.Pod == nil {
		return nil
	}
	return s.deps.Pod()
}

func (s *BackupManagementService) DumpAddon(ctx context.Context, ad repositories.Addon) ([]byte, string, error) {
	if s.deps.Data == nil {
		return nil, "", fmt.Errorf("backup data store unavailable")
	}
	p, err := s.deps.Data.ProjectByID(ctx, ad.ProjectID)
	if err != nil {
		return nil, "", err
	}
	ns, err := s.AddonNamespace(ctx, ad)
	if err != nil {
		return nil, "", err
	}
	exec := s.pod()
	if exec == nil {
		return nil, "", fmt.Errorf("kubernetes exec unavailable")
	}
	pod := "addon-" + ad.Name + "-0"
	var cmd []string
	var member string
	switch ad.Type {
	case "postgres":
		cmd = []string{"sh", "-c", `PGPASSWORD="$POSTGRES_PASSWORD" pg_dump -U "$POSTGRES_USER" -Fc "$POSTGRES_DB"`}
		member = fmt.Sprintf("addons/%s-%s.pgdump", p.Name, ad.Name)
	case "redis":
		cmd = []string{"sh", "-c", `redis-cli -a "$REDIS_PASSWORD" --no-auth-warning SAVE >/dev/null && cat /data/dump.rdb`}
		member = fmt.Sprintf("addons/%s-%s.rdb", p.Name, ad.Name)
	default:
		return nil, "", fmt.Errorf("unknown addon type %q", ad.Type)
	}
	var out, errBuf bytes.Buffer
	dctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := exec.ExecPod(dctx, ns, pod, ad.Type, cmd, nil, &out, &errBuf); err != nil {
		return nil, "", fmt.Errorf("%v: %s", err, strings.TrimSpace(errBuf.String()))
	}
	return out.Bytes(), member, nil
}

func (s *BackupManagementService) RestoreAddon(ctx context.Context, ad repositories.Addon, dump []byte) error {
	var cmd []string
	switch ad.Type {
	case "postgres":
		cmd = []string{"sh", "-c", `PGPASSWORD="$POSTGRES_PASSWORD" pg_restore -U "$POSTGRES_USER" -d "$POSTGRES_DB" --clean --if-exists --no-owner`}
	case "redis":
		cmd = []string{"sh", "-c", `cat > /data/dump.rdb && redis-cli -a "$REDIS_PASSWORD" --no-auth-warning DEBUG RELOAD NOSAVE`}
	default:
		return ErrRestoreUnsupported
	}
	ns, err := s.AddonNamespace(ctx, ad)
	if err != nil {
		return err
	}
	exec := s.pod()
	if exec == nil {
		return fmt.Errorf("kubernetes exec unavailable")
	}
	pod := "addon-" + ad.Name + "-0"
	dctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var errBuf bytes.Buffer
	if err := exec.ExecPod(dctx, ns, pod, ad.Type, cmd, bytes.NewReader(dump), io.Discard, &errBuf); err != nil {
		return fmt.Errorf("%v: %s", err, strings.TrimSpace(errBuf.String()))
	}
	return nil
}

func (s *BackupManagementService) s3Client(ctx context.Context) (*s3.Client, string, error) {
	if s.deps.Data == nil {
		return nil, "", errNoS3
	}
	endpoint, err := s.deps.Data.Setting(ctx, "backup_s3_endpoint")
	if err != nil || endpoint == "" {
		return nil, "", errNoS3
	}
	bucket, err := s.deps.Data.Setting(ctx, "backup_s3_bucket")
	if err != nil {
		return nil, "", fmt.Errorf("backup_s3_bucket not set")
	}
	access, err := s.deps.Data.Setting(ctx, "backup_s3_access_key")
	if err != nil {
		return nil, "", fmt.Errorf("backup_s3_access_key not set")
	}
	if s.deps.Secrets == nil {
		return nil, "", errNoS3
	}
	secretKey, err := s.deps.Secrets.ReadSecret("backup_s3_secret_key")
	if err != nil {
		return nil, "", fmt.Errorf("backup_s3_secret_key: %w", err)
	}
	prefix := "luncur"
	if v, err := s.deps.Data.Setting(ctx, "backup_s3_prefix"); err == nil && v != "" {
		prefix = v
	}
	return &s3.Client{Endpoint: endpoint, Bucket: bucket, AccessKey: access, SecretKey: secretKey}, prefix, nil
}

func (s *BackupManagementService) uploadBackup(ctx context.Context, path string) error {
	cl, prefix, err := s.s3Client(ctx)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	return cl.Put(ctx, prefix+"/"+filepath.Base(path), f, info.Size())
}

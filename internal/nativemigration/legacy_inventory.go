package nativemigration

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// LegacyInventory is a bounded, read-only compatibility report from an
// independently created SQLite backup. It is not an import format: Kubernetes
// remains the source of truth for live workload migration.
type LegacyInventory struct {
	Version      int                 `json:"version"`
	Projects     []LegacyProject     `json:"projects"`
	Environments []LegacyEnvironment `json:"environments"`
	Applications []LegacyApplication `json:"applications"`
	Deployments  []LegacyDeployment  `json:"deployments,omitempty"`
	History      LegacyHistoryCounts `json:"historyCounts"`
	Warnings     []string            `json:"warnings"`
}

type LegacyProject struct {
	ID                    int64  `json:"id"`
	Name                  string `json:"name"`
	Namespace             string `json:"namespace"`
	GPUQuota              int64  `json:"gpuQuota"`
	CPUQuotaMilli         int64  `json:"cpuQuotaMilli"`
	MemoryQuotaMB         int64  `json:"memoryQuotaMB"`
	Members               int64  `json:"memberCount"`
	Addons                int64  `json:"addonCount"`
	Pipelines             int64  `json:"pipelineCount"`
	ExternalObjectStorage bool   `json:"externalObjectStorage"`
}

type LegacyEnvironment struct {
	ID        int64  `json:"id"`
	ProjectID int64  `json:"projectID"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	Default   bool   `json:"default"`
}

type LegacyApplication struct {
	ID                   int64    `json:"id"`
	ProjectID            int64    `json:"projectID"`
	EnvironmentID        int64    `json:"environmentID"`
	Name                 string   `json:"name"`
	Namespace            string   `json:"namespace"`
	Kind                 string   `json:"kind"`
	SourceType           string   `json:"sourceType"`
	LatestStatus         string   `json:"latestDeploymentStatus,omitempty"`
	DeploymentCount      int64    `json:"deploymentCount"`
	EnvironmentVariables int64    `json:"environmentVariableCount"`
	DomainCount          int64    `json:"domainCount"`
	VolumeCount          int64    `json:"volumeCount"`
	AddonCount           int64    `json:"addonAttachmentCount"`
	OverrideCount        int64    `json:"overrideCount"`
	JobRunCount          int64    `json:"jobRunCount"`
	Port                 int64    `json:"port"`
	Replicas             int64    `json:"replicas"`
	CPUMilli             int64    `json:"cpuMilli"`
	MemoryMB             int64    `json:"memoryMB"`
	AutoscaleMin         int64    `json:"autoscaleMin"`
	AutoscaleMax         int64    `json:"autoscaleMax"`
	AutoscaleCPU         int64    `json:"autoscaleCPU"`
	Internal             bool     `json:"internal"`
	Suspended            bool     `json:"suspended"`
	HealthConfigured     bool     `json:"healthConfigured"`
	ScheduleConfigured   bool     `json:"scheduleConfigured"`
	GPUCount             int64    `json:"gpuCount"`
	Nodes                int64    `json:"nodes"`
	Ejected              bool     `json:"ejected"`
	Webhook              bool     `json:"webhookConfigured"`
	InjectS3             bool     `json:"injectS3"`
	Review               []string `json:"review"`
}

// LegacyDeployment intentionally excludes the raw image reference, actor,
// log path, arbitrary strings and every credential. Digest is only a hash
// parsed from an already digest-pinned reference, never a hash of a secret.
type LegacyDeployment struct {
	AppID     int64  `json:"appID"`
	Sequence  int64  `json:"sequence"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt"`
	Digest    string `json:"imageDigest,omitempty"`
	Rollback  bool   `json:"rollback"`
}

type LegacyHistoryCounts struct {
	Deployments  int64 `json:"deployments"`
	AuditEntries int64 `json:"auditEntries"`
	JobRuns      int64 `json:"jobRuns"`
	PipelineRuns int64 `json:"pipelineRuns"`
	Backups      int64 `json:"backups"`
	UptimeChecks int64 `json:"uptimeChecks"`
	StatusPages  int64 `json:"statusPages"`
}

// ReadLegacyInventory requires a standalone backup created by the SQLite
// backup API (or equivalent consistent offline copy). immutable=1 prevents
// SQLite from creating journal/SHM files or upgrading the source schema.
// Never point this command at the live legacy database.
func ReadLegacyInventory(ctx context.Context, snapshot string, maxRecords int, includeHistory bool) (LegacyInventory, error) {
	var result LegacyInventory
	if snapshot == "" || maxRecords < 1 || maxRecords > 100000 {
		return result, fmt.Errorf("snapshot path and record limit 1–100000 required")
	}
	abs, err := filepath.Abs(snapshot)
	if err != nil {
		return result, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return result, fmt.Errorf("resolve SQLite backup: %w", err)
	}
	before, err := standaloneSnapshot(abs)
	if err != nil {
		return result, err
	}
	// A Windows drive path needs the leading slash for a valid file:// URI.
	path := filepath.ToSlash(abs)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	uri := (&url.URL{Scheme: "file", Path: path}).String() + "?mode=ro&immutable=1"
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return result, fmt.Errorf("open read-only SQLite backup: %w", err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	result, err = ReadLegacyInventoryDB(ctx, db, maxRecords, includeHistory)
	if err != nil {
		return LegacyInventory{}, err
	}
	after, err := standaloneSnapshot(abs)
	if err != nil {
		return LegacyInventory{}, err
	}
	if !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return LegacyInventory{}, fmt.Errorf("SQLite backup changed during inventory; use a consistent standalone backup")
	}
	return result, nil
}

// ReadLegacyInventoryDB takes a consistent read-only metadata snapshot using
// an already-open legacy database handle. Unlike the file-based CLI command,
// this observes the running database including committed WAL changes. It is
// not a backup, does not change schema or data, and must not be considered
// evidence of workload, data, or routing readiness.
func ReadLegacyInventoryDB(ctx context.Context, db *sql.DB, maxRecords int, includeHistory bool) (LegacyInventory, error) {
	if db == nil || maxRecords < 1 || maxRecords > 100000 {
		return LegacyInventory{}, fmt.Errorf("database and record limit 1–100000 required")
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return LegacyInventory{}, fmt.Errorf("read legacy metadata: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result := LegacyInventory{
		Version: 1, Projects: []LegacyProject{}, Environments: []LegacyEnvironment{},
		Applications: []LegacyApplication{},
		Warnings: []string{
			"Inventory is metadata only; it does not decrypt, export, or reconcile environment values, credentials, user identities or raw logs.",
			"Review all project/environment mappings, saved-but-unreleased configuration, policy, external services and historical records with their owners; never auto-provision tenant permissions from this report.",
			"Read actual Kubernetes workloads and use an individual migration plan before staging. This report does not establish cutover readiness.",
		},
	}
	limit := maxRecords + 1
	if err := inventoryProjects(ctx, tx, &result, limit); err != nil {
		return LegacyInventory{}, err
	}
	if err := inventoryEnvironments(ctx, tx, &result, limit); err != nil {
		return LegacyInventory{}, err
	}
	if err := inventoryApps(ctx, tx, &result, limit); err != nil {
		return LegacyInventory{}, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM deployments), (SELECT count(*) FROM audit_log),
		(SELECT count(*) FROM job_runs), (SELECT count(*) FROM pipeline_runs), (SELECT count(*) FROM backups),
		(SELECT count(*) FROM uptime_checks), (SELECT count(*) FROM status_pages)`).Scan(
		&result.History.Deployments, &result.History.AuditEntries, &result.History.JobRuns, &result.History.PipelineRuns,
		&result.History.Backups, &result.History.UptimeChecks, &result.History.StatusPages); err != nil {
		return LegacyInventory{}, fmt.Errorf("read legacy history counts (requires current legacy schema): %w", err)
	}
	if includeHistory {
		if err := inventoryHistory(ctx, tx, &result, limit); err != nil {
			return LegacyInventory{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return LegacyInventory{}, err
	}
	return result, nil
}

func standaloneSnapshot(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, fmt.Errorf("existing non-empty regular SQLite backup required")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			return nil, fmt.Errorf("SQLite sidecar %s present or unreadable; create a standalone backup first", suffix)
		}
	}
	return info, nil
}

func inventoryRows(ctx context.Context, tx *sql.Tx, query string, limit int, scan func(*sql.Rows) error) error {
	rows, err := tx.QueryContext(ctx, query, limit)
	if err != nil {
		return fmt.Errorf("read legacy backup (requires current legacy schema): %w", err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		n++
		if n >= limit {
			return fmt.Errorf("legacy inventory exceeds record limit; increase --max-records rather than silently truncating")
		}
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

func inventoryProjects(ctx context.Context, tx *sql.Tx, out *LegacyInventory, limit int) error {
	return inventoryRows(ctx, tx, `SELECT p.id,p.name,p.k8s_namespace,p.gpu_quota,p.cpu_quota_milli,p.mem_quota_mb,
		(SELECT count(*) FROM project_members WHERE project_id=p.id),
		(SELECT count(*) FROM addons WHERE project_id=p.id),
		(SELECT count(*) FROM pipelines WHERE project_id=p.id),
		EXISTS(SELECT 1 FROM project_s3 WHERE project_id=p.id)
		FROM projects p ORDER BY p.id LIMIT ?`, limit, func(rows *sql.Rows) error {
		var p LegacyProject
		if err := rows.Scan(&p.ID, &p.Name, &p.Namespace, &p.GPUQuota, &p.CPUQuotaMilli, &p.MemoryQuotaMB, &p.Members, &p.Addons, &p.Pipelines, &p.ExternalObjectStorage); err != nil {
			return err
		}
		out.Projects = append(out.Projects, p)
		return nil
	})
}

func inventoryEnvironments(ctx context.Context, tx *sql.Tx, out *LegacyInventory, limit int) error {
	return inventoryRows(ctx, tx, `SELECT id,project_id,name,k8s_namespace,kind,is_default FROM environments ORDER BY id LIMIT ?`, limit, func(rows *sql.Rows) error {
		var e LegacyEnvironment
		if err := rows.Scan(&e.ID, &e.ProjectID, &e.Name, &e.Namespace, &e.Kind, &e.Default); err != nil {
			return err
		}
		out.Environments = append(out.Environments, e)
		return nil
	})
}

func inventoryApps(ctx context.Context, tx *sql.Tx, out *LegacyInventory, limit int) error {
	return inventoryRows(ctx, tx, `SELECT a.id,a.project_id,a.environment_id,a.name,COALESCE(e.k8s_namespace,p.k8s_namespace,''),
		a.kind,a.source_type,COALESCE((SELECT status FROM deployments WHERE app_id=a.id ORDER BY rowid DESC LIMIT 1),''),
		(SELECT count(*) FROM deployments WHERE app_id=a.id),(SELECT count(*) FROM env_vars WHERE app_id=a.id),
		(SELECT count(*) FROM domains WHERE app_id=a.id),(SELECT count(*) FROM volumes WHERE app_id=a.id),
		(SELECT count(*) FROM addon_attachments WHERE app_id=a.id),(SELECT count(*) FROM overrides WHERE app_id=a.id),
		(SELECT count(*) FROM job_runs WHERE app_id=a.id),a.port,a.replicas,a.cpu_milli,a.memory_mb,
		a.autoscale_min,a.autoscale_max,a.autoscale_cpu,a.internal,a.suspended,length(a.health_path)>0,length(a.schedule)>0,
		a.gpu_count,a.nodes,a.ejected,a.webhook_secret IS NOT NULL,a.inject_s3,
		e.kind, e.project_id
		FROM apps a LEFT JOIN projects p ON p.id=a.project_id LEFT JOIN environments e ON e.id=a.environment_id
		ORDER BY a.id LIMIT ?`, limit, func(rows *sql.Rows) error {
		var a LegacyApplication
		var envKind sql.NullString
		var envProject sql.NullInt64
		if err := rows.Scan(&a.ID, &a.ProjectID, &a.EnvironmentID, &a.Name, &a.Namespace, &a.Kind, &a.SourceType, &a.LatestStatus,
			&a.DeploymentCount, &a.EnvironmentVariables, &a.DomainCount, &a.VolumeCount, &a.AddonCount, &a.OverrideCount,
			&a.JobRunCount, &a.Port, &a.Replicas, &a.CPUMilli, &a.MemoryMB, &a.AutoscaleMin, &a.AutoscaleMax, &a.AutoscaleCPU,
			&a.Internal, &a.Suspended, &a.HealthConfigured, &a.ScheduleConfigured, &a.GPUCount, &a.Nodes, &a.Ejected, &a.Webhook, &a.InjectS3, &envKind, &envProject); err != nil {
			return err
		}
		a.Review = []string{}
		if a.Namespace == "" || a.EnvironmentID != 0 && (!envProject.Valid || envProject.Int64 != a.ProjectID) {
			a.Review = append(a.Review, "missing or inconsistent project/environment mapping")
		}
		if envKind.String == "preview" {
			a.Review = append(a.Review, "ephemeral preview environment: decide whether to migrate")
		}
		switch a.Kind {
		case "web", "worker", "cron":
		default:
			a.Review = append(a.Review, "workload kind requires explicit native compatibility review")
		}
		if a.LatestStatus != "live" {
			a.Review = append(a.Review, "latest deployment is not live; check actual cluster and saved-but-unreleased settings")
		}
		if a.Ejected || a.OverrideCount > 0 {
			a.Review = append(a.Review, "custom YAML/ejected application requires manual mapping")
		}
		if a.EnvironmentVariables > 0 || a.InjectS3 || a.AddonCount > 0 {
			a.Review = append(a.Review, "reconcile saved environment, secret references and external dependencies without exposing values")
		}
		if a.DomainCount > 0 {
			a.Review = append(a.Review, "review public routing and TLS before cutover")
		}
		if a.VolumeCount > 0 {
			a.Review = append(a.Review, "verify independent data backup and restore")
		}
		if a.Webhook || a.SourceType == "git" {
			a.Review = append(a.Review, "provision build and trigger policy independently")
		}
		if a.GPUCount > 0 {
			a.Review = append(a.Review, "validate NVIDIA quota, runtime and hardware")
		}
		if a.Nodes > 1 {
			a.Review = append(a.Review, "distributed execution requires explicit migration")
		}
		out.Applications = append(out.Applications, a)
		return nil
	})
}

func inventoryHistory(ctx context.Context, tx *sql.Tx, out *LegacyInventory, limit int) error {
	return inventoryRows(ctx, tx, `SELECT app_id,seq,status,created_at,COALESCE(image_ref,''),rolled_back_from IS NOT NULL
		FROM deployments ORDER BY app_id,seq,rowid LIMIT ?`, limit, func(rows *sql.Rows) error {
		var d LegacyDeployment
		var image string
		if err := rows.Scan(&d.AppID, &d.Sequence, &d.Status, &d.CreatedAt, &image, &d.Rollback); err != nil {
			return err
		}
		if digestImage.MatchString(image) {
			d.Digest = strings.SplitN(image, "@", 2)[1]
		}
		out.Deployments = append(out.Deployments, d)
		return nil
	})
}

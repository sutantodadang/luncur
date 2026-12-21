// Package store persists luncur's control-plane metadata in SQLite.
// Cluster state itself lives in K3s (etcd); this DB holds users, apps,
// deploy history, and overrides.
package store

import (
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"strings"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schemaSQL string

type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the SQLite DB at path and applies the
// schema. Safe to call repeatedly on the same file.
func Open(path string) (*Store, error) {
	// ponytail: real filesystem paths never contain '?'; a full URL-escape
	// of path is unnecessary — reject the one character that would break
	// the DSN query string below.
	if strings.Contains(path, "?") {
		return nil, fmt.Errorf("db path may not contain '?'")
	}
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// modernc sqlite is single-writer; avoid SQLITE_BUSY churn.
	db.SetMaxOpenConns(1)
	if _, err := db.Exec(schemaSQL); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := seedNetworkIsolation(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("seed network_isolation: %w", err)
	}
	return &Store{db: db}, nil
}

// seedNetworkIsolation seeds the network_isolation setting once, per
// install: fresh installs (no projects yet) get isolation on; existing
// installs stay off so an upgrade never changes live traffic — the admin
// opts in from Settings. Runs after both schema.sql and migrate() so the
// settings and projects tables are guaranteed to exist.
func seedNetworkIsolation(db *sql.DB) error {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM settings WHERE key = 'network_isolation'`).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	var projects int
	if err := db.QueryRow(`SELECT count(*) FROM projects`).Scan(&projects); err != nil {
		return err
	}
	value := "off"
	if projects == 0 {
		value = "on"
	}
	_, err := db.Exec(`INSERT INTO settings (key, value) VALUES ('network_isolation', ?)`, value)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

// DB exposes the raw handle for queries owned by sibling files/plans.
func (s *Store) DB() *sql.DB { return s.db }

// migrate adds columns introduced after a table first shipped; schema.sql
// only creates missing tables, so pre-existing DBs need explicit ALTERs.
func migrate(db *sql.DB) error {
	for _, col := range []struct{ table, name, ddl string }{
		{"api_tokens", "expires_at", `ALTER TABLE api_tokens ADD COLUMN expires_at TEXT`},
		{"domains", "cert_status", `ALTER TABLE domains ADD COLUMN cert_status TEXT NOT NULL DEFAULT 'none'`},
		{"domains", "cert_error", `ALTER TABLE domains ADD COLUMN cert_error TEXT NOT NULL DEFAULT ''`},
		{"domains", "cert_expires_at", `ALTER TABLE domains ADD COLUMN cert_expires_at TEXT NOT NULL DEFAULT ''`},
		{"domains", "cert_failures", `ALTER TABLE domains ADD COLUMN cert_failures INTEGER NOT NULL DEFAULT 0`},
		{"domains", "cert_retry_at", `ALTER TABLE domains ADD COLUMN cert_retry_at INTEGER NOT NULL DEFAULT 0`},
		{"deployments", "rolled_back_from", `ALTER TABLE deployments ADD COLUMN rolled_back_from INTEGER`},
		{"deployments", "seq", `ALTER TABLE deployments ADD COLUMN seq INTEGER NOT NULL DEFAULT 0`},
		{"invites", "created_by", `ALTER TABLE invites ADD COLUMN created_by INTEGER`},
		{"invites", "used_by", `ALTER TABLE invites ADD COLUMN used_by INTEGER`},
		{"invites", "used_at", `ALTER TABLE invites ADD COLUMN used_at TEXT`},
		{"apps", "ejected", `ALTER TABLE apps ADD COLUMN ejected INTEGER NOT NULL DEFAULT 0`},
		{"apps", "cpu_milli", `ALTER TABLE apps ADD COLUMN cpu_milli INTEGER NOT NULL DEFAULT 0`},
		{"apps", "memory_mb", `ALTER TABLE apps ADD COLUMN memory_mb INTEGER NOT NULL DEFAULT 0`},
		{"apps", "health_path", `ALTER TABLE apps ADD COLUMN health_path TEXT NOT NULL DEFAULT ''`},
		{"apps", "kind", `ALTER TABLE apps ADD COLUMN kind TEXT NOT NULL DEFAULT 'web'`},
		{"apps", "schedule", `ALTER TABLE apps ADD COLUMN schedule TEXT NOT NULL DEFAULT ''`},
		{"apps", "webhook_secret", `ALTER TABLE apps ADD COLUMN webhook_secret BLOB`},
		{"apps", "build_path", `ALTER TABLE apps ADD COLUMN build_path TEXT NOT NULL DEFAULT ''`},
		{"apps", "internal", `ALTER TABLE apps ADD COLUMN internal INTEGER NOT NULL DEFAULT 0`},
		{"apps", "gpu_count", `ALTER TABLE apps ADD COLUMN gpu_count INTEGER NOT NULL DEFAULT 0`},
		{"apps", "inject_s3", `ALTER TABLE apps ADD COLUMN inject_s3 INTEGER NOT NULL DEFAULT 0`},
		{"apps", "model_source", `ALTER TABLE apps ADD COLUMN model_source TEXT NOT NULL DEFAULT ''`},
		{"apps", "runtime", `ALTER TABLE apps ADD COLUMN runtime TEXT NOT NULL DEFAULT ''`},
		{"apps", "nodes", `ALTER TABLE apps ADD COLUMN nodes INTEGER NOT NULL DEFAULT 1`},
		{"apps", "framework", `ALTER TABLE apps ADD COLUMN framework TEXT NOT NULL DEFAULT ''`},
		{"apps", "autoscale_min", `ALTER TABLE apps ADD COLUMN autoscale_min INTEGER NOT NULL DEFAULT 0`},
		{"apps", "autoscale_max", `ALTER TABLE apps ADD COLUMN autoscale_max INTEGER NOT NULL DEFAULT 0`},
		{"apps", "autoscale_cpu", `ALTER TABLE apps ADD COLUMN autoscale_cpu INTEGER NOT NULL DEFAULT 0`},
		{"apps", "suspended", `ALTER TABLE apps ADD COLUMN suspended INTEGER NOT NULL DEFAULT 0`},
		{"apps", "environment_id", `ALTER TABLE apps ADD COLUMN environment_id INTEGER NOT NULL DEFAULT 0`},
		{"addons", "environment_id", `ALTER TABLE addons ADD COLUMN environment_id INTEGER NOT NULL DEFAULT 0`},
		{"job_runs", "nodes", `ALTER TABLE job_runs ADD COLUMN nodes INTEGER NOT NULL DEFAULT 1`},
		{"job_runs", "framework", `ALTER TABLE job_runs ADD COLUMN framework TEXT NOT NULL DEFAULT ''`},
		{"gpu_instances", "external_ref", `ALTER TABLE gpu_instances ADD COLUMN external_ref TEXT NOT NULL DEFAULT ''`},
		{"projects", "gpu_quota", `ALTER TABLE projects ADD COLUMN gpu_quota INTEGER NOT NULL DEFAULT 0`},
		{"projects", "cpu_quota_milli", `ALTER TABLE projects ADD COLUMN cpu_quota_milli INTEGER NOT NULL DEFAULT 0`},
		{"projects", "mem_quota_mb", `ALTER TABLE projects ADD COLUMN mem_quota_mb INTEGER NOT NULL DEFAULT 0`},
		// default_env/preview_base_env must land here, before
		// backfillEnvironments below runs (it writes both columns) — see the
		// ALTER-loop-before-backfill ordering note on that call.
		{"projects", "default_env", `ALTER TABLE projects ADD COLUMN default_env TEXT NOT NULL DEFAULT 'production'`},
		{"projects", "preview_base_env", `ALTER TABLE projects ADD COLUMN preview_base_env TEXT NOT NULL DEFAULT 'develop'`},
		{"projects", "webhook_secret", `ALTER TABLE projects ADD COLUMN webhook_secret BLOB`},
	} {
		var n int
		if err := db.QueryRow(
			`SELECT count(*) FROM pragma_table_info(?) WHERE name = ?`, col.table, col.name,
		).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := db.Exec(col.ddl); err != nil {
				return err
			}
		}
	}

	// Rebuilds apps' uniqueness constraint from project-wide to
	// environment-scoped; must run after the ALTER loop above (it depends
	// on the environment_id column already existing).
	if err := migrateAppsUniqueScope(db); err != nil {
		return fmt.Errorf("migrate apps unique scope: %w", err)
	}

	// schema.sql's CREATE TABLE IF NOT EXISTS already creates this table on
	// every Open (it runs unconditionally before migrate), but an explicit
	// exec here mirrors the deployments-index precedent below and makes the
	// legacy-DB path self-evident without relying on Open's call order.
	if _, err := db.Exec(`
CREATE TABLE IF NOT EXISTS environments (
  id              INTEGER PRIMARY KEY,
  project_id      INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  name            TEXT NOT NULL,
  k8s_namespace   TEXT NOT NULL,
  kind            TEXT NOT NULL DEFAULT 'standing' CHECK (kind IN ('standing','preview')),
  is_default      INTEGER NOT NULL DEFAULT 0,
  base_branch     TEXT NOT NULL DEFAULT '',
  source_branch   TEXT NOT NULL DEFAULT '',
  last_active_at  TEXT NOT NULL DEFAULT (datetime('now')),
  created_at      TEXT NOT NULL DEFAULT (datetime('now')),
  UNIQUE (project_id, name)
)`); err != nil {
		return fmt.Errorf("create environments table: %w", err)
	}

	if err := backfillEnvironments(db); err != nil {
		return fmt.Errorf("backfill environments: %w", err)
	}

	if err := backfillGPUExternalRef(db); err != nil {
		return fmt.Errorf("backfill gpu_instances.external_ref: %w", err)
	}

	// Backfill per-app seq for rows written before the column existed:
	// position within the app's history ordered by id. Guarded by
	// `WHERE seq = 0` so it's a no-op once every row has a real seq (new
	// rows are always inserted with seq >= 1 by CreateDeployment) — safe to
	// run unconditionally on every Open.
	if _, err := db.Exec(`
		UPDATE deployments SET seq = (
			SELECT COUNT(*) FROM deployments d2
			WHERE d2.app_id = deployments.app_id AND d2.id <= deployments.id
		) WHERE seq = 0`); err != nil {
		return fmt.Errorf("backfill deployments.seq: %w", err)
	}
	// Migrating deployments.id from INTEGER to TEXT (nanoid) rebuilds the
	// whole table, so it runs after the ALTER loop and seq backfill above —
	// both depend on the legacy INTEGER id's natural ordering and on
	// columns (seq, rolled_back_from) that must already exist by this
	// point.
	if err := migrateDeploymentIDsToText(db); err != nil {
		return fmt.Errorf("migrate deployment ids to text: %w", err)
	}

	if err := migrateAddonTypes(db); err != nil {
		return fmt.Errorf("migrate addon types: %w", err)
	}

	if err := migrateMemberRoles(db); err != nil {
		return fmt.Errorf("migrate member roles: %w", err)
	}

	// Created here rather than in schema.sql: schema.sql's CREATE TABLE IF
	// NOT EXISTS is a no-op on a pre-existing deployments table, so a
	// standalone CREATE INDEX there would run (and fail on the missing
	// column) before the ALTER above ever adds it on a legacy DB. Also
	// re-creates the index dropped along with the old table by
	// migrateDeploymentIDsToText, above.
	if _, err := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_deployments_app_seq ON deployments(app_id, seq)`); err != nil {
		return fmt.Errorf("create deployments seq index: %w", err)
	}
	return nil
}

// backfillGPUExternalRef copies pre-A2 integer contract ids into the string
// external_ref column. Idempotent: only touches rows where external_ref = ”.
func backfillGPUExternalRef(db *sql.DB) error {
	_, err := db.Exec(`UPDATE gpu_instances SET external_ref = CAST(external_id AS TEXT) WHERE external_ref = '' AND external_id != 0`)
	return err
}

// backfillEnvironments seeds a production/develop/staging environment set
// for every project that predates the environments table (i.e. has no
// environments row yet), re-parents that project's apps and addons into
// "production" (keeping its existing k8s_namespace so cluster objects don't
// move), and points the project's default_env/preview_base_env at the new
// rows. Idempotent: guarded per-project on an environments-row-count == 0
// check, so re-running only touches projects that are still bare.
func backfillEnvironments(db *sql.DB) error {
	rows, err := db.Query(`SELECT id, name, k8s_namespace FROM projects`)
	if err != nil {
		return err
	}
	type legacyProject struct {
		id        int64
		name      string
		namespace string
	}
	var projects []legacyProject
	for rows.Next() {
		var p legacyProject
		if err := rows.Scan(&p.id, &p.name, &p.namespace); err != nil {
			rows.Close()
			return err
		}
		projects = append(projects, p)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, p := range projects {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM environments WHERE project_id = ?`, p.id).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		if err := backfillProjectEnvironments(db, p.id, p.name, p.namespace); err != nil {
			return fmt.Errorf("project %d: %w", p.id, err)
		}
	}
	return nil
}

// backfillProjectEnvironments does the per-project work for
// backfillEnvironments: create production (keeping the project's existing
// namespace), re-parent its apps/addons, create develop/staging, and point
// the project's default_env/preview_base_env at production/develop.
func backfillProjectEnvironments(db *sql.DB, projectID int64, name, namespace string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	res, err := tx.Exec(
		`INSERT INTO environments (project_id, name, k8s_namespace, kind, is_default, base_branch)
		 VALUES (?, 'production', ?, 'standing', 1, 'main')`,
		projectID, namespace,
	)
	if err != nil {
		return fmt.Errorf("insert production env: %w", err)
	}
	prodID, err := res.LastInsertId()
	if err != nil {
		return err
	}

	if _, err := tx.Exec(`UPDATE apps SET environment_id = ? WHERE project_id = ? AND environment_id = 0`, prodID, projectID); err != nil {
		return fmt.Errorf("reparent apps: %w", err)
	}
	if _, err := tx.Exec(`UPDATE addons SET environment_id = ? WHERE project_id = ? AND environment_id = 0`, prodID, projectID); err != nil {
		return fmt.Errorf("reparent addons: %w", err)
	}

	for _, e := range [2]struct{ name, base string }{
		{"develop", "develop"},
		{"staging", "staging"},
	} {
		if _, err := tx.Exec(
			`INSERT INTO environments (project_id, name, k8s_namespace, kind, is_default, base_branch)
			 VALUES (?, ?, ?, 'standing', 0, ?)`,
			projectID, e.name, envNamespace(name, e.name), e.base,
		); err != nil {
			return fmt.Errorf("insert %s env: %w", e.name, err)
		}
	}

	if _, err := tx.Exec(`UPDATE projects SET default_env = 'production', preview_base_env = 'develop' WHERE id = ?`, projectID); err != nil {
		return fmt.Errorf("set project default/preview-base env: %w", err)
	}

	return tx.Commit()
}

// deploymentsTextSchema is the current deployments table shape (kept in sync
// with schema.sql's CREATE TABLE by hand — schema.sql itself can't be
// reused here since it's `CREATE TABLE IF NOT EXISTS`, a no-op mid-migration
// while the legacy `deployments` table still exists under that name).
const deploymentsTextSchema = `
CREATE TABLE deployments_new (
  id               TEXT PRIMARY KEY,
  app_id           INTEGER NOT NULL REFERENCES apps(id) ON DELETE CASCADE,
  seq              INTEGER NOT NULL DEFAULT 0,
  status           TEXT NOT NULL CHECK (status IN ('building','deploying','live','failed')),
  image_ref        TEXT,
  log_path         TEXT,
  created_by       INTEGER REFERENCES users(id) ON DELETE SET NULL,
  created_at       TEXT NOT NULL DEFAULT (datetime('now')),
  rolled_back_from TEXT
)`

// migrateDeploymentIDsToText rebuilds the deployments table so id (and
// rolled_back_from, which references another row's id) become opaque
// nanoids instead of the old global integer counter. Beta software, owner
// has approved a breaking change here: data is preserved, but every id is
// regenerated, and any build log/tarball already on disk under the old
// `<int>.log` / `<int>.tar.gz` names orphans (nothing references those
// paths by the old id anymore — see README).
//
// A single forward pass ordered by the legacy integer id assigns each row
// a fresh id and records old->new in a map; since rolled_back_from always
// points at an earlier (smaller) id, that mapping is always already known
// by the time a row needing it is processed.
func migrateDeploymentIDsToText(db *sql.DB) error {
	var idType string
	err := db.QueryRow(
		`SELECT type FROM pragma_table_info('deployments') WHERE name = 'id'`,
	).Scan(&idType)
	if errors.Is(err, sql.ErrNoRows) {
		// No deployments table at all yet (shouldn't happen post-schemaSQL,
		// but nothing to migrate either way).
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.EqualFold(idType, "INTEGER") {
		// Already TEXT (fresh DB, or already migrated) — nothing to do.
		return nil
	}

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	if _, err := tx.Exec(deploymentsTextSchema); err != nil {
		return fmt.Errorf("create deployments_new: %w", err)
	}

	rows, err := tx.Query(`
		SELECT id, app_id, seq, status, image_ref, log_path, created_by, created_at, rolled_back_from
		FROM deployments ORDER BY id ASC`)
	if err != nil {
		return fmt.Errorf("read legacy deployments: %w", err)
	}
	type legacyRow struct {
		oldID          int64
		appID          int64
		seq            int64
		status         string
		imageRef       sql.NullString
		logPath        sql.NullString
		createdBy      sql.NullInt64
		createdAt      string
		rolledBackFrom sql.NullInt64
	}
	var legacy []legacyRow
	for rows.Next() {
		var r legacyRow
		if err := rows.Scan(&r.oldID, &r.appID, &r.seq, &r.status, &r.imageRef, &r.logPath,
			&r.createdBy, &r.createdAt, &r.rolledBackFrom); err != nil {
			rows.Close()
			return fmt.Errorf("scan legacy deployment: %w", err)
		}
		legacy = append(legacy, r)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	oldToNew := make(map[int64]string, len(legacy))
	for _, r := range legacy {
		newID := NewID()
		for {
			// Astronomically unlikely, but a duplicate would silently drop a
			// row's identity — regenerate rather than risk it.
			dup := false
			for _, existing := range oldToNew {
				if existing == newID {
					dup = true
					break
				}
			}
			if !dup {
				break
			}
			newID = NewID()
		}
		oldToNew[r.oldID] = newID

		var rolledBackFrom any
		if r.rolledBackFrom.Valid {
			mapped, ok := oldToNew[r.rolledBackFrom.Int64]
			if !ok {
				// rolled_back_from pointed at a row this pass hasn't (and,
				// given ascending id order, never will) map — data
				// inconsistency in the legacy table. Drop the lineage
				// pointer rather than fail the whole migration.
				rolledBackFrom = nil
			} else {
				rolledBackFrom = mapped
			}
		}

		if _, err := tx.Exec(
			`INSERT INTO deployments_new (id, app_id, seq, status, image_ref, log_path, created_by, created_at, rolled_back_from)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			newID, r.appID, r.seq, r.status, r.imageRef, r.logPath, r.createdBy, r.createdAt, rolledBackFrom,
		); err != nil {
			return fmt.Errorf("insert migrated deployment: %w", err)
		}
	}

	if _, err := tx.Exec(`DROP TABLE deployments`); err != nil {
		return fmt.Errorf("drop legacy deployments: %w", err)
	}
	if _, err := tx.Exec(`ALTER TABLE deployments_new RENAME TO deployments`); err != nil {
		return fmt.Errorf("rename deployments_new: %w", err)
	}

	return tx.Commit()
}

// migrateAppsUniqueScope rebuilds the apps table when its uniqueness
// constraint still predates environments (UNIQUE(project_id, name)):
// environments let two apps share a name across environments within the
// same project (e.g. "api" standing in both production and develop), so the
// constraint must be scoped to (project_id, environment_id, name) instead.
// SQLite can't ALTER a table's UNIQUE constraint, so this is a copy-rename
// rebuild, same idiom as migrateAddonTypes; every dependent table (
// deployments, domains, env_vars, ...) keeps referencing the same app ids,
// which this rebuild preserves verbatim.
func migrateAppsUniqueScope(db *sql.DB) error {
	var tableSQL string
	err := db.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'apps'`,
	).Scan(&tableSQL)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.Contains(tableSQL, "UNIQUE (project_id, name)") {
		// Already migrated, or a fresh DB created straight from the
		// updated schema.sql.
		return nil
	}

	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		return err
	}
	defer db.Exec(`PRAGMA foreign_keys=ON`) //nolint:errcheck

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	if _, err := tx.Exec(`
CREATE TABLE apps_new (
  id            INTEGER PRIMARY KEY,
  project_id    INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  environment_id INTEGER NOT NULL DEFAULT 0,
  name          TEXT NOT NULL,
  source_type   TEXT NOT NULL CHECK (source_type IN ('tarball','git')),
  git_url       TEXT,
  git_branch    TEXT,
  git_token_enc BLOB,
  port          INTEGER NOT NULL DEFAULT 8080,
  replicas      INTEGER NOT NULL DEFAULT 1,
  cpu_milli     INTEGER NOT NULL DEFAULT 0,
  memory_mb     INTEGER NOT NULL DEFAULT 0,
  health_path   TEXT NOT NULL DEFAULT '',
  kind          TEXT NOT NULL DEFAULT 'web',
  schedule      TEXT NOT NULL DEFAULT '',
  webhook_secret BLOB,
  build_path    TEXT NOT NULL DEFAULT '',
  internal      INTEGER NOT NULL DEFAULT 0,
  gpu_count     INTEGER NOT NULL DEFAULT 0,
  inject_s3     INTEGER NOT NULL DEFAULT 0,
  model_source  TEXT NOT NULL DEFAULT '',
  runtime       TEXT NOT NULL DEFAULT '',
  nodes         INTEGER NOT NULL DEFAULT 1,
  framework     TEXT NOT NULL DEFAULT '',
  autoscale_min INTEGER NOT NULL DEFAULT 0,
  autoscale_max INTEGER NOT NULL DEFAULT 0,
  autoscale_cpu INTEGER NOT NULL DEFAULT 0,
  suspended     INTEGER NOT NULL DEFAULT 0,
  ejected       INTEGER NOT NULL DEFAULT 0,
  created_at    TEXT NOT NULL DEFAULT (datetime('now')),
  UNIQUE (project_id, environment_id, name)
)`); err != nil {
		return fmt.Errorf("create apps_new: %w", err)
	}
	// Every column is selected from the legacy table, not defaulted: the
	// ALTER loop above already added environment_id/ejected/... (with their
	// own defaults) before this rebuild runs, so any value already written
	// to them must survive.
	if _, err := tx.Exec(`
INSERT INTO apps_new (
  id, project_id, environment_id, name, source_type, git_url, git_branch,
  git_token_enc, port, replicas, cpu_milli, memory_mb, health_path, kind,
  schedule, webhook_secret, build_path, internal, gpu_count, inject_s3,
  model_source, runtime, nodes, framework, autoscale_min, autoscale_max,
  autoscale_cpu, suspended, ejected, created_at
)
SELECT
  id, project_id, environment_id, name, source_type, git_url, git_branch,
  git_token_enc, port, replicas, cpu_milli, memory_mb, health_path, kind,
  schedule, webhook_secret, build_path, internal, gpu_count, inject_s3,
  model_source, runtime, nodes, framework, autoscale_min, autoscale_max,
  autoscale_cpu, suspended, ejected, created_at
FROM apps`); err != nil {
		return fmt.Errorf("copy apps: %w", err)
	}
	if _, err := tx.Exec(`DROP TABLE apps`); err != nil {
		return fmt.Errorf("drop legacy apps: %w", err)
	}
	if _, err := tx.Exec(`ALTER TABLE apps_new RENAME TO apps`); err != nil {
		return fmt.Errorf("rename apps_new: %w", err)
	}
	return tx.Commit()
}

// migrateAddonTypes rebuilds the addons table when its CHECK constraint
// predates the minio/mlflow types. SQLite can't ALTER a CHECK, so this is a
// copy-rename rebuild; addon_attachments survives because ids are preserved
// (foreign_keys is toggled off around the swap).
func migrateAddonTypes(db *sql.DB) error {
	var tableSQL string
	err := db.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'addons'`,
	).Scan(&tableSQL)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if strings.Contains(tableSQL, "'minio'") {
		return nil
	}

	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		return err
	}
	defer db.Exec(`PRAGMA foreign_keys=ON`) //nolint:errcheck

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	if _, err := tx.Exec(`
CREATE TABLE addons_new (
  id         INTEGER PRIMARY KEY,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  environment_id INTEGER NOT NULL DEFAULT 0,
  type       TEXT NOT NULL CHECK (type IN ('postgres','redis','minio','mlflow')),
  name       TEXT NOT NULL,
  version    TEXT NOT NULL,
  size_gb    INTEGER NOT NULL DEFAULT 1,
  creds_enc  BLOB,
  created_at TEXT NOT NULL DEFAULT (datetime('now')),
  UNIQUE (project_id, name)
)`); err != nil {
		return fmt.Errorf("create addons_new: %w", err)
	}
	// environment_id is selected from the legacy table, not defaulted: the
	// ALTER loop above already added it (with its own DEFAULT 0) before this
	// rebuild runs, so any value already backfilled onto it must survive.
	if _, err := tx.Exec(`
INSERT INTO addons_new (id, project_id, environment_id, type, name, version, size_gb, creds_enc, created_at)
SELECT id, project_id, environment_id, type, name, version, size_gb, creds_enc, created_at FROM addons`); err != nil {
		return fmt.Errorf("copy addons: %w", err)
	}
	if _, err := tx.Exec(`DROP TABLE addons`); err != nil {
		return err
	}
	if _, err := tx.Exec(`ALTER TABLE addons_new RENAME TO addons`); err != nil {
		return err
	}
	return tx.Commit()
}

// migrateMemberRoles rebuilds project_members when its CHECK constraint
// predates the 'viewer' role. SQLite can't ALTER a CHECK, so this is a
// copy-rename rebuild; the (project_id, user_id) primary key and existing
// rows survive unchanged (foreign_keys is toggled off around the swap).
func migrateMemberRoles(db *sql.DB) error {
	var tableSQL string
	err := db.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'project_members'`,
	).Scan(&tableSQL)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if strings.Contains(tableSQL, "'viewer'") {
		return nil
	}

	if _, err := db.Exec(`PRAGMA foreign_keys=OFF`); err != nil {
		return err
	}
	defer db.Exec(`PRAGMA foreign_keys=ON`) //nolint:errcheck

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	if _, err := tx.Exec(`
CREATE TABLE project_members_new (
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  role       TEXT NOT NULL CHECK (role IN ('admin','member','viewer')),
  PRIMARY KEY (project_id, user_id)
)`); err != nil {
		return fmt.Errorf("create project_members_new: %w", err)
	}
	if _, err := tx.Exec(`
INSERT INTO project_members_new (project_id, user_id, role)
SELECT project_id, user_id, role FROM project_members`); err != nil {
		return fmt.Errorf("copy project_members: %w", err)
	}
	if _, err := tx.Exec(`DROP TABLE project_members`); err != nil {
		return err
	}
	if _, err := tx.Exec(`ALTER TABLE project_members_new RENAME TO project_members`); err != nil {
		return err
	}
	return tx.Commit()
}

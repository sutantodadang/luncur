package nativepostgres

import (
	"bytes"
	"strings"
	"testing"
)

func testConfig() Config {
	c := DefaultConfig()
	c.Namespace, c.Name, c.Image, c.StorageClass = "prod-db", "orders", "registry.example.com/postgres:18.1@sha256:"+strings.Repeat("a", 64), "fast-csi"
	return c
}

func TestNativePostgresLightweight(t *testing.T) {
	c := testConfig()
	objs, err := Objects(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 1 {
		t.Fatal("unexpected extra resources")
	}
	spec := objs[0]["spec"].(manifest)
	if spec["instances"] != 1 || spec["enableSuperuserAccess"] != false || spec["plugins"] != nil || spec["affinity"] != nil {
		t.Fatalf("unexpected default spec: %+v", spec)
	}
	if spec["bootstrap"].(manifest)["initdb"].(manifest)["database"] != "app" {
		t.Fatal("missing application database")
	}
	a, err := Render(c)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Render(c)
	if err != nil || !bytes.Equal(a, b) || bytes.Contains(a, []byte("kind: Secret")) || bytes.Contains(a, []byte("kind: Service")) {
		t.Fatal("non-deterministic or unexpected credential/service objects")
	}
}

func TestNativePostgresReplicatedBackup(t *testing.T) {
	c := testConfig()
	c.Instances, c.Synchronous, c.BackupStore = 3, true, "orders-archive"
	objs, err := Objects(c)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 2 || objs[1]["kind"] != "ScheduledBackup" {
		t.Fatal("missing ScheduledBackup")
	}
	spec := objs[0]["spec"].(manifest)
	if spec["affinity"].(manifest)["podAntiAffinityType"] != "required" {
		t.Fatal("same-node placement allowed")
	}
	if spec["postgresql"].(manifest)["synchronous"].(manifest)["dataDurability"] != "required" {
		t.Fatal("synchronous replication not explicit")
	}
	p := spec["plugins"].([]manifest)[0]
	if p["isWALArchiver"] != true || p["parameters"].(manifest)["barmanObjectName"] != c.BackupStore {
		t.Fatalf("invalid archive configuration %+v", p)
	}
	b := objs[1]["spec"].(manifest)
	if b["method"] != "plugin" || b["schedule"] != "0 0 3 * * *" || b["backupOwnerReference"] != "none" {
		t.Fatalf("invalid schedule: %+v", b)
	}
}

func TestNativePostgresRestore(t *testing.T) {
	c := testConfig()
	c.Name, c.RestoreStore, c.RestoreServer, c.RestoreTime, c.BackupStore = "orders-recovered", "orders-readonly", "orders", "2026-12-01T00:00:00Z", "orders-recovery-archive"
	objs, err := Objects(c)
	if err != nil {
		t.Fatal(err)
	}
	spec := objs[0]["spec"].(manifest)
	bootstrap := spec["bootstrap"].(manifest)
	if _, ok := bootstrap["initdb"]; ok {
		t.Fatal("recovery would initialize an empty database")
	}
	recovery := bootstrap["recovery"].(manifest)
	if recovery["source"] != "origin" || recovery["recoveryTarget"].(manifest)["targetTime"] != c.RestoreTime {
		t.Fatalf("invalid recovery %+v", recovery)
	}
	source := spec["externalClusters"].([]manifest)[0]["plugin"].(manifest)["parameters"].(manifest)
	if source["barmanObjectName"] != c.RestoreStore || source["serverName"] != c.RestoreServer {
		t.Fatalf("invalid source %+v", source)
	}
	c.BackupStore = ""
	objs, err = Objects(c)
	if err != nil || len(objs) != 1 || objs[0]["spec"].(manifest)["plugins"] != nil {
		t.Fatal("restore unexpectedly writes into archive", err)
	}
}

func TestNativePostgresInvalid(t *testing.T) {
	for _, change := range []func(*Config){
		func(c *Config) { c.Namespace = "kube-system" }, func(c *Config) { c.Storage = "1Mi" },
		func(c *Config) { c.Image = "postgres:latest" }, func(c *Config) { c.Image = "postgres@sha256:" + strings.Repeat("a", 64) },
		func(c *Config) { c.StorageClass = "" }, func(c *Config) { c.Instances = 2 }, func(c *Config) { c.Synchronous = true },
		func(c *Config) { c.Owner = "postgres" }, func(c *Config) { c.Database = "template0" },
		func(c *Config) { c.RestoreStore = "archive"; c.RestoreServer = c.Name },
		func(c *Config) { c.RestoreStore = "archive"; c.RestoreServer = "source"; c.BackupStore = "archive" },
		func(c *Config) { c.RestoreStore = "archive"; c.RestoreServer = "source"; c.RestoreTime = "2026-01-01" },
		func(c *Config) { c.RestoreTime = "2026-01-01T00:00:00Z" },
		func(c *Config) { c.BackupMinute = 60 },
	} {
		c := testConfig()
		change(&c)
		if _, err := Objects(c); err == nil {
			t.Fatalf("accepted invalid config %+v", c)
		}
	}
}

func TestNativePostgresBackup(t *testing.T) {
	b, err := Backup("prod-db", "orders-manual", "orders")
	if err != nil || !bytes.Contains(b, []byte("kind: Backup")) || !bytes.Contains(b, []byte("method: plugin")) || !bytes.Contains(b, []byte(Plugin)) {
		t.Fatalf("invalid backup:\n%s\n%v", b, err)
	}
	if _, err = Backup("prod-db", "bad name", "orders"); err == nil {
		t.Fatal("invalid backup name accepted")
	}
}

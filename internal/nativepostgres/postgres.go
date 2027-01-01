// Package nativepostgres generates optional CloudNativePG manifests. The
// Luncur control plane never connects to the database or the backup location.
package nativepostgres

import (
	"bytes"
	"fmt"
	"regexp"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
	"sigs.k8s.io/yaml"
)

const Plugin = "barman-cloud.cloudnative-pg.io"
const APIVersion = "postgresql.cnpg.io/v1"

type Config struct {
	Namespace, Name, Image, StorageClass, Storage string
	Instances                                     int
	Synchronous                                   bool
	Database, Owner                               string
	BackupStore                                   string
	BackupHour, BackupMinute                      int
	RestoreStore, RestoreServer, RestoreTime      string
}

func DefaultConfig() Config {
	return Config{Instances: 1, Storage: "10Gi", Database: "app", Owner: "app", BackupHour: 3}
}

var pinnedImage = regexp.MustCompile(`^[^@[:space:]]+:[0-9]+(?:[.][0-9]+)*(?:-[a-zA-Z0-9._-]+)?@sha256:[a-f0-9]{64}$`)
var pgIdentifier = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

func label(s string, max int) bool { return len(s) <= max && len(validation.IsDNS1123Label(s)) == 0 }

func (c Config) validate() error {
	// CNPG uses suffixes for replica/service/scheduled backup names.
	if !label(c.Name, 40) || !label(c.Namespace, 63) || c.Namespace == "default" || strings.HasPrefix(c.Namespace, "kube-") ||
		c.Namespace == "luncur-system" || c.Namespace == "luncur-native-system" || c.Namespace == "luncur-identity" {
		return fmt.Errorf("valid database name (up to 40 characters) and dedicated workload namespace are required")
	}
	if len(c.Image) > 512 || !pinnedImage.MatchString(c.Image) || strings.Contains(c.Image, "://") {
		return fmt.Errorf("a CloudNativePG-compatible image with a PostgreSQL version tag and sha256 digest is required")
	}
	if len(validation.IsDNS1123Subdomain(c.StorageClass)) != 0 {
		return fmt.Errorf("explicit storage class is required")
	}
	size, err := resource.ParseQuantity(c.Storage)
	min := resource.MustParse("1Gi")
	if err != nil || size.Cmp(min) < 0 {
		return fmt.Errorf("storage must be at least 1Gi")
	}
	if c.Instances != 1 && c.Instances != 3 {
		return fmt.Errorf("instances must be 1 (lightweight) or 3 (replicated)")
	}
	if c.Synchronous && c.Instances != 3 {
		return fmt.Errorf("synchronous replication requires three instances")
	}
	if !pgIdentifier.MatchString(c.Database) || !pgIdentifier.MatchString(c.Owner) || c.Database == "postgres" || c.Database == "template0" || c.Database == "template1" || c.Owner == "postgres" || strings.HasPrefix(c.Owner, "pg_") {
		return fmt.Errorf("non-system PostgreSQL database and owner names are required")
	}
	if c.BackupStore != "" && len(validation.IsDNS1123Subdomain(c.BackupStore)) != 0 {
		return fmt.Errorf("invalid Barman ObjectStore name")
	}
	if c.BackupHour < 0 || c.BackupHour > 23 || c.BackupMinute < 0 || c.BackupMinute > 59 {
		return fmt.Errorf("backup hour/minute out of range")
	}
	if c.RestoreStore != "" {
		if len(validation.IsDNS1123Subdomain(c.RestoreStore)) != 0 || !label(c.RestoreServer, 40) || c.Name == c.RestoreServer {
			return fmt.Errorf("recovery requires existing ObjectStore, source server and a different new cluster name")
		}
		if c.BackupStore == c.RestoreStore {
			return fmt.Errorf("restored cluster must archive to a distinct ObjectStore (or leave backups disabled)")
		}
		if c.RestoreTime != "" {
			if _, err := time.Parse(time.RFC3339, c.RestoreTime); err != nil {
				return fmt.Errorf("restore target must be RFC3339 with timezone: %w", err)
			}
		}
	} else if c.RestoreServer != "" || c.RestoreTime != "" {
		return fmt.Errorf("restore server/time require a source ObjectStore")
	}
	return nil
}

type manifest = map[string]any

func object(kind, ns, name string, spec manifest) manifest {
	return manifest{"apiVersion": APIVersion, "kind": kind, "metadata": manifest{"name": name, "namespace": ns}, "spec": spec}
}
func plugin(store string) manifest {
	return manifest{"name": Plugin, "parameters": manifest{"barmanObjectName": store}}
}
func backupSpec(cluster string) manifest {
	return manifest{"cluster": manifest{"name": cluster}, "method": "plugin", "pluginConfiguration": manifest{"name": Plugin}}
}

// Objects creates a new cluster, not an in-place data restore. With backups,
// the Barman ObjectStore must already exist in the namespace and have the
// appropriate credentials and retention settings.
func Objects(c Config) ([]manifest, error) {
	if err := c.validate(); err != nil {
		return nil, err
	}
	size := resource.MustParse(c.Storage)
	spec := manifest{
		"instances": c.Instances, "imageName": c.Image,
		"enableSuperuserAccess": false,
		"storage":               manifest{"storageClass": c.StorageClass, "size": size.String()},
	}
	if c.Instances == 3 {
		spec["affinity"] = manifest{"enablePodAntiAffinity": true, "podAntiAffinityType": "required", "topologyKey": "kubernetes.io/hostname"}
	}
	if c.Synchronous {
		spec["postgresql"] = manifest{"synchronous": manifest{"method": "any", "number": 1, "dataDurability": "required"}}
	}
	if c.RestoreStore == "" {
		spec["bootstrap"] = manifest{"initdb": manifest{"database": c.Database, "owner": c.Owner}}
	} else {
		recovery := manifest{"source": "origin", "database": c.Database, "owner": c.Owner}
		if c.RestoreTime != "" {
			recovery["recoveryTarget"] = manifest{"targetTime": c.RestoreTime}
		}
		spec["bootstrap"] = manifest{"recovery": recovery}
		source := plugin(c.RestoreStore)
		source["parameters"].(manifest)["serverName"] = c.RestoreServer
		spec["externalClusters"] = []manifest{{"name": "origin", "plugin": source}}
	}
	if c.BackupStore != "" {
		p := plugin(c.BackupStore)
		p["isWALArchiver"] = true
		spec["plugins"] = []manifest{p}
	}
	out := []manifest{object("Cluster", c.Namespace, c.Name, spec)}
	if c.BackupStore != "" {
		s := backupSpec(c.Name)
		s["schedule"] = fmt.Sprintf("0 %d %d * * *", c.BackupMinute, c.BackupHour)
		s["backupOwnerReference"] = "none"
		s["immediate"] = true
		out = append(out, object("ScheduledBackup", c.Namespace, c.Name+"-daily", s))
	}
	return out, nil
}

func render(objs []manifest) ([]byte, error) {
	var out bytes.Buffer
	for i, obj := range objs {
		b, err := yaml.Marshal(obj)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			out.WriteString("---\n")
		}
		out.Write(b)
	}
	return out.Bytes(), nil
}

func Render(c Config) ([]byte, error) {
	objs, err := Objects(c)
	if err != nil {
		return nil, err
	}
	return render(objs)
}

// Backup renders a one-shot plugin backup request. It does not start,
// report success of, or monitor the backup itself.
func Backup(namespace, name, cluster string) ([]byte, error) {
	if !label(namespace, 63) || !label(name, 63) || !label(cluster, 40) {
		return nil, fmt.Errorf("valid namespace, backup name and cluster name are required")
	}
	return render([]manifest{object("Backup", namespace, name, backupSpec(cluster))})
}

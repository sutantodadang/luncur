//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/nativepostgres"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/uuid"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/yaml"
)

const pgDrillLabel = "luncur.dev/recovery-drill"

var walFileName = regexp.MustCompile(`^[0-9A-F]{24}$`)

// pgDrillStores requires explicitly marked, namespace-local reader and writer
// ObjectStores that reference the same archive. Their credentials are not
// retrieved by the test; the administrator must enforce prefix isolation
// and read-only access for the recovery identity.
func pgDrillStores(ns, writer, reader *unstructured.Unstructured) error {
	if !strings.HasPrefix(ns.GetName(), "luncur-pg-drill-") || ns.GetLabels()[pgDrillLabel] != "postgres" ||
		ns.GetDeletionTimestamp() != nil || writer.GetNamespace() != ns.GetName() || reader.GetNamespace() != ns.GetName() ||
		writer.GetName() == reader.GetName() || writer.GetUID() == "" || reader.GetUID() == "" || writer.GetUID() == reader.GetUID() ||
		writer.GetLabels()[pgDrillLabel] != "postgres" || reader.GetLabels()[pgDrillLabel] != "postgres" ||
		writer.GetDeletionTimestamp() != nil || reader.GetDeletionTimestamp() != nil {
		return fmt.Errorf("dedicated marked namespace and distinct marked ObjectStores required")
	}
	value := func(o *unstructured.Unstructured, key string) string {
		s, _, _ := unstructured.NestedString(o.Object, "spec", "configuration", key)
		return s
	}
	if value(writer, "destinationPath") == "" || value(writer, "destinationPath") != value(reader, "destinationPath") ||
		value(writer, "endpointURL") != value(reader, "endpointURL") || value(writer, "serverName") != "" || value(reader, "serverName") != "" {
		return fmt.Errorf("ObjectStores must point to the exact same isolated archive/endpoint with no serverName override")
	}
	return nil
}

func pgArchiveReached(target, archived string) bool {
	return walFileName.MatchString(target) && walFileName.MatchString(archived) &&
		target[:8] == archived[:8] && archived >= target
}

// TestNativePostgresPITR is an explicitly enabled real staging integration
// test. Routine PR CI compiles it but does not allocate databases or use
// storage credentials. It creates only new, randomly named synthetic data
// clusters and one on-demand backup; no scheduled backups or deletion.
func TestNativePostgresPITR(t *testing.T) {
	if os.Getenv("LUNCUR_PG_PITR_E2E") != "1" {
		t.Skip("real CNPG/Barman object-store drill not enabled")
	}
	kubeconfig, kubeContext := os.Getenv("KUBECONFIG"), os.Getenv("LUNCUR_PG_CONTEXT")
	ns := os.Getenv("LUNCUR_PG_NAMESPACE")
	archive, recovery := os.Getenv("LUNCUR_PG_BACKUP_STORE"), os.Getenv("LUNCUR_PG_RESTORE_STORE")
	image, storageClass := os.Getenv("LUNCUR_PG_IMAGE"), os.Getenv("LUNCUR_PG_STORAGE_CLASS")
	if kubeconfig == "" || kubeContext == "" || !strings.HasPrefix(ns, "luncur-pg-drill-") ||
		len(validation.IsDNS1123Label(ns)) != 0 || archive == "" || recovery == "" || archive == recovery || image == "" || storageClass == "" {
		t.Fatal("explicit staging kubeconfig/context, dedicated drill namespace, distinct ObjectStores, pinned CNPG image and storage class required")
	}
	cfg := nativepostgres.DefaultConfig()
	runID := string(uuid.NewUUID())[:8]
	cfg.Namespace, cfg.Name, cfg.Image, cfg.StorageClass, cfg.BackupStore = ns, "source-"+runID, image, storageClass, archive
	cfg.Storage = "1Gi"
	if size := os.Getenv("LUNCUR_PG_SIZE"); size != "" {
		cfg.Storage = size
	}
	sourceObjects, err := nativepostgres.Objects(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Minute)
	defer cancel()
	loading := clientcmd.NewDefaultClientConfigLoadingRules()
	loading.ExplicitPath = kubeconfig
	rest, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(loading, &clientcmd.ConfigOverrides{CurrentContext: kubeContext}).ClientConfig()
	if err != nil {
		t.Fatal(err)
	}
	client, err := dynamic.NewForConfig(rest)
	if err != nil {
		t.Fatal(err)
	}
	get := func(resource dynamic.ResourceInterface, name string) *unstructured.Unstructured {
		t.Helper()
		obj, e := resource.Get(ctx, name, metav1.GetOptions{})
		if e != nil {
			t.Fatal(e)
		}
		return obj
	}
	namespaces := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "namespaces"})
	stores := client.Resource(schema.GroupVersionResource{Group: "barmancloud.cnpg.io", Version: "v1", Resource: "objectstores"}).Namespace(ns)
	if err := pgDrillStores(get(namespaces, ns), get(stores, archive), get(stores, recovery)); err != nil {
		t.Fatal(err)
	}
	clusters := client.Resource(schema.GroupVersionResource{Group: "postgresql.cnpg.io", Version: "v1", Resource: "clusters"}).Namespace(ns)
	backups := client.Resource(schema.GroupVersionResource{Group: "postgresql.cnpg.io", Version: "v1", Resource: "backups"}).Namespace(ns)
	schedules := client.Resource(schema.GroupVersionResource{Group: "postgresql.cnpg.io", Version: "v1", Resource: "scheduledbackups"}).Namespace(ns)
	pods := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "pods"}).Namespace(ns)
	// Refuse to run in a namespace containing any other database/backup. No
	// automatic cleanup means a fresh isolated namespace is needed per drill.
	pvcs := client.Resource(schema.GroupVersionResource{Version: "v1", Resource: "persistentvolumeclaims"}).Namespace(ns)
	for _, r := range []dynamic.ResourceInterface{clusters, backups, schedules, pods, pvcs} {
		list, e := r.List(ctx, metav1.ListOptions{Limit: 1})
		if e != nil {
			t.Fatal(e)
		}
		if len(list.Items) > 0 || list.GetContinue() != "" {
			t.Fatal("dedicated drill namespace must not contain database, backup, Pod or PVC objects")
		}
	}
	create := func(r dynamic.ResourceInterface, raw []byte) *unstructured.Unstructured {
		t.Helper()
		var obj unstructured.Unstructured
		if err := obj.UnmarshalJSON(raw); err != nil {
			t.Fatal(err)
		}
		opts := metav1.CreateOptions{FieldValidation: metav1.FieldValidationStrict, DryRun: []string{metav1.DryRunAll}}
		if _, err := r.Create(ctx, &obj, opts); err != nil {
			t.Fatalf("dry-run %s %s: %v", obj.GetKind(), obj.GetName(), err)
		}
		opts.DryRun = nil
		created, err := r.Create(ctx, &obj, opts)
		if err != nil {
			t.Fatalf("create %s %s: %v", obj.GetKind(), obj.GetName(), err)
		}
		return created
	}
	marshal := func(obj map[string]any) []byte {
		t.Helper()
		raw, e := json.Marshal(obj)
		if e != nil {
			t.Fatal(e)
		}
		return raw
	}
	primary := func(clusterName string, clusterUID types.UID) (string, error) {
		obj, err := clusters.Get(ctx, clusterName, metav1.GetOptions{})
		if err != nil {
			return "", err
		}
		if obj.GetUID() != clusterUID || obj.GetDeletionTimestamp() != nil {
			return "", fmt.Errorf("cluster identity changed")
		}
		phase, _, _ := unstructured.NestedString(obj.Object, "status", "phase")
		ready, _, _ := unstructured.NestedInt64(obj.Object, "status", "readyInstances")
		name, _, _ := unstructured.NestedString(obj.Object, "status", "currentPrimary")
		if phase != "Cluster in healthy state" || ready != 1 || name == "" {
			return "", nil
		}
		pod, err := pods.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return "", err
		}
		if pod.GetLabels()["cnpg.io/cluster"] != clusterName || pod.GetDeletionTimestamp() != nil {
			return "", fmt.Errorf("unexpected primary Pod identity")
		}
		// CNPG Pods are owned by their Cluster; never execute SQL in a Pod
		// merely because its name or label matches.
		for _, ref := range pod.GetOwnerReferences() {
			if ref.UID == clusterUID && ref.Kind == "Cluster" && ref.Name == clusterName {
				return name, nil
			}
		}
		return "", fmt.Errorf("primary Pod is not owned by the drill Cluster")
	}
	awaitPrimary := func(obj *unstructured.Unstructured) {
		t.Helper()
		if err := wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(context.Context) (bool, error) {
			name, e := primary(obj.GetName(), obj.GetUID())
			return name != "", e
		}); err != nil {
			t.Fatalf("waiting for Cluster %s: %v", obj.GetName(), err)
		}
	}
	sql := func(obj *unstructured.Unstructured, query string) string {
		t.Helper()
		name, e := primary(obj.GetName(), obj.GetUID())
		if e != nil || name == "" {
			t.Fatalf("reviewed primary unavailable for %s: %v", obj.GetName(), e)
		}
		c, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		// CNPG's local postgres user can use the local socket. No application
		// Secret, URI, password or raw storage credential enters the test.
		cmd := exec.CommandContext(c, "kubectl", "--kubeconfig", kubeconfig, "--context", kubeContext, "-n", ns,
			"exec", name, "-c", "postgres", "--", "psql", "-X", "--no-password", "-U", "postgres", "-d", cfg.Database,
			"-v", "ON_ERROR_STOP=1", "-Atq", "-c", query)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("SQL probe on %s failed: %v (inspect only drill logs)", obj.GetName(), err)
		}
		return strings.TrimSpace(string(out))
	}

	// Only create the Cluster from the renderer, not its ScheduledBackup:
	// the base backup must be taken after the first marker, and only once.
	t.Logf("PITR drill namespace=%s source=%s target=restored-%s backup=backup-%s; resources/archives intentionally retained", ns, cfg.Name, runID, runID)
	source := create(clusters, marshal(sourceObjects[0]))
	awaitPrimary(source)
	if sql(source, "SELECT pg_is_in_recovery()") != "f" {
		t.Fatal("source is not writable primary")
	}
	sql(source, "CREATE TABLE public.luncur_pitr_probe (marker text PRIMARY KEY); INSERT INTO public.luncur_pitr_probe VALUES ('base')")
	backupYAML, err := nativepostgres.Backup(ns, "backup-"+runID, cfg.Name)
	if err != nil {
		t.Fatal(err)
	}
	backupJSON, err := yaml.YAMLToJSON(backupYAML)
	if err != nil {
		t.Fatal(err)
	}
	backup := create(backups, backupJSON)
	if err := wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(c context.Context) (bool, error) {
		current, e := backups.Get(c, backup.GetName(), metav1.GetOptions{})
		if e != nil {
			return false, e
		}
		if current.GetUID() != backup.GetUID() || current.GetDeletionTimestamp() != nil {
			return false, fmt.Errorf("backup identity changed")
		}
		phase, _, _ := unstructured.NestedString(current.Object, "status", "phase")
		if phase == "failed" {
			return false, fmt.Errorf("base backup failed")
		}
		return phase == "completed", nil
	}); err != nil {
		t.Fatalf("base backup: %v", err)
	}
	// This row MUST be recovered from archived WAL, not the base backup.
	sql(source, "INSERT INTO public.luncur_pitr_probe VALUES ('keep')")
	targetTime := sql(source, `SELECT to_char(clock_timestamp() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`)
	if _, err := time.Parse(time.RFC3339Nano, targetTime); err != nil {
		t.Fatal("invalid recovery point from database clock")
	}
	// PostgreSQL's clock, not the workstation clock, determines the PITR
	// boundary. Require a strictly later timestamp before the excluded write.
	sql(source, "SELECT pg_sleep(1)")
	laterTime := sql(source, `SELECT to_char(clock_timestamp() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS.US"Z"')`)
	targetAt, _ := time.Parse(time.RFC3339Nano, targetTime)
	laterAt, err := time.Parse(time.RFC3339Nano, laterTime)
	if err != nil || !laterAt.After(targetAt) {
		t.Fatal("database clock did not advance")
	}
	sql(source, "INSERT INTO public.luncur_pitr_probe VALUES ('discard')")
	wal := sql(source, "SELECT pg_walfile_name(pg_current_wal_lsn())")
	if !walFileName.MatchString(wal) {
		t.Fatal("unexpected WAL segment name")
	}
	sql(source, "SELECT pg_switch_wal()")
	if err := wait.PollUntilContextCancel(ctx, 2*time.Second, true, func(context.Context) (bool, error) {
		archived := sql(source, "SELECT COALESCE(last_archived_wal, '') FROM pg_stat_archiver")
		return pgArchiveReached(wal, archived), nil
	}); err != nil {
		t.Fatal("WAL segment containing later commit did not archive:", err)
	}

	restore := cfg
	restore.Name, restore.BackupStore = "restored-"+runID, ""
	restore.RestoreStore, restore.RestoreServer, restore.RestoreTime = recovery, cfg.Name, targetTime
	objects, err := nativepostgres.Objects(restore)
	if err != nil || len(objects) != 1 {
		t.Fatal("cannot render isolated recovery cluster:", err)
	}
	started := time.Now()
	target := create(clusters, marshal(objects[0]))
	if target.GetUID() == "" || target.GetUID() == source.GetUID() {
		t.Fatal("restore did not create a distinct Cluster")
	}
	awaitPrimary(target)
	if sql(target, "SELECT pg_is_in_recovery()") != "f" {
		t.Fatal("recovered cluster is not promoted")
	}
	const markers = "SELECT marker FROM public.luncur_pitr_probe ORDER BY marker"
	if sql(target, markers) != "base\nkeep" {
		t.Fatal("PITR did not recover exactly base + post-backup keep marker before the target")
	}
	if sql(source, markers) != "base\ndiscard\nkeep" {
		t.Fatal("source markers changed during recovery")
	}
	sql(target, "INSERT INTO public.luncur_pitr_probe VALUES ('restored-write')")
	if sql(target, markers) != "base\nkeep\nrestored-write" || sql(source, markers) != "base\ndiscard\nkeep" {
		t.Fatal("restored writes are not isolated from source")
	}
	t.Logf("ObjectStore base backup + archived WAL PITR verified (target=%s; restore to writable verification=%s); review and clean up only drill resources and archive prefix", targetTime, time.Since(started).Round(time.Millisecond))
}

// These guard tests run even in ordinary PR CI without a real database.
func TestPostgresPITRGuards(t *testing.T) {
	namespace := &unstructured.Unstructured{}
	namespace.SetName("luncur-pg-drill-test")
	namespace.SetLabels(map[string]string{pgDrillLabel: "postgres"})
	store := func(name string) *unstructured.Unstructured {
		o := &unstructured.Unstructured{Object: map[string]any{"spec": map[string]any{"configuration": map[string]any{
			"destinationPath": "s3://staging/unique-drill/", "endpointURL": "https://storage.example.com",
		}}}}
		o.SetName(name)
		o.SetNamespace(namespace.GetName())
		o.SetUID(types.UID(name + "-uid"))
		o.SetLabels(map[string]string{pgDrillLabel: "postgres"})
		return o
	}
	writer, reader := store("writer"), store("reader")
	if err := pgDrillStores(namespace, writer, reader); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name   string
		change func(*unstructured.Unstructured, *unstructured.Unstructured, *unstructured.Unstructured)
	}{
		{"wrong-namespace", func(n, _, _ *unstructured.Unstructured) { n.SetName("production") }},
		{"unmarked-namespace", func(n, _, _ *unstructured.Unstructured) { n.SetLabels(nil) }},
		{"unmarked-store", func(_, _, r *unstructured.Unstructured) { r.SetLabels(nil) }},
		{"same-identity", func(_, w, r *unstructured.Unstructured) { r.SetUID(w.GetUID()) }},
		{"same-name", func(_, w, r *unstructured.Unstructured) { r.SetName(w.GetName()) }},
		{"different-archive", func(_, _, r *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(r.Object, "s3://other/path", "spec", "configuration", "destinationPath")
		}},
		{"server-override", func(_, w, _ *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(w.Object, "production", "spec", "configuration", "serverName")
		}},
		{"different-endpoint", func(_, _, r *unstructured.Unstructured) {
			_ = unstructured.SetNestedField(r.Object, "https://other.example.com", "spec", "configuration", "endpointURL")
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			n, w, r := namespace.DeepCopy(), writer.DeepCopy(), reader.DeepCopy()
			test.change(n, w, r)
			if pgDrillStores(n, w, r) == nil {
				t.Fatal("unsafe drill accepted")
			}
		})
	}
	for _, tc := range []struct {
		archived string
		want     bool
	}{
		{"00000001000000000000000A", true},
		{"00000001000000000000000B", true},
		{"000000010000000000000009", false},
		{"00000002000000000000000B", false},
		{"00000001000000000000000A.partial", false},
		{"", false},
	} {
		if got := pgArchiveReached("00000001000000000000000A", tc.archived); got != tc.want {
			t.Errorf("archive progress %q: got %v want %v", tc.archived, got, tc.want)
		}
	}
}

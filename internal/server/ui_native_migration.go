package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/nativemigration"
	"github.com/sutantodadang/luncur/internal/store"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
)

const migrationPlanDir = "native-migration/plans"

// The legacy dashboard may inspect its own metadata and run the guarded
// native migration actions once an operator has prepared the target tenant
// out of band. It never installs cluster-scoped CRDs or switches the default
// runtime.
func (s *server) handleUINativeMigration(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.uiAdmin(w, u) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	report, err := nativemigration.ReadLegacyInventoryDB(ctx, s.st.DB(), 1000, false)
	if err != nil {
		log.Printf("native migration inventory: %v", err)
		http.Error(w, "Cannot complete migration inventory. Retry or use the offline inventory command with a reviewed SQLite backup.", http.StatusServiceUnavailable)
		return
	}
	if r.URL.Query().Get("format") == "json" {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="luncur-native-inventory.json"`)
		_ = json.NewEncoder(w).Encode(report)
		return
	}
	data := map[string]any{
		"User": u, "IsAdmin": true, "Version": s.version, "Report": report, "CSRF": s.csrf(w, r),
	}
	if e := r.URL.Query().Get("err"); e != "" {
		data["Error"] = e
	}
	if svc, ok := s.nativeMigrationService(); ok {
		data["KubeReady"] = true
		plans, err := s.listMigrationPlans()
		if err != nil {
			log.Printf("native migration plans: %v", err)
			data["PlanError"] = "Cannot read saved migration plans."
		}
		data["Plans"] = plans
		statuses, err := svc.ListStatuses(ctx)
		if err != nil {
			log.Printf("native migration statuses: %v", err)
			data["StatusError"] = "Native migration Applications are not readable yet. Prepare the target tenant and CRDs first."
		} else {
			data["Live"] = statuses
		}
	}
	s.renderPage(w, r, "native_migration.html", data)
}

func (s *server) nativeMigrationService() (nativemigration.Service, bool) {
	if s.kube == nil {
		return nativemigration.Service{}, false
	}
	kube, dyn := s.kube.Clients()
	if kube == nil || dyn == nil {
		return nativemigration.Service{}, false
	}
	return nativemigration.Service{Kube: kube, Dynamic: dyn}, true
}

// uiNativeStatus maps a native Application phase onto the legacy UI's
// existing status buckets/CSS so migrated apps do not appear down.
func uiNativeStatus(phase string) string {
	switch phase {
	case "Ready":
		return "live"
	case "Failed":
		return "failed"
	case "Progressing":
		return "deploying"
	default:
		return "pending"
	}
}

func nativeStatusClass(phase string) string { return uiNativeStatus(phase) }

func (s *server) nativeMigrationStatuses(ctx context.Context) (out map[string]nativemigration.Status) {
	out = map[string]nativemigration.Status{}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("native migration statuses: %v", r)
			out = map[string]nativemigration.Status{}
		}
	}()
	svc, ok := s.nativeMigrationService()
	if !ok {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	statuses, err := svc.ListStatuses(ctx)
	if err != nil {
		if !apierrors.IsNotFound(err) {
			log.Printf("native migration statuses: %v", err)
		}
		return out
	}
	for _, st := range statuses {
		out[st.Source] = st
	}
	return out
}

func imageRepository(image string) string {
	image = strings.SplitN(image, "@", 2)[0]
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return image
}

func isImageDigest(image string) bool {
	i := strings.LastIndex(image, "@sha256:")
	if i <= 0 || len(image)-i-8 != 64 {
		return false
	}
	for _, c := range image[i+8:] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// resolveMigrationImage fills a missing verified digest from one live source
// Pod's imageID. It returns "" when the source is already digest-pinned or no
// matching running Pod is available, leaving the planner's own guard in place.
func resolveMigrationImage(ctx context.Context, kube kubernetes.Interface, req nativemigration.Request) (string, error) {
	var sourceImage string
	if req.WorkloadKind == "cron" {
		cj, err := kube.BatchV1().CronJobs(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
		if err != nil {
			return "", nil
		}
		if len(cj.Spec.JobTemplate.Spec.Template.Spec.Containers) == 1 {
			sourceImage = cj.Spec.JobTemplate.Spec.Template.Spec.Containers[0].Image
		}
	} else {
		dep, err := kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
		if err != nil {
			return "", nil
		}
		if len(dep.Spec.Template.Spec.Containers) == 1 {
			sourceImage = dep.Spec.Template.Spec.Containers[0].Image
		}
	}
	if sourceImage == "" || isImageDigest(sourceImage) {
		return "", nil
	}
	repo := imageRepository(sourceImage)
	pods, err := kube.CoreV1().Pods(req.SourceNamespace).List(ctx, metav1.ListOptions{LabelSelector: "app.kubernetes.io/name=" + req.Name, Limit: 50})
	if err != nil {
		return "", nil
	}
	for _, pod := range pods.Items {
		for _, status := range pod.Status.ContainerStatuses {
			id := strings.TrimPrefix(status.ImageID, "docker-pullable://")
			if !strings.HasPrefix(id, repo+"@sha256:") {
				continue
			}
			if digest := repo + strings.TrimPrefix(id, repo); isImageDigest(digest) {
				return digest, nil
			}
		}
	}
	return "", nil
}

func (s *server) migrationPlanPath(namespace, name string) (string, error) {
	if len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1123Label(name)) != 0 {
		return "", fmt.Errorf("invalid migration namespace or application name")
	}
	if s.dataDir == "" {
		return "", fmt.Errorf("server data directory is not configured")
	}
	return filepath.Join(s.dataDir, migrationPlanDir, namespace+"__"+name+".json"), nil
}

func (s *server) saveMigrationPlan(p nativemigration.Plan) error {
	path, err := s.migrationPlanPath(p.Request.TargetNamespace, p.Request.Name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(raw, '\n'), 0o600)
}

func (s *server) loadMigrationPlan(namespace, name string) (nativemigration.Plan, error) {
	var p nativemigration.Plan
	path, err := s.migrationPlanPath(namespace, name)
	if err != nil {
		return p, err
	}
	f, err := os.Open(path)
	if err != nil {
		return p, fmt.Errorf("reviewed migration plan not found for %s/%s", namespace, name)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil {
		return p, err
	}
	if len(raw) > 1<<20 {
		return p, fmt.Errorf("migration plan exceeds 1 MiB")
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return p, fmt.Errorf("invalid saved migration plan")
	}
	if p.Request.TargetNamespace != namespace || p.Request.Name != name || p.ID == "" {
		return p, fmt.Errorf("saved migration plan destination mismatch")
	}
	return p, nil
}

func (s *server) listMigrationPlans() ([]nativemigration.Plan, error) {
	if s.dataDir == "" {
		return nil, nil
	}
	dir := filepath.Join(s.dataDir, migrationPlanDir)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]nativemigration.Plan, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".json")
		parts := strings.SplitN(name, "__", 2)
		if len(parts) != 2 {
			continue
		}
		p, err := s.loadMigrationPlan(parts[0], parts[1])
		if err != nil {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Request.TargetNamespace != out[j].Request.TargetNamespace {
			return out[i].Request.TargetNamespace < out[j].Request.TargetNamespace
		}
		return out[i].Request.Name < out[j].Request.Name
	})
	return out, nil
}

func (s *server) handleUINativeMigrationPlan(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.uiAdmin(w, u) {
		return
	}
	p, err := s.loadMigrationPlan(r.PathValue("namespace"), r.PathValue("app"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="luncur-native-plan-%s-%s.json"`, p.Request.TargetNamespace, p.Request.Name))
	_ = json.NewEncoder(w).Encode(p)
}

func (s *server) handleUINativeMigrationAction(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.uiAdmin(w, u) {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	svc, ok := s.nativeMigrationService()
	if !ok {
		http.Error(w, "kubernetes is not configured", http.StatusServiceUnavailable)
		return
	}
	fail := func(err error) {
		http.Redirect(w, r, "/ui/settings/native-migration?err="+url.QueryEscape(err.Error()), http.StatusSeeOther)
	}
	okay := func(msg string) {
		flash(w, "ok", msg)
		http.Redirect(w, r, "/ui/settings/native-migration", http.StatusSeeOther)
	}
	action := r.PostFormValue("action")
	source := strings.TrimSpace(r.PostFormValue("source_namespace"))
	target, name := strings.TrimSpace(r.PostFormValue("target_namespace")), strings.TrimSpace(r.PostFormValue("name"))
	kind := strings.TrimSpace(r.PostFormValue("workload_kind"))
	timeout := 2 * time.Minute
	if action == "plan" || action == "copy-config" || action == "copy-config-preflight" || action == "create-gateway" || strings.HasSuffix(action, "preflight") || action == "verify-drained" {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()

	if action == "create-gateway" {
		gateway := strings.TrimSpace(r.PostFormValue("gateway_name"))
		if gateway == "" {
			gateway = "public"
		}
		class := strings.TrimSpace(r.PostFormValue("gateway_class"))
		if class == "" {
			class = "seimbang"
		}
		if len(validation.IsDNS1123Label(target)) != 0 || len(validation.IsDNS1123Subdomain(gateway)) != 0 || len(validation.IsDNS1123Subdomain(class)) != 0 {
			fail(fmt.Errorf("valid target namespace, gateway name and GatewayClass are required"))
			return
		}
		obj := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "gateway.networking.k8s.io/v1", "kind": "Gateway",
			"metadata": map[string]any{"name": gateway, "namespace": target},
			"spec": map[string]any{
				"gatewayClassName": class,
				"listeners": []any{map[string]any{
					"name": "http", "port": int64(80), "protocol": "HTTP",
					"allowedRoutes": map[string]any{"namespaces": map[string]any{"from": "All"}},
				}},
			},
		}}
		resource := svc.Dynamic.Resource(schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}).Namespace(target)
		if _, err := resource.Create(ctx, obj, metav1.CreateOptions{}); err != nil {
			if apierrors.IsAlreadyExists(err) {
				fail(fmt.Errorf("gateway %s/%s already exists", target, gateway))
				return
			}
			fail(err)
			return
		}
		okay("created HTTP Gateway " + target + "/" + gateway)
		return
	}

	if action == "plan" || action == "copy-config" || action == "copy-config-preflight" {
		req := nativemigration.Request{
			SourceNamespace: source,
			TargetNamespace: target,
			Name:            name,
			WorkloadKind:    kind,
			Image:           strings.TrimSpace(r.PostFormValue("image")),
			ReleaseName:     strings.TrimSpace(r.PostFormValue("release_name")),
			RestoredVolumes: r.PostFormValue("restored_volumes") != "",
		}
		if action == "plan" && req.Image == "" {
			digest, err := resolveMigrationImage(ctx, svc.Kube, req)
			if err != nil {
				fail(err)
				return
			}
			req.Image = digest
		}
		if action == "copy-config-preflight" || action == "copy-config" || (action == "plan" && r.PostFormValue("copy_config") != "") {
			dryRun := action == "copy-config-preflight"
			if _, err := svc.CopyConfig(ctx, req, dryRun); err != nil {
				fail(err)
				return
			}
			if dryRun {
				okay("copy-config preflight passed")
				return
			}
		}
		if action != "plan" {
			okay("referenced configuration copied to " + target)
			return
		}
		p, err := svc.Plan(ctx, req)
		if err != nil {
			fail(err)
			return
		}
		if err := s.saveMigrationPlan(p); err != nil {
			fail(fmt.Errorf("save migration plan: %w", err))
			return
		}
		okay(fmt.Sprintf("plan saved for %s/%s (%d blockers)", target, name, len(p.Blockers)))
		return
	}

	p, err := s.loadMigrationPlan(target, name)
	if err != nil {
		fail(err)
		return
	}
	if planID := r.PostFormValue("plan_id"); planID != "" && planID != p.ID {
		fail(fmt.Errorf("saved plan changed; review a fresh plan"))
		return
	}
	switch action {
	case "stage-preflight", "stage":
		dryRun := action == "stage-preflight"
		st, err := svc.Apply(ctx, p.Request, p.ID, dryRun)
		if err != nil {
			fail(err)
			return
		}
		if dryRun {
			okay("stage preflight passed")
		} else if st.Staged {
			okay("staged " + target + "/" + name + " (suspended; no traffic changed)")
		} else {
			okay("stage request finished; inspect live status")
		}
	case "rollback-staging":
		st, err := svc.Status(ctx, target, name)
		if err != nil {
			fail(err)
			return
		}
		if err := svc.Rollback(ctx, target, name, st.UID); err != nil {
			fail(err)
			return
		}
		okay("staging rollback requested; legacy unchanged")
	case "activate-preflight", "activate":
		st, err := svc.Status(ctx, target, name)
		if err != nil {
			fail(err)
			return
		}
		dryRun := action == "activate-preflight"
		confirmVolumes := r.PostFormValue("confirm_volume_restore") != ""
		out, err := svc.Activate(ctx, p, st.UID, dryRun, confirmVolumes)
		if err != nil {
			fail(err)
			return
		}
		if dryRun {
			okay("activation preflight passed")
		} else {

			okay(fmt.Sprintf("activated %s/%s (replicas=%d; traffic still requires separate route cutover)", target, name, out.Replicas))
		}
	case "deactivate-preflight", "deactivate":
		st, err := svc.Status(ctx, target, name)
		if err != nil {
			fail(err)
			return
		}
		dryRun := action == "deactivate-preflight"
		out, err := svc.Deactivate(ctx, p, st.UID, dryRun)
		if err != nil {
			fail(err)
			return
		}
		if dryRun {
			okay("deactivation preflight passed")
		} else {
			okay(fmt.Sprintf("deactivated %s/%s (replicas=%d; verify drained before restoring legacy)", target, name, out.Replicas))
		}
	case "verify-drained":
		st, err := svc.Status(ctx, target, name)
		if err != nil {
			fail(err)
			return
		}
		out, err := svc.VerifyDrained(ctx, p, st.UID)
		if err != nil {
			fail(err)
			return
		}
		if !out.Drained {
			fail(fmt.Errorf("target is not drained"))
			return
		}
		okay(target + "/" + name + " drained")
	case "route-preflight", "route":
		st, err := svc.Status(ctx, target, name)
		if err != nil {
			fail(err)
			return
		}
		gateway := strings.TrimSpace(r.PostFormValue("gateway"))
		if gateway == "" {
			fail(fmt.Errorf("target gateway name required"))
			return
		}
		dryRun := action == "route-preflight"
		if _, err := svc.CutoverRoute(ctx, p, st.UID, gateway, strings.TrimSpace(r.PostFormValue("gateway_namespace")), dryRun); err != nil {
			fail(err)
			return
		}
		if dryRun {
			okay("route preflight passed")
		} else {
			okay("native route attached; legacy Ingress, DNS and TLS remain unchanged")
		}
	case "route-remove-preflight", "route-remove":
		st, err := svc.Status(ctx, target, name)
		if err != nil {
			fail(err)
			return
		}
		dryRun := action == "route-remove-preflight"
		if _, err := svc.RollbackRoute(ctx, p, st.UID, dryRun); err != nil {
			fail(err)
			return
		}
		if dryRun {
			okay("route removal preflight passed")
		} else {
			okay("migration-managed route removed; legacy routing unchanged")
		}
	default:
		http.Error(w, "unknown migration action", http.StatusBadRequest)
	}
}

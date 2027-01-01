package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"

	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

// volumeWarning rides along on every successful volume add so callers learn
// the two operational consequences up front.
const volumeWarning = "deploys briefly stop the app (Recreate strategy); volume data is not included in luncur backup"

const volumeGiB = int64(1024 * 1024 * 1024)

// volumeReplicaConflictError wraps the RWO constraint violation: an app
// can't combine a volume with more than one replica (node-local RWO storage
// can only attach to one pod). Callers map it to 409 volume_replica_conflict.
type volumeReplicaConflictError struct{ err error }

func (e *volumeReplicaConflictError) Error() string { return e.err.Error() }
func (e *volumeReplicaConflictError) Unwrap() error { return e.err }

// volumePVCSizeError is returned when a volume row's requested size differs
// from the existing PVC's size: local-path PVCs cannot be resized.
type volumePVCSizeError struct {
	name         string
	existingByte int64
	requestedGB  int
}

func (e *volumePVCSizeError) Error() string {
	return fmt.Sprintf("volume %q already has a PersistentVolumeClaim of %s; existing local-path PVCs cannot be resized to %dGB — use the same size, or remove with purge after backing up and add it again",
		e.name, formatVolumeSize(e.existingByte), e.requestedGB)
}

// volumeApplyError wraps a cluster apply failure for an explicit volume
// mutation so callers answer 502 and surface the reason.
type volumeApplyError struct{ err error }

func (e *volumeApplyError) Error() string { return e.err.Error() }
func (e *volumeApplyError) Unwrap() error { return e.err }

func formatVolumeSize(bytes int64) string {
	if bytes > 0 && bytes%volumeGiB == 0 {
		return fmt.Sprintf("%dGB", bytes/volumeGiB)
	}
	return fmt.Sprintf("%.1fGB", float64(bytes)/float64(volumeGiB))
}

func volumeJSON(v store.Volume) map[string]any {
	return map[string]any{
		"id": v.ID, "name": v.Name, "path": v.Path, "size_gb": v.SizeGB,
	}
}

// checkVolumePVCSize rejects a size change that would overwrite an existing
// PVC of a different size; local-path storage does not support resize.
func (s *server) checkVolumePVCSize(ctx context.Context, env store.Environment, a store.App, name string, sizeGB int) error {
	if s.kube == nil {
		return nil
	}
	existing, found, err := s.kube.PVCStorageBytes(ctx, env.Namespace, render.VolumeClaimName(a.Name, name))
	if err != nil {
		return err
	}
	if !found || existing == int64(sizeGB)*volumeGiB {
		return nil
	}
	return &volumePVCSizeError{name: name, existingByte: existing, requestedGB: sizeGB}
}

// classifyVolumeError maps shared volume-mutation errors to HTTP status,
// error code and user-facing message for both API and UI callers.
func classifyVolumeError(err error) (status int, code, msg string) {
	var rc *volumeReplicaConflictError
	var ke *kindMismatchError
	var ve *store.ValidationError
	var pvcErr *volumePVCSizeError
	var applyErr *volumeApplyError
	switch {
	case errors.Is(err, errAppEjected):
		return http.StatusConflict, "app_ejected", errAppEjected.Error()
	case errors.Is(err, errKubeUnavailable):
		return http.StatusServiceUnavailable, "kubernetes_unavailable", errKubeUnavailable.Error()
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, "not_found", "no such volume"
	case errors.As(err, &ke):
		return http.StatusBadRequest, "kind_mismatch", ke.Error()
	case errors.As(err, &rc):
		return http.StatusConflict, "volume_replica_conflict", rc.Error()
	case errors.As(err, &pvcErr):
		return http.StatusConflict, "volume_pvc_conflict", pvcErr.Error()
	case errors.As(err, &ve):
		return http.StatusBadRequest, "bad_request", ve.Error()
	case errors.As(err, &applyErr):
		return http.StatusBadGateway, "apply_failed", applyErr.Error()
	default:
		return http.StatusInternalServerError, "internal", "internal error"
	}
}

// addVolume is the shared core of handleAddVolume and its UI twin: gate
// (ejected, cron kind, replica conflict), persist, validate any existing PVC
// size, apply synchronously to live apps and roll the row back on failure.
func (s *server) addVolume(ctx context.Context, p store.Project, env store.Environment, a store.App, name, path string, sizeGB int) (store.Volume, error) {
	if a.Ejected {
		return store.Volume{}, errAppEjected
	}
	if a.Kind == "cron" {
		return store.Volume{}, &kindMismatchError{fmt.Errorf("volumes are not supported for cron apps")}
	}
	if a.Replicas > 1 {
		return store.Volume{}, &volumeReplicaConflictError{fmt.Errorf("app runs %d replicas; a volume is RWO node-local storage, max 1 replica — scale to 1 first", a.Replicas)}
	}
	v, err := s.st.AddVolume(a.ID, name, path, sizeGB)
	if err != nil {
		return store.Volume{}, err
	}
	if err := s.checkVolumePVCSize(ctx, env, a, v.Name, v.SizeGB); err != nil {
		if delErr := s.st.DeleteVolume(a.ID, v.Name); delErr != nil {
			log.Printf("rollback add volume %s: %v", v.Name, delErr)
		}
		return store.Volume{}, err
	}
	if err := s.syncIfLiveErr(ctx, p, env, a); err != nil {
		if delErr := s.st.DeleteVolume(a.ID, v.Name); delErr != nil {
			log.Printf("rollback add volume %s: %v", v.Name, delErr)
		}
		return store.Volume{}, &volumeApplyError{err: fmt.Errorf("apply volume change: %w", err)}
	}
	return v, nil
}

func (s *server) handleAddVolume(w http.ResponseWriter, r *http.Request, u store.User) {
	p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
	if !ok {
		return
	}
	a, ok := s.requireApp(w, p, env, r.PathValue("app"))
	if !ok {
		return
	}

	var req struct {
		Name   string `json:"name"`
		Path   string `json:"path"`
		SizeGB int    `json:"size_gb"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}

	v, err := s.addVolume(r.Context(), p, env, a, req.Name, req.Path, req.SizeGB)
	if err != nil {
		status, code, msg := classifyVolumeError(err)
		if status == http.StatusInternalServerError {
			log.Printf("add volume: %v", err)
		}
		writeError(w, status, code, msg)
		return
	}

	out := volumeJSON(v)
	out["warning"] = volumeWarning
	writeJSON(w, http.StatusCreated, out)
}

// updateVolume edits an existing volume's path/size in place (keeping the
// same PVC/name), applies the Deployment once, and rolls the row back if the
// PVC-size check or apply fails.
func (s *server) updateVolume(ctx context.Context, p store.Project, env store.Environment, a store.App, name string, path *string, sizeGB *int) (store.Volume, error) {
	if a.Ejected {
		return store.Volume{}, errAppEjected
	}
	if a.Kind == "cron" {
		return store.Volume{}, &kindMismatchError{fmt.Errorf("volumes are not supported for cron apps")}
	}
	vols, err := s.st.ListVolumes(a.ID)
	if err != nil {
		return store.Volume{}, fmt.Errorf("list volumes: %w", err)
	}
	var old *store.Volume
	for i := range vols {
		if vols[i].Name == name {
			v := vols[i]
			old = &v
			break
		}
	}
	if old == nil {
		return store.Volume{}, store.ErrNotFound
	}
	newPath, newSize := old.Path, old.SizeGB
	if path != nil {
		newPath = *path
	}
	if sizeGB != nil {
		newSize = *sizeGB
	}

	v, err := s.st.UpdateVolume(a.ID, name, newPath, newSize)
	if err != nil {
		return store.Volume{}, err
	}
	revert := func() {
		if _, rerr := s.st.UpdateVolume(a.ID, name, old.Path, old.SizeGB); rerr != nil {
			log.Printf("rollback update volume %s: %v", name, rerr)
		}
	}
	if err := s.checkVolumePVCSize(ctx, env, a, v.Name, v.SizeGB); err != nil {
		revert()
		return store.Volume{}, err
	}
	if err := s.syncIfLiveErr(ctx, p, env, a); err != nil {
		revert()
		return store.Volume{}, &volumeApplyError{err: fmt.Errorf("apply volume change: %w", err)}
	}
	return v, nil
}

func (s *server) handleUpdateVolume(w http.ResponseWriter, r *http.Request, u store.User) {
	p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
	if !ok {
		return
	}
	a, ok := s.requireApp(w, p, env, r.PathValue("app"))
	if !ok {
		return
	}
	var req struct {
		Path   *string `json:"path"`
		SizeGB *int    `json:"size_gb"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
		return
	}
	if req.Path == nil && req.SizeGB == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "provide path or size_gb")
		return
	}
	v, err := s.updateVolume(r.Context(), p, env, a, r.PathValue("name"), req.Path, req.SizeGB)
	if err != nil {
		status, code, msg := classifyVolumeError(err)
		if status == http.StatusInternalServerError {
			log.Printf("update volume: %v", err)
		}
		writeError(w, status, code, msg)
		return
	}
	out := volumeJSON(v)
	out["warning"] = volumeWarning
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleListVolumes(w http.ResponseWriter, r *http.Request, u store.User) {
	p, env, ok := s.requireEnv(w, r, u, r.PathValue("project"), r.PathValue("env"))
	if !ok {
		return
	}
	a, ok := s.requireApp(w, p, env, r.PathValue("app"))
	if !ok {
		return
	}
	list, err := s.st.ListVolumes(a.ID)
	if err != nil {
		log.Printf("list volumes: %v", err)
		writeError(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	out := make([]map[string]any, 0, len(list))
	for _, v := range list {
		out = append(out, volumeJSON(v))
	}
	writeJSON(w, http.StatusOK, map[string]any{"volumes": out})
}

// removeVolume is the shared core of handleDeleteVolume and its UI twin:
// delete the DB row and, only with purge, the cluster PVC. A purge with no
// kube client fails with errKubeUnavailable BEFORE the row is touched so the
// volume never silently detaches while its data lingers unaddressed. The row
// is restored if the PVC delete or live apply fails.
func (s *server) removeVolume(ctx context.Context, p store.Project, env store.Environment, a store.App, name string, purge bool) error {
	if a.Ejected {
		return errAppEjected
	}
	if purge && s.kube == nil {
		return errKubeUnavailable
	}
	vols, err := s.st.ListVolumes(a.ID)
	if err != nil {
		return err
	}
	var prev *store.Volume
	for i := range vols {
		if vols[i].Name == name {
			v := vols[i]
			prev = &v
			break
		}
	}
	if prev == nil {
		return store.ErrNotFound
	}
	if err := s.st.DeleteVolume(a.ID, name); err != nil {
		return err
	}
	restore := func() {
		if _, rerr := s.st.AddVolume(a.ID, prev.Name, prev.Path, prev.SizeGB); rerr != nil {
			log.Printf("rollback remove volume %s: %v", name, rerr)
		}
	}
	if purge {
		if err := s.kube.DeletePVC(ctx, env.Namespace, render.VolumeClaimName(a.Name, name)); err != nil {
			restore()
			return err
		}
	}
	if err := s.syncIfLiveErr(ctx, p, env, a); err != nil {
		restore()
		return &volumeApplyError{err: fmt.Errorf("apply volume change: %w", err)}
	}
	return nil
}

func (s *server) handleDeleteVolume(w http.ResponseWriter, r *http.Request, u store.User) {
	p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
	if !ok {
		return
	}
	a, ok := s.requireApp(w, p, env, r.PathValue("app"))
	if !ok {
		return
	}

	name := r.PathValue("name")
	q := r.URL.Query().Get("purge")
	purge := q == "true" || q == "1"

	if err := s.removeVolume(r.Context(), p, env, a, name, purge); err != nil {
		status, code, msg := classifyVolumeError(err)
		if status == http.StatusInternalServerError {
			log.Printf("remove volume: %v", err)
		}
		writeError(w, status, code, msg)
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"removed": name, "purged": purge})
}

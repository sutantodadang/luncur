package server

import (
	"bytes"
	"log"
	"net/http"
)

// uiLiveRequest selects read-only operator fragments, never the full page or
// its configuration secrets. It goes through the same authenticated page
// handlers and project/environment membership checks as navigation.
func uiLiveRequest(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get("X-Luncur-Live") == "1"
}

// renderUILive writes one coherent snapshot for the currently visible page.
// The browser applies only named regions, so forms, logs and unrelated UI
// stay mounted. No extra endpoint, write permission, or background worker
// is needed. Unknown pages aren't polled by the client.
func (s *server) renderUILive(w http.ResponseWriter, page string, data any) {
	regions := []string{"workspace-tree"}
	switch page {
	case "projects.html":
		regions = append(regions, "projects-live")
	case "apps.html":
		regions = append(regions, "apps-live", "project-addons-live", "project-pipelines-live")
	case "nodes.html":
		regions = append(regions, "nodes-live", "gpu-instances-live")
	case "pipeline.html":
		regions = append(regions, "pipeline-runs-live")
	case "app.html":
		regions = append(regions, "app-address", "app-state")
		m, _ := data.(map[string]any)
		switch m["Tab"] {
		case string(tabOverview):
			regions = append(regions, "overview-live")
		case string(tabShip):
			regions = append(regions, "rollout-live", "deploy-history-live")
		case string(tabObserve):
			regions = append(regions, "log-source-live", "pods-live")
		case string(tabWire):
			regions = append(regions, "domains-live")
		case string(tabData):
			regions = append(regions, "volumes-live", "app-addons-live")
		case string(tabJobs):
			regions = append(regions, "runs-live", "sweeps-live", "cron-runs-live")
		}
	}
	var buf bytes.Buffer
	for _, name := range regions {
		if err := s.tmpl.ExecuteTemplate(&buf, name, data); err != nil {
			log.Printf("render live %s: %v", name, err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Luncur-Live", "1")
	_, _ = w.Write(buf.Bytes())
}

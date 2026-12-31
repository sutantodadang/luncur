// Package services contains UI live-request detection and partial render policy.
package services

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
)

const (
	LiveHeader = "X-Luncur-Live"
	LiveValue  = "1"
)

// Template is the subset of html/template.Template used to render a snapshot.
type Template interface {
	ExecuteTemplate(w io.Writer, name string, data any) error
}

// Service detects live requests and renders the named partial regions for a page.
type Service interface {
	IsLiveRequest(r *http.Request) bool
	Regions(page string, data any) []string
	Render(tmpl Template, page string, data any) ([]byte, error)
}

type LiveService struct{}

func NewService() *LiveService {
	return &LiveService{}
}

// IsLiveRequest selects read-only operator fragments, never the full page or
// its configuration secrets. It goes through the same authenticated page
// handlers and project/environment membership checks as navigation.
func (s *LiveService) IsLiveRequest(r *http.Request) bool {
	return r.Method == http.MethodGet && r.Header.Get(LiveHeader) == LiveValue
}

// Regions lists the template defines polled for the currently visible page.
// Unknown pages only refresh the workspace tree; the browser never polls them.
func (s *LiveService) Regions(page string, data any) []string {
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
		case "overview":
			regions = append(regions, "overview-live")
		case "ship":
			regions = append(regions, "rollout-live", "deploy-history-live")
		case "observe":
			regions = append(regions, "log-source-live", "pods-live")
		case "wire":
			regions = append(regions, "domains-live")
		case "data":
			regions = append(regions, "volumes-live", "app-addons-live")
		case "jobs":
			regions = append(regions, "runs-live", "sweeps-live", "cron-runs-live")
		}
	}
	return regions
}

// Render writes one coherent snapshot for the currently visible page. The
// browser applies only named regions, so forms, logs and unrelated UI stay
// mounted. No extra endpoint, write permission, or background worker is
// needed.
func (s *LiveService) Render(tmpl Template, page string, data any) ([]byte, error) {
	var buf bytes.Buffer
	for _, name := range s.Regions(page, data) {
		if err := tmpl.ExecuteTemplate(&buf, name, data); err != nil {
			return nil, fmt.Errorf("render live %s: %w", name, err)
		}
	}
	return buf.Bytes(), nil
}

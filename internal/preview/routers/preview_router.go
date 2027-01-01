// Package routers registers preview environment API, UI and project webhook routes.
package routers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/sutantodadang/luncur/internal/preview/services"
	"github.com/sutantodadang/luncur/internal/store"
)

type projectWebhookPayload struct {
	Ref         string `json:"ref"`
	ObjectKind  string `json:"object_kind"`
	Deleted     bool   `json:"deleted"`
	PullRequest struct {
		Action string `json:"action"`
		Head   struct {
			Ref string `json:"ref"`
		} `json:"head"`
	} `json:"pull_request"`
	ObjectAttributes struct {
		Action       string `json:"action"`
		SourceBranch string `json:"source_branch"`
	} `json:"object_attributes"`
}

func (p projectWebhookPayload) branch() (string, bool) {
	branch := strings.TrimPrefix(p.Ref, "refs/heads/")
	isDelete := p.Deleted
	if p.PullRequest.Action == "closed" {
		isDelete = true
		if branch == "" {
			branch = p.PullRequest.Head.Ref
		}
	} else if p.ObjectAttributes.Action == "close" || p.ObjectAttributes.Action == "merge" {
		isDelete = true
		if branch == "" {
			branch = p.ObjectAttributes.SourceBranch
		}
	}
	return branch, isDelete
}

type Dependencies struct {
	Service             services.Service
	Authed              func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	UIPage              func(func(http.ResponseWriter, *http.Request, store.User)) http.HandlerFunc
	ResolveProjectRead  func(http.ResponseWriter, *http.Request, store.User) (store.Project, bool)
	ResolveProjectWrite func(http.ResponseWriter, *http.Request, store.User) (store.Project, bool)
	CheckKube           func(http.ResponseWriter) bool
	Replay              func(http.ResponseWriter, *http.Request, string) bool
	MarkAudit           func(context.Context, string)
	Flash               func(http.ResponseWriter, string, string)
}

const maxBody = 1 << 20

func RegisterRoutes(mux *http.ServeMux, d Dependencies) {
	mux.HandleFunc("POST /v1/projects/{project}/previews", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectWrite(w, r, u)
		if !ok {
			return
		}
		if !d.CheckKube(w) {
			return
		}
		var req struct {
			Branch string `json:"branch"`
			From   string `json:"from"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if req.Branch == "" {
			writeError(w, http.StatusBadRequest, "bad_request", "branch is required")
			return
		}
		env, err := d.Service.CreatePreview(r.Context(), p, req.Branch, req.From)
		if err != nil {
			switch {
			case errors.Is(err, services.ErrBaseNotFound):
				writeError(w, http.StatusBadRequest, "bad_request", "no such base environment")
			case errors.Is(err, services.ErrBaseNotStanding):
				writeError(w, http.StatusBadRequest, "bad_request", "base environment must be a standing environment")
			default:
				log.Printf("create preview: %v", err)
				writeError(w, http.StatusInternalServerError, "internal", "internal error")
			}
			return
		}
		writeJSON(w, http.StatusCreated, d.Service.PreviewJSON(r.Context(), p, env))
	}))

	mux.HandleFunc("GET /v1/projects/{project}/previews", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectRead(w, r, u)
		if !ok {
			return
		}
		out, err := d.Service.ListPreviews(r.Context(), p)
		if err != nil {
			log.Printf("list previews: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))

	mux.HandleFunc("DELETE /v1/projects/{project}/previews/{name}", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectWrite(w, r, u)
		if !ok {
			return
		}
		if err := d.Service.DeletePreview(r.Context(), p, r.PathValue("name")); err != nil {
			if errors.Is(err, services.ErrNoPreview) {
				writeError(w, http.StatusNotFound, "not_found", "no such preview environment")
				return
			}
			log.Printf("delete preview: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("POST /v1/projects/{project}/webhook/secret", d.Authed(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectWrite(w, r, u)
		if !ok {
			return
		}
		secretHex, err := d.Service.EnableProjectWebhook(r.Context(), p)
		if err != nil {
			if errors.Is(err, services.ErrSealerUnavailable) {
				writeError(w, http.StatusServiceUnavailable, "sealer_unavailable", services.ErrSealerUnavailable.Error())
				return
			}
			log.Printf("generate project webhook secret: %v", err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"path": "/v1/projects/" + p.Name + "/webhook", "secret": secretHex,
		})
	}))

	mux.HandleFunc("POST /v1/projects/{project}/webhook", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			unauthorized(w)
			return
		}
		p, err := d.Service.AuthenticateProjectWebhook(r.Context(), r.PathValue("project"), r.Header, body)
		if err != nil {
			unauthorized(w)
			return
		}
		if d.Replay != nil && d.Replay(w, r, "project:"+p.Name) {
			return
		}
		if d.MarkAudit != nil {
			d.MarkAudit(r.Context(), r.Pattern)
		}
		if r.Header.Get("X-GitHub-Event") == "ping" {
			writeJSON(w, http.StatusOK, map[string]any{"pong": true})
			return
		}
		var payload projectWebhookPayload
		if err := json.Unmarshal(body, &payload); err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "invalid JSON body")
			return
		}
		if payload.ObjectKind != "" && payload.ObjectKind != "push" && payload.ObjectKind != "merge_request" {
			writeJSON(w, http.StatusOK, map[string]any{"skipped": "event"})
			return
		}
		branch, isDelete := payload.branch()
		if branch == "" {
			writeJSON(w, http.StatusOK, map[string]any{"skipped": "no_branch"})
			return
		}
		if err := d.Service.RouteBranch(r.Context(), p, branch, isDelete); err != nil {
			log.Printf("project webhook: route branch %q: %v", branch, err)
			writeError(w, http.StatusInternalServerError, "internal", "internal error")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"branch": branch, "deleted": isDelete})
	})

	mux.HandleFunc("POST /ui/projects/{project}/previews/delete", d.UIPage(func(w http.ResponseWriter, r *http.Request, u store.User) {
		p, ok := d.ResolveProjectWrite(w, r, u)
		if !ok {
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid form", http.StatusBadRequest)
			return
		}
		if err := d.Service.DeletePreview(r.Context(), p, r.PostFormValue("name")); err != nil {
			if errors.Is(err, services.ErrNoPreview) {
				http.Error(w, "no such preview environment", http.StatusNotFound)
				return
			}
			log.Printf("ui delete preview: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		d.Flash(w, "ok", "preview deleted")
		http.Redirect(w, r, "/ui/projects/"+p.Name, http.StatusSeeOther)
	}))
}

func unauthorized(w http.ResponseWriter) {
	writeError(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

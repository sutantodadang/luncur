// Package services contains app webhook secret, signature and trigger policy.
package services

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/sutantodadang/luncur/internal/webhooks/repositories"
)

var (
	ErrNotGitApp         = errors.New("webhooks require a git-source app")
	ErrSealerUnavailable = errors.New("sealer is not configured")
	ErrAppEjected        = errors.New("app is ejected from luncur management")
	ErrKubeUnavailable   = errors.New("kubernetes is not configured")
	ErrBuildUnavailable  = errors.New("server has no data directory configured")
	ErrUnauthorized      = errors.New("unauthorized")
	ErrBadRequest        = errors.New("invalid JSON body")
)

var DeliveryHeaders = []string{"X-GitHub-Delivery", "X-Gitea-Delivery", "X-Gitlab-Event-UUID", "X-Luncur-Delivery"}

type Dependencies struct {
	Repository      repositories.Repository
	SealerAvailable func() bool
	Seal            func([]byte) ([]byte, error)
	Unseal          func([]byte) ([]byte, error)
	DeployGit       func(ctx context.Context, p repositories.Project, a repositories.App) (repositories.Deployment, error)
	MarkAudit       func(ctx context.Context, pattern string)
}

type TriggerResult struct {
	Kind         string
	DeploymentID string
}

type Service interface {
	Path(project, app string) string
	Enable(ctx context.Context, app repositories.App) (string, error)
	Disable(ctx context.Context, app repositories.App) error
	Show(app repositories.App) bool
	Trigger(ctx context.Context, projectName, appName, pattern string, headers http.Header, body []byte) (TriggerResult, error)
	Replay(ctx context.Context, headers http.Header, scope string) bool
}

type WebhookService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *WebhookService {
	return &WebhookService{deps: deps}
}

func (s *WebhookService) Path(project, app string) string {
	return WebhookPath(project, app)
}

func WebhookPath(project, app string) string {
	return "/hooks/apps/" + project + "/" + app
}

func (s *WebhookService) Enable(ctx context.Context, app repositories.App) (string, error) {
	if app.SourceType != "git" {
		return "", ErrNotGitApp
	}
	if s.deps.SealerAvailable == nil || !s.deps.SealerAvailable() {
		return "", ErrSealerUnavailable
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	secretHex := hex.EncodeToString(raw)
	sealed, err := s.deps.Seal([]byte(secretHex))
	if err != nil {
		return "", err
	}
	if err := s.deps.Repository.SetSecret(ctx, app.ID, sealed); err != nil {
		return "", err
	}
	return secretHex, nil
}

func (s *WebhookService) Disable(ctx context.Context, app repositories.App) error {
	return s.deps.Repository.SetSecret(ctx, app.ID, nil)
}

func (s *WebhookService) Show(app repositories.App) bool {
	return app.WebhookSecret != nil
}

func (s *WebhookService) Trigger(ctx context.Context, projectName, appName, pattern string, headers http.Header, body []byte) (TriggerResult, error) {
	unauthorized := func() (TriggerResult, error) { return TriggerResult{}, ErrUnauthorized }
	p, err := s.deps.Repository.GetProject(ctx, projectName)
	if err != nil {
		return unauthorized()
	}
	a, err := s.deps.Repository.GetApp(ctx, p.ID, appName)
	if err != nil {
		return unauthorized()
	}
	if a.WebhookSecret == nil || s.deps.SealerAvailable == nil || !s.deps.SealerAvailable() {
		return unauthorized()
	}
	plain, err := s.deps.Unseal(a.WebhookSecret)
	if err != nil {
		return unauthorized()
	}
	if !VerifyWebhook(headers, body, string(plain)) {
		return unauthorized()
	}
	if duplicate := s.Replay(ctx, headers, "app:"+p.Name+"/"+a.Name); duplicate {
		return TriggerResult{Kind: "duplicate"}, nil
	}
	if s.deps.MarkAudit != nil {
		s.deps.MarkAudit(ctx, pattern)
	}
	if headers.Get("X-GitHub-Event") == "ping" {
		return TriggerResult{Kind: "pong"}, nil
	}
	var payload struct {
		Ref        string `json:"ref"`
		ObjectKind string `json:"object_kind"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return TriggerResult{}, ErrBadRequest
	}
	if payload.ObjectKind != "" && payload.ObjectKind != "push" {
		return TriggerResult{Kind: "skipped_event"}, nil
	}
	branch := a.GitBranch
	if branch == "" {
		branch = "main"
	}
	if payload.Ref != "refs/heads/"+branch {
		return TriggerResult{Kind: "skipped_branch"}, nil
	}
	if a.Ejected {
		return TriggerResult{}, ErrAppEjected
	}
	latest, err := s.deps.Repository.LatestDeployment(ctx, a.ID)
	if err == nil {
		if latest.Status == "building" {
			return TriggerResult{Kind: "in_progress", DeploymentID: latest.ID}, nil
		}
	} else if !errors.Is(err, repositories.ErrNotFound) {
		log.Printf("webhook latest deployment: %v", err)
		return TriggerResult{}, err
	}
	d, err := s.deps.DeployGit(ctx, p, a)
	if err != nil {
		return TriggerResult{}, err
	}
	return TriggerResult{Kind: "deployment", DeploymentID: d.ID}, nil
}

func (s *WebhookService) Replay(ctx context.Context, headers http.Header, scope string) bool {
	for _, h := range DeliveryHeaders {
		id := strings.TrimSpace(headers.Get(h))
		if id == "" {
			continue
		}
		if len(id) > 200 {
			id = id[:200]
		}
		fresh, err := s.deps.Repository.RecordDelivery(ctx, scope+":"+id)
		if err != nil {
			log.Printf("webhook delivery dedupe: %v", err)
			return false
		}
		return !fresh
	}
	return false
}

func VerifyWebhook(headers http.Header, body []byte, secret string) bool {
	if sig := headers.Get("X-Hub-Signature-256"); sig != "" {
		const prefix = "sha256="
		if !strings.HasPrefix(sig, prefix) {
			return false
		}
		want, err := hex.DecodeString(strings.TrimPrefix(sig, prefix))
		if err != nil {
			return false
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		return hmac.Equal(mac.Sum(nil), want)
	}
	if tok := headers.Get("X-Gitlab-Token"); tok != "" {
		return subtle.ConstantTimeCompare([]byte(tok), []byte(secret)) == 1
	}
	return false
}

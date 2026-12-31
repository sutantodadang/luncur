package server

import (
	"context"
	"errors"
	"net/http"

	auditrouters "github.com/sutantodadang/luncur/internal/audit/routers"
	"github.com/sutantodadang/luncur/internal/store"
	webhookrepositories "github.com/sutantodadang/luncur/internal/webhooks/repositories"
	webhookrouters "github.com/sutantodadang/luncur/internal/webhooks/routers"
	webhookservices "github.com/sutantodadang/luncur/internal/webhooks/services"
)

const webhookMaxBody = 1 << 20

func webhookUnauthorized(w http.ResponseWriter) {
	webhookrouters.Unauthorized(w)
}

func webhookPath(project, app string) string {
	return webhookservices.WebhookPath(project, app)
}

func verifyWebhook(r *http.Request, body []byte, secret string) bool {
	return webhookservices.VerifyWebhook(r.Header, body, secret)
}

func (s *server) webhookReplay(w http.ResponseWriter, r *http.Request, scope string) bool {
	if s.webhooks == nil {
		return false
	}
	if !s.webhooks.Replay(r.Context(), r.Header, scope) {
		return false
	}
	writeJSON(w, http.StatusOK, map[string]any{"duplicate": true})
	return true
}

func webhookResolved(p store.Project, a store.App) webhookrouters.Resolved {
	return webhookrouters.Resolved{
		Project: webhookrepositories.Project{ID: p.ID, Name: p.Name},
		App: webhookrepositories.App{
			ID: a.ID, Name: a.Name, SourceType: a.SourceType, GitBranch: a.GitBranch,
			Ejected: a.Ejected, WebhookSecret: a.WebhookSecret, EnvironmentID: a.EnvironmentID,
		},
	}
}

func (s *server) newWebhookService(st *store.Store) webhookservices.Service {
	return webhookservices.NewService(webhookservices.Dependencies{
		Repository:      webhookrepositories.NewStoreWebhookRepository(st),
		SealerAvailable: func() bool { return s.sealer != nil },
		Seal: func(raw []byte) ([]byte, error) {
			if s.sealer == nil {
				return nil, webhookservices.ErrSealerUnavailable
			}
			return s.sealer.Seal(raw)
		},
		Unseal: func(raw []byte) ([]byte, error) {
			if s.sealer == nil {
				return nil, webhookservices.ErrSealerUnavailable
			}
			return s.sealer.Open(raw)
		},
		DeployGit: func(ctx context.Context, p webhookrepositories.Project, a webhookrepositories.App) (webhookrepositories.Deployment, error) {
			sp, err := s.st.GetProjectByID(p.ID)
			if err != nil {
				return webhookrepositories.Deployment{}, err
			}
			se, err := s.st.GetEnvironmentByID(a.EnvironmentID)
			if err != nil {
				return webhookrepositories.Deployment{}, err
			}
			sa, err := s.st.GetAppByID(a.ID)
			if err != nil {
				return webhookrepositories.Deployment{}, err
			}
			d, err := s.deployGitApp(sp, se, sa, 0)
			if err != nil {
				switch {
				case errors.Is(err, errKubeUnavailable):
					return webhookrepositories.Deployment{}, webhookservices.ErrKubeUnavailable
				case errors.Is(err, errBuildUnavailable):
					return webhookrepositories.Deployment{}, webhookservices.ErrBuildUnavailable
				default:
					return webhookrepositories.Deployment{}, err
				}
			}
			return webhookrepositories.Deployment{ID: d.ID, Status: d.Status}, nil
		},
		MarkAudit: func(ctx context.Context, pattern string) {
			if info := auditrouters.FromContext(ctx); info != nil {
				info.Email = "webhook"
				info.Pattern = pattern
			}
		},
	})
}

package server

import (
	"context"
	"time"

	auditrouters "github.com/sutantodadang/luncur/internal/audit/routers"
	previewrepositories "github.com/sutantodadang/luncur/internal/preview/repositories"
	previewservices "github.com/sutantodadang/luncur/internal/preview/services"
	"github.com/sutantodadang/luncur/internal/store"
)

const previewLastActiveLayout = previewservices.LastActiveLayout
const maxSanitizedBranch = previewservices.MaxSanitizedBranch

func sanitizeBranch(b string) string {
	return previewservices.SanitizeBranch(b)
}

func (s *server) newPreviewService(st *store.Store) previewservices.Service {
	return previewservices.NewService(previewservices.Dependencies{
		Repository:      previewrepositories.NewStorePreviewRepository(st),
		SealerAvailable: func() bool { return s.sealer != nil },
		Seal: func(raw []byte) ([]byte, error) {
			if s.sealer == nil {
				return nil, previewservices.ErrSealerUnavailable
			}
			return s.sealer.Seal(raw)
		},
		Open: func(raw []byte) ([]byte, error) {
			if s.sealer == nil {
				return nil, previewservices.ErrSealerUnavailable
			}
			return s.sealer.Open(raw)
		},
		KubeAvailable:   func() bool { return s.kube != nil },
		DeleteNamespace: func(ctx context.Context, ns string) error { return s.kube.DeleteNamespace(ctx, ns) },
		EnsureEnvNamespace: func(ctx context.Context, env store.Environment) error {
			return s.ensureEnvNamespace(ctx, env)
		},
		DeployGitApp: func(ctx context.Context, p store.Project, env store.Environment, a store.App) error {
			_, err := s.deployGitApp(p, env, a, 0)
			return err
		},
		CreateAddon: func(ctx context.Context, p store.Project, env store.Environment, typ, name, version string, sizeGB int, appName string) (store.Addon, error) {
			return s.createAddon(ctx, p, env, typ, name, version, sizeGB, appName)
		},
		ExecAvailable: func() bool { return s.execer != nil },
		DumpAddon: func(ctx context.Context, ad store.Addon) ([]byte, error) {
			dump, _, err := s.dumpAddon(ctx, ad)
			return dump, err
		},
		RestoreAddon: func(ctx context.Context, ad store.Addon, dump []byte) error {
			return s.restoreAddon(ctx, ad, dump)
		},
		AppURL: func(p store.Project, env store.Environment, a store.App) string {
			return s.appURLForEnv(a, env.Name, p.DefaultEnv)
		},
		Now: func() time.Time { return s.nowFn() },
		MarkAudit: func(ctx context.Context, pattern string) {
			if info := auditrouters.FromContext(ctx); info != nil {
				info.Email = "webhook"
				info.Pattern = pattern
			}
		},
	})
}

func (s *server) routeBranch(ctx context.Context, p store.Project, branch string, isDelete bool) error {
	return s.preview.RouteBranch(ctx, p, branch, isDelete)
}

func (s *server) teardownPreview(ctx context.Context, p store.Project, env store.Environment) error {
	return s.preview.TeardownPreview(ctx, p, env)
}

func (s *server) reapPreviews(ctx context.Context) {
	s.preview.ReapPreviews(ctx)
}

func (s *server) ensurePreview(ctx context.Context, p store.Project, branch string) (store.Environment, error) {
	return s.preview.EnsurePreview(ctx, p, branch)
}

func (s *server) cloneEnvAddons(ctx context.Context, base, target store.Environment) (int, []string) {
	return s.preview.CloneEnvAddons(ctx, base, target)
}

func (s *server) StartPreviewReaper(ctx context.Context) {
	tick := time.NewTicker(time.Hour)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			s.reapPreviews(ctx)
		}
	}
}

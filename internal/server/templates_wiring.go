package server

import (
	"context"
	"errors"
	"time"

	"github.com/sutantodadang/luncur/internal/store"
	templaterepositories "github.com/sutantodadang/luncur/internal/templates/repositories"
	templateservices "github.com/sutantodadang/luncur/internal/templates/services"
)

// Test seams.
var (
	templateAddonWait = 5 * time.Minute
	templateAddonPoll = 3 * time.Second
)

type installResult = templateservices.Result

func (s *server) newTemplateService(st *store.Store) templateservices.TemplateService {
	return templateservices.NewService(templateservices.Dependencies{
		Repository:      templaterepositories.NewStoreTemplateRepository(st),
		SealerAvailable: func() bool { return s.sealer != nil },
		CreateAddon: func(ctx context.Context, p templaterepositories.Project, env templaterepositories.Environment, typ, name string, sizeGB int, appName string) (templaterepositories.Addon, error) {
			sp, err := s.st.GetProjectByID(p.ID)
			if err != nil {
				return templaterepositories.Addon{}, err
			}
			se, err := s.st.GetEnvironmentByID(env.ID)
			if err != nil {
				return templaterepositories.Addon{}, err
			}
			ad, err := s.createAddon(ctx, sp, se, typ, name, "", sizeGB, appName)
			if err != nil {
				return templaterepositories.Addon{}, err
			}
			creds, err := s.unsealCreds(ad)
			if err != nil {
				return templaterepositories.Addon{}, err
			}
			_, url := addonKeyURL(ad.Type, ad.Name, env.Namespace, creds)
			return templaterepositories.Addon{
				ID: ad.ID, Type: ad.Type, Name: ad.Name,
				Creds: templaterepositories.Credentials{User: creds.User, Password: creds.Password, DB: creds.DB, URL: url},
			}, nil
		},
		SetEnvBulk: func(ctx context.Context, p templaterepositories.Project, env templaterepositories.Environment, a templaterepositories.App, vars map[string]string) error {
			sp, err := s.st.GetProjectByID(p.ID)
			if err != nil {
				return err
			}
			se, err := s.st.GetEnvironmentByID(env.ID)
			if err != nil {
				return err
			}
			sa, err := s.st.GetAppByID(a.ID)
			if err != nil {
				return err
			}
			return s.setAppEnvBulk(ctx, sp, se, sa, vars)
		},
		AppURL: func(a templaterepositories.App, env, defaultEnv string) string {
			return s.appURLForEnv(store.App{ID: a.ID, Name: a.Name}, env, defaultEnv)
		},
		HostFor: func(app, env, defaultEnv string) string {
			return hostForEnv(app, env, defaultEnv, s.externalIP)
		},
		StatefulSetReady: func(ctx context.Context, namespace, name string) (bool, error) {
			if s.kube == nil {
				return false, errors.New("kubernetes is not configured")
			}
			return s.kube.StatefulSetReady(ctx, namespace, name)
		},
		BuildLogf: func(d templaterepositories.Deployment, format string, args ...any) {
			s.buildLogf(store.Deployment{ID: d.ID, Seq: d.Seq}, format, args...)
		},
		ApplyImageDeploy: func(ctx context.Context, p templaterepositories.Project, env templaterepositories.Environment, a templaterepositories.App, d templaterepositories.Deployment, image string) error {
			sp, err := s.st.GetProjectByID(p.ID)
			if err != nil {
				return err
			}
			se, err := s.st.GetEnvironmentByID(env.ID)
			if err != nil {
				return err
			}
			sa, err := s.st.GetAppByID(a.ID)
			if err != nil {
				return err
			}
			sd, err := s.st.GetDeployment(d.ID)
			if err != nil {
				return err
			}
			return s.applyImageDeploy(ctx, sp, se, sa, sd, image)
		},
		ParseCPU:    parseCPUMilli,
		ParseMemory: parseMemoryMB,
		AddonWait:   func() time.Duration { return templateAddonWait },
		AddonPoll:   func() time.Duration { return templateAddonPoll },
	})
}

package server

import (
	redeployrepositories "github.com/sutantodadang/luncur/internal/redeploy/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

func redeployProject(p store.Project) redeployrepositories.Project {
	return redeployrepositories.Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv}
}

func redeployEnvironment(e store.Environment) redeployrepositories.Environment {
	return redeployrepositories.Environment{ID: e.ID, Name: e.Name, Namespace: e.Namespace}
}

func redeployApp(a store.App) redeployrepositories.App {
	return redeployrepositories.App{
		ID: a.ID, Name: a.Name, EnvironmentID: a.EnvironmentID,
		SourceType: a.SourceType, Ejected: a.Ejected,
	}
}

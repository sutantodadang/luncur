package server

import (
	"context"

	namespacesrepositories "github.com/sutantodadang/luncur/internal/namespaces/repositories"
	namespaceservices "github.com/sutantodadang/luncur/internal/namespaces/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) namespaceService() *namespaceservices.Service {
	return namespaceservices.NewService(namespacesrepositories.NewStoreNamespaceRepository(s.st))
}

// addonNamespace resolves the Kubernetes namespace an addon's pod runs in.
func (s *server) addonNamespace(ad store.Addon) (string, error) {
	return s.namespaceService().AddonNamespace(context.Background(), ad)
}

// appNamespace resolves the Kubernetes namespace an app's objects live in.
func (s *server) appNamespace(a store.App) (string, error) {
	return s.namespaceService().AppNamespace(context.Background(), a)
}

// appEnvironment resolves the environment an app lives in.
func (s *server) appEnvironment(a store.App) (store.Environment, error) {
	return s.namespaceService().AppEnvironment(context.Background(), a)
}

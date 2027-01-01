// Package services contains MLflow UI proxy target resolution and access policy.
package services

import (
	"context"
	"errors"
	"fmt"
	"net/url"

	"github.com/sutantodadang/luncur/internal/addon"
	"github.com/sutantodadang/luncur/internal/mlflowproxy/repositories"
	"github.com/sutantodadang/luncur/internal/store"
)

var ErrNotFound = repositories.ErrNotFound

type Dependencies struct {
	Repository     repositories.Repository
	AddonNamespace func(ctx context.Context, ad store.Addon) (string, error)
	ProxyTargetFn  func(addonNS string, ad store.Addon) *url.URL
}

type Service interface {
	Resolve(ctx context.Context, namespace, name string, u store.User) (*url.URL, error)
}

type MLflowProxyService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *MLflowProxyService {
	return &MLflowProxyService{deps: deps}
}

func ProxyTarget(addonNS string, ad store.Addon) *url.URL {
	return &url.URL{
		Scheme: "http",
		Host:   fmt.Sprintf("%s.%s:%d", addon.ServiceName(ad.Name), addonNS, addon.MLflowPort),
	}
}

// Resolve applies the project-membership policy and returns the in-cluster
// Service URL for the named mlflow addon.
func (s *MLflowProxyService) Resolve(ctx context.Context, namespace, name string, u store.User) (*url.URL, error) {
	projects, err := s.deps.Repository.ListProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %v", err)
	}
	var p store.Project
	found := false
	for _, pr := range projects {
		if pr.Namespace == namespace {
			p, found = pr, true
			break
		}
	}
	if !found {
		return nil, ErrNotFound
	}
	if u.Role != "admin" {
		ok, err := s.deps.Repository.IsMember(ctx, p.ID, u.ID)
		if err != nil || !ok {
			return nil, ErrNotFound
		}
	}
	ad, err := s.deps.Repository.GetAddon(ctx, p.ID, name)
	if errors.Is(err, repositories.ErrNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get addon: %v", err)
	}
	if ad.Type != "mlflow" {
		return nil, ErrNotFound
	}
	if s.deps.AddonNamespace == nil {
		return nil, errors.New("resolve addon namespace: unavailable")
	}
	addonNS, err := s.deps.AddonNamespace(ctx, ad)
	if err != nil {
		return nil, fmt.Errorf("resolve addon namespace: %v", err)
	}
	if s.deps.ProxyTargetFn != nil {
		return s.deps.ProxyTargetFn(addonNS, ad), nil
	}
	return ProxyTarget(addonNS, ad), nil
}

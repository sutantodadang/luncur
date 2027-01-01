// Package services contains custom-domain validation and certificate orchestration.
package services

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/sutantodadang/luncur/internal/certificates/repositories"
)

var hostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

type Service struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) AddDomain(ctx context.Context, appID int64, hostname string) (repositories.Domain, error) {
	h := strings.ToLower(strings.TrimSpace(hostname))
	// One leading "*." makes a wildcard; the remainder must be a normal
	// hostname either way. Policy (wildcards need a dns provider) is the
	// server's job — here it's just an ordinary hostname value.
	base, _ := strings.CutPrefix(h, "*.")
	if strings.Contains(base, "*") || !hostnameRe.MatchString(base) {
		return repositories.Domain{}, fmt.Errorf("invalid hostname %q", hostname)
	}
	d, err := s.repo.AddDomain(ctx, appID, h)
	if errors.Is(err, repositories.ErrDuplicate) {
		return repositories.Domain{}, fmt.Errorf("hostname %q is already registered", h)
	}
	return d, err
}

func (s *Service) ListDomains(ctx context.Context, appID int64) ([]repositories.Domain, error) {
	return s.repo.ListDomains(ctx, appID)
}

func (s *Service) AllDomains(ctx context.Context) ([]repositories.Domain, error) {
	return s.repo.AllDomains(ctx)
}

func (s *Service) DeleteDomain(ctx context.Context, appID int64, hostname string) error {
	return s.repo.DeleteDomain(ctx, appID, strings.ToLower(hostname))
}

func (s *Service) SetDomainCert(ctx context.Context, id int64, status, certErr, expiresAt string) error {
	return s.repo.SetDomainCert(ctx, id, status, certErr, expiresAt)
}

func (s *Service) SaveDomainCertificate(ctx context.Context, d repositories.Domain, c repositories.CertificateState) error {
	return s.repo.SaveDomainCertificate(ctx, d, c)
}

func (s *Service) PanelCertificate(ctx context.Context) (string, repositories.CertificateState, error) {
	return s.repo.PanelCertificate(ctx)
}

func (s *Service) SetPanelDomain(ctx context.Context, host, status string) error {
	return s.repo.SetPanelDomain(ctx, host, status)
}

func (s *Service) SavePanelCertificate(ctx context.Context, host string, c repositories.CertificateState) error {
	return s.repo.SavePanelCertificate(ctx, host, c)
}

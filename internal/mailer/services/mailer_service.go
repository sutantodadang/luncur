// Package services contains SMTP mailer construction and invite email delivery.
package services

import (
	"errors"
	"net/http"
	"strconv"

	invitesrepositories "github.com/sutantodadang/luncur/internal/invites/repositories"
	"github.com/sutantodadang/luncur/internal/mail"
	"github.com/sutantodadang/luncur/internal/mailer/repositories"
)

type Dependencies struct {
	Repository       repositories.Repository
	Mailer           func() (mail.Mailer, error)
	RenderInviteHTML func(role, link, expiresAt string) (string, error)
}

type Service interface {
	SMTPMailer() (mail.Mailer, error)
	EmailInvite(r *http.Request, addr string, inv invitesrepositories.Invite) error
}

type MailerService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *MailerService {
	return &MailerService{deps: deps}
}

// SMTPMailer is the default mailer factory: it builds a mail.SMTP from
// the smtp_* install settings. mail.ErrUnconfigured when smtp_host is
// unset.
func (s *MailerService) SMTPMailer() (mail.Mailer, error) {
	host, err := s.deps.Repository.GetSetting("smtp_host")
	if errors.Is(err, repositories.ErrNotFound) {
		return nil, mail.ErrUnconfigured
	}
	if err != nil {
		return nil, err
	}

	port := 587
	if v, err := s.deps.Repository.GetSetting("smtp_port"); err == nil {
		if n, err := strconv.Atoi(v); err == nil {
			port = n
		}
	}

	user, _ := s.deps.Repository.GetSetting("smtp_user")
	pass := ""
	if user != "" {
		if pass, err = s.deps.Repository.ReadSecret("smtp_pass"); err != nil {
			return nil, err
		}
	}

	from, err := s.deps.Repository.GetSetting("smtp_from")
	if errors.Is(err, repositories.ErrNotFound) {
		from = user
		if from == "" {
			from = "luncur@" + host
		}
	} else if err != nil {
		return nil, err
	}

	return mail.SMTP{Host: host, Port: port, User: user, Pass: pass, From: from}, nil
}

// RequestBaseURL reconstructs the externally visible base URL of the
// request; luncur may sit behind a TLS-terminating proxy, so honor
// X-Forwarded-Proto.
func RequestBaseURL(r *http.Request) string {
	scheme := "http"
	if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}

// EmailInvite sends the registration link for inv to addr. Shared by the
// API and UI invite-create handlers.
func (s *MailerService) EmailInvite(r *http.Request, addr string, inv invitesrepositories.Invite) error {
	m, err := s.deps.Mailer()
	if err != nil {
		return err
	}
	link := RequestBaseURL(r) + "/ui/register?token=" + inv.Token
	text := "You have been invited to luncur (role " + inv.Role + ").\n\n" +
		"Register here: " + link + "\n\n" +
		"The link is single-use and expires " + inv.ExpiresAt + ".\n"
	html, err := s.deps.RenderInviteHTML(inv.Role, link, inv.ExpiresAt)
	if err != nil {
		return err
	}
	return m.Send(addr, "You're invited to luncur", text, html)
}

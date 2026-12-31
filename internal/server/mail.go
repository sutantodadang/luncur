package server

import (
	"net/http"

	invitesrepositories "github.com/sutantodadang/luncur/internal/invites/repositories"
	"github.com/sutantodadang/luncur/internal/mail"
	mailerrepositories "github.com/sutantodadang/luncur/internal/mailer/repositories"
	mailerservices "github.com/sutantodadang/luncur/internal/mailer/services"
)

func (s *server) mailerService() mailerservices.Service {
	if s.mailerSvc == nil {
		s.mailerSvc = mailerservices.NewService(mailerservices.Dependencies{
			Repository:       mailerrepositories.NewStoreMailerRepository(s.st, s.settingSecrets),
			Mailer:           func() (mail.Mailer, error) { return s.mailer() },
			RenderInviteHTML: renderInviteHTML,
		})
	}
	return s.mailerSvc
}

// smtpMailer is the default mailer factory: it builds a mail.SMTP from
// the smtp_* install settings. mail.ErrUnconfigured when smtp_host is
// unset.
func (s *server) smtpMailer() (mail.Mailer, error) {
	return s.mailerService().SMTPMailer()
}

// requestBaseURL reconstructs the externally visible base URL of the
// request; luncur may sit behind a TLS-terminating proxy, so honor
// X-Forwarded-Proto.
func requestBaseURL(r *http.Request) string {
	return mailerservices.RequestBaseURL(r)
}

// emailInvite sends the registration link for inv to addr. Shared by the
// API and UI invite-create handlers.
func (s *server) emailInvite(r *http.Request, addr string, inv invitesrepositories.Invite) error {
	return s.mailerService().EmailInvite(r, addr, inv)
}

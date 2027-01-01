package services

import (
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	invitesrepositories "github.com/sutantodadang/luncur/internal/invites/repositories"
	"github.com/sutantodadang/luncur/internal/mail"
	"github.com/sutantodadang/luncur/internal/mailer/repositories"
)

type fakeRepo struct {
	settings  map[string]string
	secrets   map[string]string
	getErr    error
	secretErr error
	getCalls  []string
}

func (f *fakeRepo) GetSetting(key string) (string, error) {
	f.getCalls = append(f.getCalls, key)
	if f.getErr != nil {
		return "", f.getErr
	}
	if v, ok := f.settings[key]; ok {
		return v, nil
	}
	return "", repositories.ErrNotFound
}

func (f *fakeRepo) ReadSecret(key string) (string, error) {
	if f.secretErr != nil {
		return "", f.secretErr
	}
	if v, ok := f.secrets[key]; ok {
		return v, nil
	}
	return "", errors.New("secret not found")
}

func TestSMTPMailerUnconfigured(t *testing.T) {
	svc := NewService(Dependencies{Repository: &fakeRepo{}})
	if _, err := svc.SMTPMailer(); !errors.Is(err, mail.ErrUnconfigured) {
		t.Fatalf("err = %v, want ErrUnconfigured", err)
	}
	boom := errors.New("db down")
	svc = NewService(Dependencies{Repository: &fakeRepo{getErr: boom}})
	if _, err := svc.SMTPMailer(); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want boom", err)
	}
}

func TestSMTPMailerDefaults(t *testing.T) {
	repo := &fakeRepo{settings: map[string]string{"smtp_host": "mail.example.com"}}
	svc := NewService(Dependencies{Repository: repo})
	m, err := svc.SMTPMailer()
	if err != nil {
		t.Fatal(err)
	}
	smtp, ok := m.(mail.SMTP)
	if !ok {
		t.Fatalf("mailer = %#v, want mail.SMTP", m)
	}
	if smtp.Host != "mail.example.com" || smtp.Port != 587 || smtp.User != "" || smtp.Pass != "" || smtp.From != "luncur@mail.example.com" {
		t.Fatalf("smtp = %+v", smtp)
	}
}

func TestSMTPMailerSettings(t *testing.T) {
	repo := &fakeRepo{
		settings: map[string]string{
			"smtp_host": "mail.example.com",
			"smtp_port": "2525",
			"smtp_user": "bob",
			"smtp_from": "luncur@example.com",
		},
		secrets: map[string]string{"smtp_pass": "hunter2"},
	}
	svc := NewService(Dependencies{Repository: repo})
	m, err := svc.SMTPMailer()
	if err != nil {
		t.Fatal(err)
	}
	smtp := m.(mail.SMTP)
	if smtp.Host != "mail.example.com" || smtp.Port != 2525 || smtp.User != "bob" || smtp.Pass != "hunter2" || smtp.From != "luncur@example.com" {
		t.Fatalf("smtp = %+v", smtp)
	}

	repo.settings["smtp_from"] = ""
	repo.settings["smtp_port"] = "not-a-port"
	m, err = svc.SMTPMailer()
	if err != nil {
		t.Fatal(err)
	}
	smtp = m.(mail.SMTP)
	if smtp.Port != 587 {
		t.Fatalf("invalid port fell back to %d, want 587", smtp.Port)
	}
}

func TestSMTPMailerFromFallsBackToUser(t *testing.T) {
	repo := &fakeRepo{
		settings: map[string]string{"smtp_host": "mail.example.com", "smtp_user": "bob"},
		secrets:  map[string]string{"smtp_pass": "hunter2"},
	}
	m, err := NewService(Dependencies{Repository: repo}).SMTPMailer()
	if err != nil {
		t.Fatal(err)
	}
	if got := m.(mail.SMTP).From; got != "bob" {
		t.Fatalf("from = %q, want bob", got)
	}
}

func TestSMTPMailerErrors(t *testing.T) {
	boom := errors.New("boom")

	repo := &fakeRepo{
		settings:  map[string]string{"smtp_host": "mail.example.com", "smtp_user": "bob"},
		secretErr: boom,
	}
	if _, err := NewService(Dependencies{Repository: repo}).SMTPMailer(); !errors.Is(err, boom) {
		t.Fatalf("secret err = %v, want boom", err)
	}

	repo = &fakeRepo{
		settings: map[string]string{"smtp_host": "mail.example.com", "smtp_from": "x@example.com"},
	}
	repo.getErr = boom
	if _, err := NewService(Dependencies{Repository: repo}).SMTPMailer(); !errors.Is(err, boom) {
		t.Fatalf("get err = %v, want boom", err)
	}
}

func TestRequestBaseURL(t *testing.T) {
	cases := []struct {
		name string
		req  *http.Request
		want string
	}{
		{"plain", httptest.NewRequest(http.MethodGet, "http://luncur.example.com/x", nil), "http://luncur.example.com"},
		{"tls", &http.Request{Host: "luncur.example.com", TLS: &tls.ConnectionState{}}, "https://luncur.example.com"},
		{"forwarded https", func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "http://luncur.example.com/x", nil)
			r.Header.Set("X-Forwarded-Proto", "https")
			return r
		}(), "https://luncur.example.com"},
		{"forwarded http", func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "http://luncur.example.com/x", nil)
			r.Header.Set("X-Forwarded-Proto", "http")
			return r
		}(), "http://luncur.example.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RequestBaseURL(tc.req); got != tc.want {
				t.Fatalf("RequestBaseURL = %q, want %q", got, tc.want)
			}
		})
	}
}

type fakeMailer struct {
	to, subject, text, html string
	err                     error
}

func (f *fakeMailer) Send(to, subject, text, html string) error {
	f.to, f.subject, f.text, f.html = to, subject, text, html
	return f.err
}

func TestEmailInvite(t *testing.T) {
	fm := &fakeMailer{}
	var gotRole, gotLink, gotExpires string
	svc := NewService(Dependencies{
		Repository: &fakeRepo{},
		Mailer:     func() (mail.Mailer, error) { return fm, nil },
		RenderInviteHTML: func(role, link, expiresAt string) (string, error) {
			gotRole, gotLink, gotExpires = role, link, expiresAt
			return "<p>" + role + "</p>", nil
		},
	})
	r := httptest.NewRequest(http.MethodPost, "https://luncur.example.com/v1/invites", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	inv := invitesrepositories.Invite{Token: "tok-1", Role: "member", ExpiresAt: "2027-01-01T00:00:00Z"}
	if err := svc.EmailInvite(r, "new@b.co", inv); err != nil {
		t.Fatal(err)
	}
	link := "https://luncur.example.com/ui/register?token=tok-1"
	if gotRole != "member" || gotLink != link || gotExpires != inv.ExpiresAt {
		t.Fatalf("render args = %q %q %q", gotRole, gotLink, gotExpires)
	}
	if fm.to != "new@b.co" || fm.subject != "You're invited to luncur" || fm.html != "<p>member</p>" {
		t.Fatalf("mail = %+v", fm)
	}
	if !strings.Contains(fm.text, "role member") || !strings.Contains(fm.text, "Register here: "+link) || !strings.Contains(fm.text, "expires "+inv.ExpiresAt) {
		t.Fatalf("text = %q", fm.text)
	}
}

func TestEmailInviteErrors(t *testing.T) {
	boom := errors.New("boom")
	inv := invitesrepositories.Invite{Token: "tok", Role: "member", ExpiresAt: "soon"}
	r := httptest.NewRequest(http.MethodPost, "http://luncur.example.com/v1/invites", nil)

	svc := NewService(Dependencies{
		Repository: &fakeRepo{},
		Mailer:     func() (mail.Mailer, error) { return nil, mail.ErrUnconfigured },
		RenderInviteHTML: func(role, link, expiresAt string) (string, error) {
			t.Fatal("renderer called after mailer error")
			return "", nil
		},
	})
	if err := svc.EmailInvite(r, "new@b.co", inv); !errors.Is(err, mail.ErrUnconfigured) {
		t.Fatalf("mailer err = %v", err)
	}

	svc = NewService(Dependencies{
		Repository:       &fakeRepo{},
		Mailer:           func() (mail.Mailer, error) { return &fakeMailer{}, nil },
		RenderInviteHTML: func(role, link, expiresAt string) (string, error) { return "", boom },
	})
	if err := svc.EmailInvite(r, "new@b.co", inv); !errors.Is(err, boom) {
		t.Fatalf("render err = %v", err)
	}

	svc = NewService(Dependencies{
		Repository:       &fakeRepo{},
		Mailer:           func() (mail.Mailer, error) { return &fakeMailer{err: boom}, nil },
		RenderInviteHTML: func(role, link, expiresAt string) (string, error) { return "<p>x</p>", nil },
	})
	if err := svc.EmailInvite(r, "new@b.co", inv); !errors.Is(err, boom) {
		t.Fatalf("send err = %v", err)
	}
}

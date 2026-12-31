// Package services contains notification event formatting, filtering and delivery.
package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/mail"
	"github.com/sutantodadang/luncur/internal/notifications/repositories"
)

const ErrTailLimit = 300

const DefaultEvents = "deploy_failed,deploy_rolled_back,cert_failed,app_unhealthy,app_down,backup_failed"

var EventNames = map[string]bool{
	"deploy_success": true, "deploy_failed": true, "cert_issued": true, "cert_failed": true,
	"pipeline": true, "app_unhealthy": true, "backup_failed": true,
	"deploy_rolled_back": true, "app_down": true, "app_recovered": true,
}

var Formats = map[string]bool{
	"generic": true, "discord": true, "slack": true, "telegram": true, "email": true,
}

type Event struct {
	Event    string
	Project  string
	App      string
	DeployID string
	Seq      int64
	URL      string
	Err      string
	Message  string
	Explicit bool
	AI       string
}

type SecretReader interface {
	ReadSecret(key string) (string, error)
}

type Dependencies struct {
	Settings   repositories.SettingsRepository
	Secrets    SecretReader
	HTTPClient func() *http.Client
	Mailer     func() (mail.Mailer, error)
	Summarizer func(Event) string
	RenderHTML func(Event) (string, error)
	Now        func() time.Time
}

type Service interface {
	Notify(ev Event)
	Send(ev Event)
}

type NotificationService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *NotificationService {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	return &NotificationService{deps: deps}
}

func ValidEvents(v string) bool {
	if strings.TrimSpace(v) == "" {
		return false
	}
	for _, part := range strings.Split(v, ",") {
		name := strings.TrimSpace(part)
		if name == "" || !EventNames[name] {
			return false
		}
	}
	return true
}

func ParseEvents(csv string) map[string]bool {
	out := map[string]bool{}
	for _, part := range strings.Split(csv, ",") {
		if name := strings.TrimSpace(part); name != "" {
			out[name] = true
		}
	}
	return out
}

func (s *NotificationService) Notify(ev Event) {
	format := s.setting(context.Background(), "notify_format", "generic")
	if format == "email" {
		if s.setting(context.Background(), "notify_email", "") == "" {
			return
		}
	} else {
		url, err := s.secret("notify_url")
		if err != nil || url == "" {
			return
		}
	}
	eventsCSV := s.setting(context.Background(), "notify_events", DefaultEvents)
	if !ev.Explicit && !ParseEvents(eventsCSV)[ev.Event] {
		return
	}
	if len(ev.Err) > ErrTailLimit {
		ev.Err = ev.Err[len(ev.Err)-ErrTailLimit:]
	}
	go func() {
		if ev.Event == "deploy_failed" || ev.Event == "app_unhealthy" {
			if s.deps.Summarizer != nil {
				ev.AI = s.deps.Summarizer(ev)
			}
		}
		s.Send(ev)
	}()
}

func (s *NotificationService) Send(ev Event) {
	ctx := context.Background()
	format := s.setting(ctx, "notify_format", "generic")
	if format == "email" {
		s.sendEmail(ev)
		return
	}
	url, err := s.secret("notify_url")
	if err != nil || url == "" {
		return
	}
	chat := ""
	if format == "telegram" {
		chat = s.setting(ctx, "notify_telegram_chat", "")
		if chat == "" {
			log.Printf("notify: telegram format configured without notify_telegram_chat, skipping %s", ev.Event)
			return
		}
	}
	payload, err := BuildPayload(format, chat, ev, s.deps.Now())
	if err != nil {
		log.Printf("notify: %v", err)
		return
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		log.Printf("notify: build request: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.DefaultClient
	if s.deps.HTTPClient != nil {
		client = s.deps.HTTPClient()
	}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("notify: post %s: %v", ev.Event, err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		log.Printf("notify: %s: server returned %d", ev.Event, resp.StatusCode)
	}
}

func (s *NotificationService) sendEmail(ev Event) {
	csv := s.setting(context.Background(), "notify_email", "")
	if csv == "" {
		log.Printf("notify: email format configured without notify_email, skipping %s", ev.Event)
		return
	}
	var recipients []string
	for _, part := range strings.Split(csv, ",") {
		if addr := strings.TrimSpace(part); addr != "" {
			recipients = append(recipients, addr)
		}
	}
	if len(recipients) == 0 || s.deps.Mailer == nil || s.deps.RenderHTML == nil {
		return
	}
	m, err := s.deps.Mailer()
	if err != nil {
		log.Printf("notify: mailer unavailable, skipping %s: %v", ev.Event, err)
		return
	}
	html, err := s.deps.RenderHTML(ev)
	if err != nil {
		log.Printf("notify: render html for %s: %v", ev.Event, err)
		return
	}
	subject := fmt.Sprintf("[luncur] %s", SubjectLine(ev))
	text := Message(ev)
	for _, addr := range recipients {
		if err := m.Send(addr, subject, text, html); err != nil {
			log.Printf("notify: email %s to %s: %v", ev.Event, addr, err)
		}
	}
}

func (s *NotificationService) setting(ctx context.Context, key, fallback string) string {
	if s.deps.Settings == nil {
		return fallback
	}
	v, err := s.deps.Settings.GetSetting(ctx, key)
	if err != nil || v == "" {
		return fallback
	}
	return v
}

func (s *NotificationService) secret(key string) (string, error) {
	if s.deps.Secrets == nil {
		return "", fmt.Errorf("secret reader unavailable")
	}
	return s.deps.Secrets.ReadSecret(key)
}

func SubjectLine(ev Event) string {
	switch {
	case ev.App != "":
		return fmt.Sprintf("%s - %s/%s", ev.Event, ev.Project, ev.App)
	case ev.Project != "":
		return fmt.Sprintf("%s - %s", ev.Event, ev.Project)
	default:
		return ev.Event
	}
}

type GenericPayload struct {
	Event    string `json:"event"`
	Project  string `json:"project"`
	App      string `json:"app"`
	DeployID string `json:"deploy_id,omitempty"`
	Status   string `json:"status"`
	URL      string `json:"url,omitempty"`
	Error    string `json:"error,omitempty"`
	Message  string `json:"message,omitempty"`
	AI       string `json:"ai,omitempty"`
	Time     string `json:"time"`
}

func Status(event string) string {
	switch event {
	case "deploy_success":
		return "live"
	case "cert_issued":
		return "issued"
	case "pipeline":
		return "info"
	case "deploy_rolled_back":
		return "rolled_back"
	case "app_recovered":
		return "recovered"
	case "app_down":
		return "down"
	default:
		return "failed"
	}
}

func Message(ev Event) string {
	msg := messageBase(ev)
	if ev.AI != "" {
		msg += "\n?? " + ev.AI
	}
	return msg
}

func messageBase(ev Event) string {
	switch ev.Event {
	case "deploy_success":
		return fmt.Sprintf("\u2705 %s/%s deploy #%d live \u2014 %s", ev.Project, ev.App, ev.Seq, ev.URL)
	case "deploy_failed":
		return fmt.Sprintf("\u274C %s/%s deploy #%d failed: %s", ev.Project, ev.App, ev.Seq, ev.Err)
	case "cert_issued":
		return fmt.Sprintf("\U0001F512 %s cert issued", ev.URL)
	case "cert_failed":
		return fmt.Sprintf("\u26A0\uFE0F %s cert failed: %s", ev.URL, ev.Err)
	case "pipeline":
		return fmt.Sprintf("\U0001F504 %s/%s: %s", ev.Project, ev.App, ev.Message)
	case "app_unhealthy":
		return fmt.Sprintf("\u26A0\uFE0F %s/%s unhealthy: %s", ev.Project, ev.App, ev.Err)
	case "backup_failed":
		return fmt.Sprintf("\u26A0\uFE0F scheduled backup failed: %s", ev.Err)
	case "deploy_rolled_back":
		return fmt.Sprintf("\u21A9\uFE0F %s/%s rolled back: %s", ev.Project, ev.App, ev.Message)
	case "app_down":
		return fmt.Sprintf("\U0001F534 %s/%s is down: %s", ev.Project, ev.App, ev.Err)
	case "app_recovered":
		return fmt.Sprintf("\U0001F7E2 %s/%s recovered: %s", ev.Project, ev.App, ev.Message)
	default:
		return fmt.Sprintf("%s: %s/%s", ev.Event, ev.Project, ev.App)
	}
}

func BuildPayload(format, chat string, ev Event, now time.Time) ([]byte, error) {
	switch format {
	case "generic", "":
		return json.Marshal(GenericPayload{
			Event: ev.Event, Project: ev.Project, App: ev.App, DeployID: ev.DeployID,
			Status: Status(ev.Event), URL: ev.URL, Error: ev.Err, Message: ev.Message,
			AI: ev.AI, Time: now.UTC().Format(time.RFC3339),
		})
	case "discord":
		return json.Marshal(map[string]string{"content": Message(ev)})
	case "slack":
		return json.Marshal(map[string]string{"text": Message(ev)})
	case "telegram":
		return json.Marshal(map[string]string{"chat_id": chat, "text": Message(ev)})
	default:
		return nil, fmt.Errorf("unknown notify_format %q", format)
	}
}

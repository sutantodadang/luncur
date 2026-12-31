package server

import (
	"time"

	notificationservices "github.com/sutantodadang/luncur/internal/notifications/services"
)

const defaultNotifyEvents = notificationservices.DefaultEvents
const errTailLimit = notificationservices.ErrTailLimit

var notifyEventNames = notificationservices.EventNames
var notifyFormats = notificationservices.Formats

func validNotifyEvents(v string) bool              { return notificationservices.ValidEvents(v) }
func parseNotifyEvents(csv string) map[string]bool { return notificationservices.ParseEvents(csv) }

// notifyEvent is the server-side event shape used by call sites and tests.
type notifyEvent struct {
	Event    string
	Project  string
	App      string
	DeployID string
	Seq      int64
	URL      string
	Err      string
	Message  string
	explicit bool
	AI       string
}

type genericNotifyPayload = notificationservices.GenericPayload

func toNotificationsEvent(ev notifyEvent) notificationservices.Event {
	return notificationservices.Event{
		Event: ev.Event, Project: ev.Project, App: ev.App, DeployID: ev.DeployID,
		Seq: ev.Seq, URL: ev.URL, Err: ev.Err, Message: ev.Message,
		Explicit: ev.explicit, AI: ev.AI,
	}
}

func fromNotificationsEvent(ev notificationservices.Event) notifyEvent {
	return notifyEvent{
		Event: ev.Event, Project: ev.Project, App: ev.App, DeployID: ev.DeployID,
		Seq: ev.Seq, URL: ev.URL, Err: ev.Err, Message: ev.Message,
		explicit: ev.Explicit, AI: ev.AI,
	}
}

func (s *server) notify(ev notifyEvent) {
	if s.notifications != nil {
		s.notifications.Notify(toNotificationsEvent(ev))
	}
}

func (s *server) sendNotify(ev notifyEvent) {
	if s.notifications != nil {
		s.notifications.Send(toNotificationsEvent(ev))
	}
}

func notifySubjectLine(ev notifyEvent) string {
	return notificationservices.SubjectLine(toNotificationsEvent(ev))
}
func notifyMessage(ev notifyEvent) string {
	return notificationservices.Message(toNotificationsEvent(ev))
}
func notifyStatus(event string) string { return notificationservices.Status(event) }

func buildNotifyPayload(format, chat string, ev notifyEvent, now time.Time) ([]byte, error) {
	return notificationservices.BuildPayload(format, chat, toNotificationsEvent(ev), now)
}

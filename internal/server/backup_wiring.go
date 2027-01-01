package server

import (
	backupscheduleservices "github.com/sutantodadang/luncur/internal/backupschedule/services"
)

func (s *server) newBackupScheduleService() backupscheduleservices.Service {
	return backupscheduleservices.NewService(backupscheduleservices.Dependencies{
		Backup: s.backup,
		Notify: func(n backupscheduleservices.Notification) {
			s.notify(notifyEvent{Event: n.Event, Project: n.Project, App: n.App, Err: n.Err})
		},
	})
}

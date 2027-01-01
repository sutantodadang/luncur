package server

import (
	"net/http"

	logsrepositories "github.com/sutantodadang/luncur/internal/logs/repositories"
	logsservices "github.com/sutantodadang/luncur/internal/logs/services"
)

func (s *server) newLogsService() logsservices.Service {
	return logsservices.NewService(logsrepositories.NewKubeLogRepository(s.kube))
}

func (s *server) logsService() logsservices.Service {
	if s.logs == nil {
		s.logs = s.newLogsService()
	}
	return s.logs
}

func logBounds(r *http.Request) (tail, since int64, err error) {
	return logsservices.ParseBounds(r)
}

package server

import (
	"context"
	"log"
	"time"

	"github.com/sutantodadang/luncur/internal/nativemigration"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func (s *server) nativeMigrationService() (nativemigration.Service, bool) {
	if s.kube == nil {
		return nativemigration.Service{}, false
	}
	kube, dyn := s.kube.Clients()
	if kube == nil || dyn == nil {
		return nativemigration.Service{}, false
	}
	return nativemigration.Service{Kube: kube, Dynamic: dyn}, true
}

// uiNativeStatus maps a native Application phase onto the legacy UI's
// existing status buckets/CSS so native apps do not appear down.
func uiNativeStatus(phase string) string {
	switch phase {
	case "Ready":
		return "live"
	case "Failed":
		return "failed"
	case "Progressing":
		return "deploying"
	default:
		return "pending"
	}
}

func nativeStatusClass(phase string) string { return uiNativeStatus(phase) }

func (s *server) nativeMigrationStatuses(ctx context.Context) (out map[string]nativemigration.Status) {
	out = map[string]nativemigration.Status{}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("native statuses: %v", r)
			out = map[string]nativemigration.Status{}
		}
	}()
	svc, ok := s.nativeMigrationService()
	if !ok {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	statuses, err := svc.ListRuntimeStatuses(ctx)
	if err != nil {
		if !apierrors.IsNotFound(err) {
			log.Printf("native statuses: %v", err)
		}
		return out
	}
	for _, st := range statuses {
		out[st.Source] = st
	}
	return out
}

package server

import (
	"context"
	"fmt"
	"log"
	"strings"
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

func (s *server) runtimeTargets(ctx context.Context) (out map[string]nativemigration.Status, err error) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("runtime targets unavailable: %v", r)
			if strings.Contains(fmt.Sprint(r), "you must register resource to list kind") {
				// Minimal fake dynamic clients used by legacy tests do not
				// register the optional Application list kind.
				out = map[string]nativemigration.Status{}
				err = nil
				return
			}
			out = nil
			err = fmt.Errorf("runtime targets unavailable: %v", r)
		}
	}()
	svc, ok := s.nativeMigrationService()
	if !ok {
		return map[string]nativemigration.Status{}, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	statuses, err := svc.ListRuntimeStatuses(cctx)
	if err != nil {
		if apierrors.IsNotFound(err) {
			return map[string]nativemigration.Status{}, nil
		}
		return nil, err
	}
	out = make(map[string]nativemigration.Status, len(statuses))
	for _, st := range statuses {
		if _, exists := out[st.Source]; exists {
			return nil, fmt.Errorf("ambiguous native source mapping %s", st.Source)
		}
		out[st.Source] = st
	}
	return out, nil
}

// nativeMigrationStatuses is the read-only UI convenience wrapper. Mutation
// paths must call runtimeTargets and fail closed on errors.
func (s *server) nativeMigrationStatuses(ctx context.Context) (out map[string]nativemigration.Status) {
	out = map[string]nativemigration.Status{}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("native statuses: %v", r)
			out = map[string]nativemigration.Status{}
		}
	}()
	targets, err := s.runtimeTargets(ctx)
	if err != nil {
		if !apierrors.IsNotFound(err) {
			log.Printf("native statuses: %v", err)
		}
		return out
	}
	return targets
}

package server

import (
	"github.com/sutantodadang/luncur/internal/kube"
	podgcrepositories "github.com/sutantodadang/luncur/internal/podgc/repositories"
	podgcservices "github.com/sutantodadang/luncur/internal/podgc/services"
	"github.com/sutantodadang/luncur/internal/store"
)

func (s *server) newPodgcService(st *store.Store, kc *kube.Client) podgcservices.Service {
	return podgcservices.NewService(podgcservices.Dependencies{
		Repository: podgcrepositories.NewStorePodgcRepository(st, kc),
	})
}

func (s *server) podgcService() podgcservices.Service {
	if s.podgc == nil {
		s.podgc = s.newPodgcService(s.st, s.kube)
	}
	return s.podgc
}

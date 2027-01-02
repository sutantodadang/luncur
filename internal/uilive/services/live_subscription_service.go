package services

import (
	"context"

	"github.com/sutantodadang/luncur/internal/uilive/repositories"
)

type LiveSubscriptionService struct {
	repo repositories.WatchRepository
}

func NewSubscriptionService() *LiveSubscriptionService {
	return &LiveSubscriptionService{repo: repositories.NewInformerWatchRepository()}
}

func NewLiveSubscriptionService(repo repositories.WatchRepository) *LiveSubscriptionService {
	if repo == nil {
		repo = repositories.NewInformerWatchRepository()
	}
	return &LiveSubscriptionService{repo: repo}
}

func (s *LiveSubscriptionService) repoOrInit() repositories.WatchRepository {
	if s.repo == nil {
		s.repo = repositories.NewInformerWatchRepository()
	}
	return s.repo
}

func (s *LiveSubscriptionService) Subscribe(ctx context.Context, namespace string) (<-chan Notice, error) {
	repo := s.repoOrInit()
	events, err := repo.Subscribe(ctx, namespace)
	if err != nil {
		return nil, err
	}
	out := make(chan Notice, 8)
	go func() {
		defer close(out)
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-events:
				if !ok {
					return
				}
				notice := Notice{Kind: ev.Kind, Sequence: ev.Sequence}
				select {
				case out <- notice:
				default:
					for len(out) > 0 {
						select {
						case <-out:
						default:
						}
					}
					select {
					case out <- Notice{Kind: "reset", Sequence: ev.Sequence}:
					default:
					}
				}
			}
		}
	}()
	return out, nil
}

func (s *LiveSubscriptionService) Publish(namespace, kind string) {
	s.repoOrInit().Publish(namespace, kind)
}

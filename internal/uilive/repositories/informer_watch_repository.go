// Package repositories defines bounded UI watch invalidation contracts.
package repositories

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

const MaxSubscribers = 256

var ErrOverload = errors.New("subscriber limit reached")

type InformerWatchRepository struct {
	mu     sync.Mutex
	subs   map[string]map[chan WatchEvent]struct{}
	total  int
	seq    atomic.Uint64
	closed bool
}

func NewInformerWatchRepository() *InformerWatchRepository {
	return &InformerWatchRepository{subs: map[string]map[chan WatchEvent]struct{}{}}
}

func (r *InformerWatchRepository) Subscribe(ctx context.Context, namespace string) (<-chan WatchEvent, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, context.Canceled
	}
	if r.total >= MaxSubscribers {
		r.mu.Unlock()
		return nil, ErrOverload
	}
	ch := make(chan WatchEvent, 8)
	if r.subs[namespace] == nil {
		r.subs[namespace] = map[chan WatchEvent]struct{}{}
	}
	r.subs[namespace][ch] = struct{}{}
	r.total++
	r.mu.Unlock()
	go func() {
		<-ctx.Done()
		r.mu.Lock()
		if _, ok := r.subs[namespace][ch]; ok {
			delete(r.subs[namespace], ch)
			r.total--
			close(ch)
		}
		r.mu.Unlock()
	}()
	return ch, nil
}

func (r *InformerWatchRepository) Publish(namespace, kind string) {
	if kind == "" {
		kind = "invalidate"
	}
	seq := r.seq.Add(1)
	r.mu.Lock()
	defer r.mu.Unlock()
	for ch := range r.subs[namespace] {
		select {
		case ch <- WatchEvent{Namespace: namespace, Kind: kind, Sequence: seq}:
		default:
			// Coalesce: keep one pending reset rather than dropping silently.
			for len(ch) > 0 {
				select {
				case <-ch:
				default:
				}
			}
			select {
			case ch <- WatchEvent{Namespace: namespace, Kind: "reset", Sequence: seq}:
			default:
			}
		}
	}
}

func (r *InformerWatchRepository) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	for ns, subs := range r.subs {
		for ch := range subs {
			close(ch)
		}
		delete(r.subs, ns)
	}
	r.total = 0
}

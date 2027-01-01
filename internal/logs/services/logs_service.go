// Package services contains runtime log bounds parsing and pod stream fan-out.
package services

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/sutantodadang/luncur/internal/logs/repositories"
)

var (
	ErrPodsUnavailable = errors.New("could not list pods")
	ErrNoPods          = errors.New("app has no running pods")
)

type Service interface {
	Pods(ctx context.Context, namespace, selector string) ([]string, error)
	Stream(ctx context.Context, namespace string, pods []string, follow bool, tail, since int64, emit func(string)) error
}

type LogsService struct {
	repo repositories.Repository
}

func NewService(repo repositories.Repository) *LogsService {
	return &LogsService{repo: repo}
}

func ParseBounds(r *http.Request) (tail, since int64, err error) {
	if v := r.URL.Query().Get("tail"); v != "" {
		n, perr := strconv.ParseInt(v, 10, 64)
		if perr != nil || n <= 0 {
			return 0, 0, fmt.Errorf("tail must be a positive integer")
		}
		tail = n
	}
	if v := r.URL.Query().Get("since"); v != "" {
		d, perr := time.ParseDuration(v)
		if perr != nil || d <= 0 {
			return 0, 0, fmt.Errorf("since must be a positive duration like 15m or 2h")
		}
		since = int64(d.Seconds())
		if since < 1 {
			since = 1
		}
	}
	return tail, since, nil
}

func (s *LogsService) Pods(ctx context.Context, namespace, selector string) ([]string, error) {
	pods, err := s.repo.PodsBySelector(ctx, namespace, selector)
	if err != nil {
		return nil, ErrPodsUnavailable
	}
	if len(pods) == 0 {
		return nil, ErrNoPods
	}
	return pods, nil
}

func (s *LogsService) Stream(ctx context.Context, namespace string, pods []string, follow bool, tail, since int64, emit func(string)) error {
	lines := make(chan string, 64)
	send := func(line string) bool {
		select {
		case lines <- line:
			return true
		case <-ctx.Done():
			return false
		}
	}
	var wg sync.WaitGroup
	for _, pod := range pods {
		wg.Add(1)
		go func(pod string) {
			defer wg.Done()
			rc, err := s.repo.PodLogStream(ctx, namespace, pod, follow, tail, since)
			if err != nil {
				send("[" + pod + "] error: " + err.Error())
				return
			}
			defer rc.Close()
			sc := bufio.NewScanner(rc)
			sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for sc.Scan() {
				if !send("[" + pod + "] " + sc.Text()) {
					return
				}
			}
		}(pod)
	}
	go func() { wg.Wait(); close(lines) }()

	for {
		select {
		case line, more := <-lines:
			if !more {
				return nil
			}
			emit(line)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

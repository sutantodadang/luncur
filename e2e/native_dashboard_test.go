//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/nativedashboard"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
)

type dashboardRow struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Phase     string `json:"phase"`
	Available int64  `json:"available"`
	Desired   int64  `json:"desired"`
}
type dashboardStream struct {
	scanner *bufio.Scanner
	rows    map[string]dashboardRow
}

func startDashboard(t *testing.T, ctx context.Context, client dynamic.Interface, namespace string) *dashboardStream {
	t.Helper()
	d, err := nativedashboard.New(client, nativedashboard.Config{Namespace: namespace, MaxClients: 4})
	if err != nil {
		t.Fatal(err)
	}
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); d.Run(run) }()
	server := httptest.NewServer(d.Handler())
	t.Cleanup(func() {
		stop()
		server.Close()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("dashboard watches did not stop")
		}
	})
	readyCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err = wait.PollUntilContextCancel(readyCtx, 250*time.Millisecond, true, func(ctx context.Context) (bool, error) {
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/readyz", nil)
		if e != nil {
			return false, e
		}
		resp, e := http.DefaultClient.Do(req)
		if e != nil {
			return false, e
		}
		defer resp.Body.Close()
		return resp.StatusCode == http.StatusNoContent, nil
	}); err != nil {
		t.Fatal("dashboard readiness:", err)
	}
	req, err := http.NewRequestWithContext(run, http.MethodGet, server.URL+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dashboard event stream: %s", resp.Status)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 4096), 4<<20)
	return &dashboardStream{scanner: sc, rows: make(map[string]dashboardRow)}
}

func (s *dashboardStream) await(t *testing.T, kind, name, phase string, replicas int64) {
	t.Helper()
	key := kind + "/" + name
	var eventType string
	for {
		if r := s.rows[key]; r.Phase == phase && r.Desired == replicas && r.Available == replicas {
			return
		}
		if !s.scanner.Scan() {
			t.Fatalf("dashboard stream closed waiting for %s %s %d: %v (last=%+v)", key, phase, replicas, s.scanner.Err(), s.rows[key])
		}
		line := s.scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			eventType = strings.TrimPrefix(line, "event: ")
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		data := []byte(strings.TrimPrefix(line, "data: "))
		switch eventType {
		case "snapshot":
			var snapshot struct {
				Rows []dashboardRow `json:"rows"`
			}
			if err := json.Unmarshal(data, &snapshot); err != nil {
				t.Fatal(err)
			}
			for _, r := range snapshot.Rows {
				s.rows[r.Kind+"/"+r.Name] = r
			}
		case "upsert":
			var r dashboardRow
			if err := json.Unmarshal(data, &r); err != nil {
				t.Fatal(err)
			}
			s.rows[r.Kind+"/"+r.Name] = r
		}
	}
}

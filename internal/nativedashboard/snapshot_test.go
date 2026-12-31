package nativedashboard

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func decodeSnapshot(t *testing.T, frame *snapshotFrame) snapshot {
	t.Helper()
	e, err := frame.encoded()
	if err != nil {
		t.Fatal(err)
	}
	body, ok := strings.CutPrefix(string(e.wire), "event: snapshot\ndata: ")
	if !ok || !strings.HasSuffix(body, "\n\n") || e.name != "snapshot" {
		t.Fatalf("invalid snapshot frame: %q", e.wire)
	}
	var s snapshot
	if err := json.Unmarshal([]byte(strings.TrimSuffix(body, "\n\n")), &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSnapshotCacheAtomicAcrossInvalidations(t *testing.T) {
	h := newHub([]source{{Kind: "applications", Namespace: "apps"}}, 8)
	defer h.close()
	a := row{Key: "a", UID: "a1", Phase: "Pending"}
	b := row{Key: "b", UID: "b1", Phase: "Ready"}
	h.upsert(b)
	h.upsert(a)
	old, client, ok := h.subscribe()
	if !ok {
		t.Fatal("subscribe rejected")
	}
	defer h.unsubscribe(client)
	// Do not encode yet: a subsequent watch delta must not alter the old
	// captured state, and it must be queued to the original subscriber.
	a.Phase = "Ready"
	h.upsert(a)
	yes := true
	h.updateSource("applications", &yes, &yes, nil)
	h.remove(b)
	if e := recv(t, client); e.name != "upsert" {
		t.Fatal("missing ordered upsert")
	}
	if e := recv(t, client); e.name != "source" {
		t.Fatal("missing ordered source")
	}
	if e := recv(t, client); e.name != "delete" {
		t.Fatal("missing ordered delete")
	}
	now, next, ok := h.subscribe()
	if !ok || now == old {
		t.Fatal("changed state reused old snapshot")
	}
	defer h.unsubscribe(next)
	before, after := decodeSnapshot(t, old), decodeSnapshot(t, now)
	if len(before.Rows) != 2 || before.Rows[0].Key != "a" || before.Rows[0].Phase != "Pending" || before.Rows[1] != b ||
		before.Sources[0].State != "Syncing" {
		t.Fatalf("old snapshot was modified: %+v", before)
	}
	if len(after.Rows) != 1 || after.Rows[0] != a || after.Sources[0].State != "Watching" {
		t.Fatalf("new snapshot stale: %+v", after)
	}
	// No-op updates and old-UID deletes must not invalidate the projection.
	h.upsert(a)
	h.updateSource("applications", &yes, &yes, nil)
	stale := a
	stale.UID = "old"
	h.remove(stale)
	reused, last, ok := h.subscribe()
	if !ok || reused != now {
		t.Fatal("unchanged projection invalidated cached frame")
	}
	h.unsubscribe(last)
	h.unsubscribe(client)
	h.unsubscribe(next)
	// Even if the last subscriber leaves, a watch change invalidates the
	// cached frame. It must not be replayed to a future connection.
	h.remove(a)
	empty, sub, ok := h.subscribe()
	if !ok || empty == now || len(decodeSnapshot(t, empty).Rows) != 0 {
		t.Fatal("cache retained an obsolete row after idle update")
	}
	h.unsubscribe(sub)
}

func TestSnapshotConcurrentReconnectsShareFrame(t *testing.T) {
	h := benchmarkHub(1000, 128)
	defer h.close()
	type result struct {
		snapshot *snapshotFrame
		frame    event
		err      error
	}
	results := make(chan result, 128)
	var wg sync.WaitGroup
	for i := 0; i < cap(results); i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap, sub, ok := h.subscribe()
			if !ok {
				results <- result{err: fmt.Errorf("subscribe rejected")}
				return
			}
			defer h.unsubscribe(sub)
			e, err := snap.encoded()
			results <- result{snapshot: snap, frame: e, err: err}
		}()
	}
	wg.Wait()
	close(results)
	var first result
	for got := range results {
		if got.err != nil {
			t.Fatal(got.err)
		}
		if first.snapshot == nil {
			first = got
		}
		if got.snapshot != first.snapshot || got.frame.name != first.frame.name || len(got.frame.wire) == 0 || &got.frame.wire[0] != &first.frame.wire[0] {
			t.Fatal("concurrent reconnects encoded different snapshots")
		}
	}
	if len(decodeSnapshot(t, first.snapshot).Rows) != 1000 {
		t.Fatal("incomplete shared snapshot")
	}
	if first.snapshot.input.Rows != nil || first.snapshot.input.Sources != nil {
		t.Fatal("snapshot retained redundant row copy after encoding")
	}
}

// Exercise actual HTTP handlers and socket writes, not just queue fan-out.
// This is a bounded regression test, not a production capacity benchmark.
func TestNativeDashboardBurstOfHTTPStreams(t *testing.T) {
	const clients, rows = 100, 100
	h := benchmarkHub(rows, clients)
	d := &Dashboard{hub: h}
	server := httptest.NewServer(d.Handler())
	defer server.Close()
	defer h.close()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	ready, updated := make(chan error, clients), make(chan error, clients)
	var wg sync.WaitGroup
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/events", nil)
			if err != nil {
				ready <- err
				return
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				ready <- err
				return
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				ready <- fmt.Errorf("unexpected status %d", res.StatusCode)
				return
			}
			scanner := bufio.NewScanner(res.Body)
			scanner.Buffer(make([]byte, 4096), 4<<20)
			var initial snapshot
			if err := readTestFrame(scanner, "snapshot", &initial); err != nil {
				ready <- err
				return
			}
			if len(initial.Rows) != rows || initial.Rows[0].Desired != 1 {
				ready <- fmt.Errorf("wrong initial snapshot, rows=%d", len(initial.Rows))
				return
			}
			ready <- nil
			var delta row
			err = readTestFrame(scanner, "upsert", &delta)
			if err == nil && (delta.Key != "app/0" || delta.Desired != 3) {
				err = fmt.Errorf("wrong delta: %+v", delta)
			}
			updated <- err
		}()
	}
	// Ensure goroutines terminate even if validation fails.
	defer func() { cancel(); wg.Wait() }()
	await := func(results <-chan error) {
		t.Helper()
		for i := 0; i < clients; i++ {
			select {
			case err := <-results:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatalf("received %d/%d streams: %v", i, clients, ctx.Err())
			}
		}
	}
	await(ready)
	h.mu.Lock()
	r := h.rows["app/0"]
	h.mu.Unlock()
	r.Desired = 3
	h.upsert(r)
	await(updated)
}

func readTestFrame(s *bufio.Scanner, name string, dst any) error {
	var current string
	for s.Scan() {
		line := s.Text()
		if v, ok := strings.CutPrefix(line, "event: "); ok {
			current = v
		} else if v, ok := strings.CutPrefix(line, "data: "); ok && current == name {
			return json.Unmarshal([]byte(v), dst)
		} else if line == "" {
			current = ""
		}
	}
	return fmt.Errorf("stream closed waiting for %q: %v", name, s.Err())
}

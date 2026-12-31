//go:build e2e

package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type streamResult struct {
	replica  int
	duration time.Duration
	err      error
}

// readLoadRow recognizes complete current state or a matching live update.
// Return errors from workers rather than calling testing.Fatal in goroutines.
func readLoadRow(sc *bufio.Scanner, replicas int64, snapshot bool) error {
	var event string
	for sc.Scan() {
		line := sc.Text()
		if line == "" {
			event = ""
			continue
		}
		if value, ok := strings.CutPrefix(line, "event: "); ok {
			event = value
			continue
		}
		raw, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		match := func(r dashboardRow) bool {
			return r.Kind == "applications" && r.Name == "web" && r.Phase == "Ready" && r.Desired == replicas && r.Available == replicas
		}
		if snapshot && event == "snapshot" {
			var data struct {
				Rows []dashboardRow `json:"rows"`
			}
			if err := json.Unmarshal([]byte(raw), &data); err != nil {
				return err
			}
			for _, r := range data.Rows {
				if match(r) {
					return nil
				}
			}
			return fmt.Errorf("initial snapshot did not contain ready web at %d replicas", replicas)
		}
		if !snapshot && event == "upsert" {
			var row dashboardRow
			if err := json.Unmarshal([]byte(raw), &row); err != nil {
				return err
			}
			if match(row) {
				return nil
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return errors.New("event stream closed before expected state")
}

// Open 64 independent HTTP SSE clients on each of two actual dashboard
// processes. Every connection must receive its snapshot before we mutate the
// Application. The measured update time includes the API write, scheduling,
// reconciliation, watches and streaming, not merely hub fanout.
func exerciseNativeDistributedStreams(t *testing.T, parent context.Context, urls []string, scale func(int64)) {
	t.Helper()
	if len(urls) != 2 || urls[0] == urls[1] {
		t.Fatal("two distinct dashboard endpoints are required")
	}
	const perReplica = 64
	const total = 2 * perReplica
	ctx, cancel := context.WithTimeout(parent, 85*time.Second)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	transport := &http.Transport{MaxConnsPerHost: perReplica, MaxIdleConnsPerHost: 4}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	ready, delivered := make(chan streamResult, total), make(chan streamResult, total)
	begin := make(chan struct{})
	var updatedAt time.Time
	for replica, url := range urls {
		for range perReplica {
			wg.Add(1)
			go func(replica int, url string) {
				defer wg.Done()
				started := time.Now()
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+"/events", nil)
				if err != nil {
					ready <- streamResult{replica: replica, err: err}
					return
				}
				resp, err := client.Do(req)
				if err != nil {
					ready <- streamResult{replica: replica, err: err}
					return
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					ready <- streamResult{replica: replica, err: fmt.Errorf("HTTP %s", resp.Status)}
					return
				}
				sc := bufio.NewScanner(resp.Body)
				sc.Buffer(make([]byte, 4096), 4<<20)
				err = readLoadRow(sc, 1, true)
				ready <- streamResult{replica: replica, duration: time.Since(started), err: err}
				if err != nil {
					return
				}
				select {
				case <-begin:
				case <-ctx.Done():
					return
				}
				err = readLoadRow(sc, 2, false)
				delivered <- streamResult{replica: replica, duration: time.Since(updatedAt), err: err}
			}(replica, url)
		}
	}
	collect := func(stage string, results <-chan streamResult) {
		t.Helper()
		durations := make([]time.Duration, 0, total)
		counts := [2]int{}
		for range total {
			select {
			case r := <-results:
				if r.err != nil {
					t.Fatalf("%s on replica %d: %v", stage, r.replica, r.err)
				}
				counts[r.replica]++
				durations = append(durations, r.duration)
			case <-ctx.Done():
				t.Fatalf("%s: %v, completed %v", stage, ctx.Err(), counts)
			}
		}
		if counts[0] != perReplica || counts[1] != perReplica {
			t.Fatalf("%s: unexpected replica distribution %v", stage, counts)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		t.Logf("distributed SSE %s: clients=%d replicas=%v p50=%s p95=%s max=%s", stage, total, counts, durations[total/2], durations[(total*95+99)/100-1], durations[total-1])
	}
	collect("snapshot", ready)
	updatedAt = time.Now()
	close(begin)
	scale(2)
	collect("ready update (end-to-end)", delivered)
}

func TestDistributedLoadStreamParsing(t *testing.T) {
	row := `{"kind":"applications","name":"web","phase":"Ready","available":1,"desired":1}`
	snapshot := "event: snapshot\ndata: {\"rows\":[" + row + "]}\n\n"
	if err := readLoadRow(bufio.NewScanner(strings.NewReader(snapshot)), 1, true); err != nil {
		t.Fatal(err)
	}
	update := strings.ReplaceAll(row, ":1", ":2")
	if err := readLoadRow(bufio.NewScanner(strings.NewReader("event: upsert\ndata: "+update+"\n\n")), 2, false); err != nil {
		t.Fatal(err)
	}
	if err := readLoadRow(bufio.NewScanner(strings.NewReader(snapshot)), 2, true); err == nil {
		t.Fatal("stale snapshot accepted")
	}
	if err := readLoadRow(bufio.NewScanner(strings.NewReader(snapshot)), 1, false); err == nil {
		t.Fatal("initial snapshot accepted as live update")
	}
}

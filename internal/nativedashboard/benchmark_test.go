package nativedashboard

import (
	"fmt"
	"testing"
)

var benchSnapshot []byte

// BenchmarkDashboardSnapshot measures a reconnect's in-memory work (snapshot
// registration, sorting, JSON and SSE framing), not TLS, network or RBAC.
func BenchmarkDashboardSnapshot(b *testing.B) {
	for _, size := range []int{100, 1000, 10000} {
		b.Run(fmt.Sprintf("rows=%d", size), func(b *testing.B) {
			h := benchmarkHub(size, 1024)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				snap, sub, ok := h.subscribe()
				if !ok {
					b.Fatal("subscribe rejected")
				}
				e, err := snap.encoded()
				if err != nil {
					b.Fatal(err)
				}
				benchSnapshot = e.wire
				h.unsubscribe(sub)
			}
		})
	}
}

// BenchmarkDashboardFanout measures one Watch delta delivered to all client
// buffers, including consumption. 1024 is the current maximum per replica.
func BenchmarkDashboardFanout(b *testing.B) {
	for _, clients := range []int{100, 1024} {
		b.Run(fmt.Sprintf("clients=%d", clients), func(b *testing.B) {
			h := benchmarkHub(1000, clients)
			subs := make([]*subscriber, 0, clients)
			for i := 0; i < clients; i++ {
				_, sub, ok := h.subscribe()
				if !ok {
					b.Fatal("subscribe rejected")
				}
				subs = append(subs, sub)
			}
			defer h.close()
			r := h.rows["app/0"]
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				r.Desired = int64(2 - i%2)
				h.upsert(r)
				for _, sub := range subs {
					e := <-sub.events
					benchSnapshot = e.wire
				}
			}
		})
	}
}

func benchmarkHub(size, clients int) *hub {
	h := newHub([]source{{Kind: "applications", Namespace: "apps"}}, clients)
	for i := 0; i < size; i++ {
		key := fmt.Sprintf("app/%d", i)
		h.upsert(row{Key: key, Kind: "applications", Namespace: "apps", Name: fmt.Sprintf("app-%d", i),
			UID: fmt.Sprintf("uid-%d", i), Phase: "Ready", Image: "registry.example.com/luncur/app:dev",
			ReplicasKnown: true, Available: 1, Desired: 1})
	}
	return h
}

// BenchmarkDashboardSnapshotChanging exercises the cold path: every reconnect
// follows a distinct Watch update, so no snapshot reuse is possible.
func BenchmarkDashboardSnapshotChanging(b *testing.B) {
	h := benchmarkHub(1000, 1024)
	r := h.rows["app/0"]
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r.Desired = int64(2 - i%2)
		h.upsert(r)
		snap, sub, ok := h.subscribe()
		if !ok {
			b.Fatal("subscribe rejected")
		}
		e, err := snap.encoded()
		if err != nil {
			b.Fatal(err)
		}
		benchSnapshot = e.wire
		h.unsubscribe(sub)
	}
}

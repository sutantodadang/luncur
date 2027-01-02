package services

import (
	"context"
	"testing"
	"time"
)

func BenchmarkEventFanout(b *testing.B) {
	svc := NewSubscriptionService()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const subscribers = 100
	channels := make([]<-chan Notice, subscribers)
	for i := range channels {
		ch, err := svc.Subscribe(ctx, "bench")
		if err != nil {
			b.Fatal(err)
		}
		channels[i] = ch
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		svc.Publish("bench", "invalidate")
	}
	b.StopTimer()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case <-deadline:
			return
		default:
		}
		done := true
		for _, ch := range channels {
			select {
			case <-ch:
			default:
				done = false
			}
		}
		if done {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

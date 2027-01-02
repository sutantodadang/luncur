package nativemigration

import (
	"fmt"
	"testing"
)

func BenchmarkRuntimeIndex(b *testing.B) {
	for _, n := range []int{100, 500, 501} {
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			statuses := make([]Status, n)
			for i := range statuses {
				source := fmt.Sprintf("luncur-ns/app-%d", i)
				statuses[i] = Status{Namespace: "luncur-ns", Name: fmt.Sprintf("app-%d", i), Source: source, UID: fmt.Sprintf("uid-%d", i), Generation: 1}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				idx, err := BuildRuntimeIndex(statuses)
				if err != nil {
					b.Fatal(err)
				}
				if _, ok := idx.Lookup(statuses[len(statuses)-1].Source); !ok {
					b.Fatal("missing source")
				}
			}
		})
	}
}

package native

import (
	"fmt"
	"testing"
	"time"

	"github.com/sutantodadang/luncur/internal/metrics"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

func BenchmarkReconcileBurst(b *testing.B) {
	apps := make([]*unstructured.Unstructured, 100)
	for i := range apps {
		app := testApp()
		app.SetName(fmt.Sprintf("app-%d", i))
		app.SetUID(types.UID(string(app.GetUID()) + "-" + fmt.Sprint(i)))
		apps[i] = app
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c, err := NewWithMetrics(testClient(), "test-apps", false, 1, metrics.NewRegistry())
		if err != nil {
			b.Fatal(err)
		}
		for _, app := range apps {
			c.observeDeployment(app, "Ready")
		}
	}
	_ = time.Second
}

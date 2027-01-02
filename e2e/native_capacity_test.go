//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"sort"
	"testing"
)

func percentile(samples []float64, p int) float64 {
	if len(samples) == 0 {
		return 0
	}
	s := append([]float64(nil), samples...)
	sort.Float64s(s)
	idx := (p*len(s)+99)/100 - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(s) {
		idx = len(s) - 1
	}
	return s[idx]
}

func TestCapacityAccounting(t *testing.T) {
	samples := []float64{10, 20, 30, 40, 100}
	if got := percentile(samples, 50); got != 30 {
		t.Fatalf("p50 = %v, want 30", got)
	}
	if got := percentile(samples, 95); got != 100 {
		t.Fatalf("p95 = %v, want 100", got)
	}
	// A timeout must remain in the denominator; dropping it understates errors.
	timeouts := 1
	total := len(samples) + timeouts
	rate := float64(total-timeouts) / float64(total)
	if rate <= 0 || rate >= 1 || fmt.Sprintf("%.2f", rate) != "0.83" {
		t.Fatalf("unexpected success rate %v", rate)
	}
}

func TestCapacityGuard(t *testing.T) {
	if os.Getenv("LUNCUR_LOAD_E2E") != "1" {
		return // missing opt-in rejects the harness before any workload is created
	}
	if os.Getenv("LUNCUR_LOAD_CONTEXT") == "" || os.Getenv("LUNCUR_LOAD_CONTEXT") != os.Getenv("KUBE_CONTEXT") {
		t.Fatal("load context must match the current disposable context")
	}
	if os.Getenv("LUNCUR_LOAD_LAB_LABEL") != "true" {
		t.Fatal("lab namespace label opt-in is required")
	}
}

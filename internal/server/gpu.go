package server

import (
	"context"
	"time"
)

// gpuWatchInterval is how often StartGPUWatch re-checks for GPU nodes; a
// package-level var so tests can lower it.
var gpuWatchInterval = time.Minute

// StartGPUWatch polls the cluster for GPU-labeled nodes and applies the GPU
// device plugin objects when the first one appears. Runs until ctx ends.
func (s *server) StartGPUWatch(ctx context.Context) {
	if s.kube == nil {
		return
	}
	s.newGPUWatchService().Watch(ctx)
}

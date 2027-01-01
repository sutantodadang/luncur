package server

import "context"

// gcFailedPods sweeps every environment namespace for ReplicaSet-owned
// Failed pods (node-pressure eviction corpses) and deletes them.
func (s *server) gcFailedPods(ctx context.Context) {
	s.podgcService().Sweep(ctx)
}

// StartFailedPodGC runs the dead-pod sweep hourly until ctx ends. No-op
// without kube. Mirrors StartPreviewReaper's lifecycle.
func (s *server) StartFailedPodGC(ctx context.Context) {
	if s.kube == nil {
		return
	}
	s.podgcService().RunHourly(ctx)
}

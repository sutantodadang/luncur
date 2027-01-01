// Package repositories defines app pod query contracts.
package repositories

import "context"

type PodInfo struct {
	Name       string `json:"name"`
	Phase      string `json:"phase"`
	Reason     string `json:"reason,omitempty"`
	Ready      bool   `json:"ready"`
	Restarts   int32  `json:"restarts"`
	Node       string `json:"node"`
	StartedAt  string `json:"started_at,omitempty"`
	CPUMilli   int64  `json:"cpu_millicores"`
	MemoryMiB  int64  `json:"memory_mib"`
	MetricsOK  bool   `json:"metrics_available"`
	ExitReason string `json:"exit_reason,omitempty"`
	ExitCode   int32  `json:"exit_code,omitempty"`
}

type PodRepository interface {
	AppPodInfos(ctx context.Context, namespace, app string) ([]PodInfo, error)
}

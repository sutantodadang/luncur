package native

import (
	"context"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// RolloutState captures resumable progressive rollout intent when the
// Application declares one. Ordinary Deployments use Kubernetes rolling
// updates directly and do not carry extra state.
type RolloutState struct {
	Strategy     string `json:"strategy,omitempty"`
	Step         int    `json:"step,omitempty"`
	Weight       int    `json:"weight,omitempty"`
	StableUID    string `json:"stableUID,omitempty"`
	CandidateUID string `json:"candidateUID,omitempty"`
}

// reconcileRollout is the controller entry point for optional progressive
// rollout status reconciliation. Default Applications keep the existing
// Deployment rolling behavior.
func (c *Controller) reconcileRollout(ctx context.Context, app *unstructured.Unstructured) (state, error) {
	spec, err := decodeSpec(app, c.routes)
	if err != nil {
		return state{}, err
	}
	dep, err := c.resource(deploymentGVR).Get(ctx, childName(app), metav1.GetOptions{})
	if err != nil {
		return state{}, err
	}
	return deploymentState(dep, spec), nil
}

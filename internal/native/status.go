package native

import (
	"context"
	"reflect"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

type state struct {
	phase, reason, message string
	desired, ready         int64
	image                  string
	release                *ReleaseRef
	rollout                map[string]any
}

func (st state) resolved(s Spec) state {
	st.image, st.release = s.Image, s.ReleaseRef
	return st
}

func integer(obj map[string]any, path ...string) int64 {
	v, _, _ := unstructured.NestedInt64(obj, path...)
	return v
}
func stringField(obj map[string]any, path ...string) string {
	v, _, _ := unstructured.NestedString(obj, path...)
	return v
}
func conditions(obj map[string]any, path ...string) []any {
	v, _, _ := unstructured.NestedSlice(obj, path...)
	return v
}

func deploymentState(dep *unstructured.Unstructured, s Spec) state {
	desired, found, _ := unstructured.NestedInt64(dep.Object, "spec", "replicas")
	if !found {
		desired = s.replicas()
		if s.Scaling != nil {
			desired = int64(s.Scaling.MinReplicas)
		}
	}
	available := integer(dep.Object, "status", "availableReplicas")
	st := state{phase: "Progressing", reason: "RolloutPending", message: "Waiting for Kubernetes Deployment to become available", desired: desired, ready: available}
	if integer(dep.Object, "status", "observedGeneration") < dep.GetGeneration() {
		return st
	}
	if desired == 0 {
		st.phase = "Suspended"
		st.reason = "ScaledToZero"
		st.message = "Application is scaled to zero"
		return st
	}
	for _, item := range conditions(dep.Object, "status", "conditions") {
		c, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if (c["type"] == "Progressing" && c["status"] == "False" && c["reason"] == "ProgressDeadlineExceeded") || (c["type"] == "ReplicaFailure" && c["status"] == "True") {
			st.phase = "Failed"
			st.reason = "RolloutFailed"
			st.message = "Kubernetes Deployment reported a rollout failure"
			return st
		}
	}
	if integer(dep.Object, "status", "updatedReplicas") == desired && integer(dep.Object, "status", "replicas") == desired && available >= desired {
		st.phase = "Ready"
		st.reason = "Available"
		st.message = "All desired replicas are available"
	}
	return st
}

func routeReady(obj *unstructured.Unstructured, r *Route) bool {
	ns := r.GatewayNamespace
	if ns == "" {
		ns = obj.GetNamespace()
	}
	for _, item := range conditions(obj.Object, "status", "parents") {
		parent, ok := item.(map[string]any)
		if !ok {
			continue
		}
		refName := stringField(parent, "parentRef", "name")
		refNS := stringField(parent, "parentRef", "namespace")
		if refNS == "" {
			refNS = obj.GetNamespace()
		}
		if refName != r.GatewayName || refNS != ns {
			continue
		}
		accepted, resolved := false, false
		for _, item := range conditions(parent, "conditions") {
			co, ok := item.(map[string]any)
			if !ok || co["status"] != "True" || integer(co, "observedGeneration") != obj.GetGeneration() {
				continue
			}
			switch co["type"] {
			case "Accepted":
				accepted = true
			case "ResolvedRefs":
				resolved = true
			}
		}
		if accepted && resolved {
			return true
		}
	}
	return false
}

func (c *Controller) setStatus(ctx context.Context, app *unstructured.Unstructured, st state) error {
	ready := "False"
	if st.phase == "Ready" {
		ready = "True"
	}
	// No append-only history in etcd. Keep just the current bounded condition,
	// preserving lastTransitionTime unless the condition status changes.
	transition := time.Now().UTC().Format(time.RFC3339)
	for _, item := range conditions(app.Object, "status", "conditions") {
		if co, ok := item.(map[string]any); ok && co["type"] == "Ready" && co["status"] == ready {
			if prev, ok := co["lastTransitionTime"].(string); ok {
				transition = prev
			}
		}
	}
	status := map[string]any{"phase": st.phase, "observedGeneration": app.GetGeneration(), "desiredReplicas": st.desired, "availableReplicas": st.ready, "conditions": []any{map[string]any{"type": "Ready", "status": ready, "reason": st.reason, "message": st.message, "observedGeneration": app.GetGeneration(), "lastTransitionTime": transition}}}
	if st.image != "" {
		status["resolvedImage"] = st.image
	}
	if st.release != nil {
		status["releaseRef"] = map[string]any{"name": st.release.Name, "uid": string(st.release.UID)}
	}
	if st.rollout != nil {
		status["rollout"] = st.rollout
	}
	old, _, _ := unstructured.NestedMap(app.Object, "status")
	if reflect.DeepEqual(old, status) {
		// Still register a rollout start for an unchanged non-terminal status
		// (e.g. after an operator restart) without writing to the API.
		c.observeDeployment(app, st.phase)
		return nil
	}
	obj := app.DeepCopy()
	obj.Object["status"] = status
	if _, err := c.resource(ApplicationGVR).UpdateStatus(ctx, obj, metav1.UpdateOptions{FieldManager: manager}); err != nil {
		return err
	}
	c.observeDeployment(app, st.phase)
	return nil
}

package native

import (
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// RolloutState captures resumable progressive rollout intent when the
// Application declares one. Ordinary Deployments use Kubernetes rolling
// updates directly and do not carry extra state.
type RolloutState struct {
	Strategy       string `json:"strategy,omitempty"`
	Step           int    `json:"step,omitempty"`
	Weight         int    `json:"weight,omitempty"`
	Phase          string `json:"phase,omitempty"`
	Decision       string `json:"decision,omitempty"`
	StableUID      string `json:"stableUID,omitempty"`
	CandidateUID   string `json:"candidateUID,omitempty"`
	StableImage    string `json:"stableImage,omitempty"`
	CandidateImage string `json:"candidateImage,omitempty"`
	StartedAt      string `json:"startedAt,omitempty"`
	UpdatedAt      string `json:"updatedAt,omitempty"`
}

func candidateName(app *unstructured.Unstructured) string { return "cand-" + app.GetName() }

func candidateLabels(app *unstructured.Unstructured) map[string]any {
	return map[string]any{
		uidLabel:                 string(app.GetUID()) + "-candidate",
		managedLabel:             manager,
		"app.kubernetes.io/name": app.GetName(),
		"luncur.dev/rollout":     "candidate",
	}
}

func candidateChild(app *unstructured.Unstructured, apiVersion, kind string, spec map[string]any) *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": apiVersion, "kind": kind,
		"metadata": map[string]any{
			"name": candidateName(app), "namespace": app.GetNamespace(),
			"labels":          candidateLabels(app),
			"ownerReferences": []any{map[string]any{"apiVersion": APIVersion, "kind": Kind, "name": app.GetName(), "uid": string(app.GetUID()), "controller": true}},
		},
		"spec": spec,
	}}
}

func renderCandidateDeployment(app *unstructured.Unstructured, s Spec) *unstructured.Unstructured {
	pod := renderPodSpec(s, candidateLabels(app))
	return candidateChild(app, "apps/v1", "Deployment", map[string]any{
		"replicas": int64(1),
		"selector": map[string]any{"matchLabels": candidateLabels(app)},
		"template": map[string]any{"metadata": map[string]any{"labels": candidateLabels(app)}, "spec": pod},
		"strategy": map[string]any{"type": "RollingUpdate", "rollingUpdate": map[string]any{"maxUnavailable": int64(0), "maxSurge": int64(1)}},
	})
}

func renderCandidateService(app *unstructured.Unstructured, s Spec) *unstructured.Unstructured {
	return candidateChild(app, "v1", "Service", map[string]any{
		"type": "ClusterIP", "selector": candidateLabels(app),
		"ports": []any{map[string]any{"name": "http", "port": int64(s.servicePort()), "targetPort": "http", "protocol": "TCP"}},
	})
}

func renderWeightedRoute(app *unstructured.Unstructured, s Spec, weight int) *unstructured.Unstructured {
	parent := map[string]any{"name": s.Route.GatewayName, "group": "gateway.networking.k8s.io", "kind": "Gateway"}
	if s.Route.GatewayNamespace != "" {
		parent["namespace"] = s.Route.GatewayNamespace
	}
	hosts := []any{}
	for _, host := range s.Route.Hostnames {
		hosts = append(hosts, host)
	}
	stableWeight := 100 - weight
	if stableWeight < 0 {
		stableWeight = 0
	}
	return child(app, "gateway.networking.k8s.io/v1", "HTTPRoute", map[string]any{
		"parentRefs": []any{parent}, "hostnames": hosts,
		"rules": []any{map[string]any{"backendRefs": []any{
			map[string]any{"name": childName(app), "port": int64(s.servicePort()), "weight": int64(stableWeight)},
			map[string]any{"name": candidateName(app), "port": int64(s.servicePort()), "weight": int64(weight)},
		}}},
	})
}

func rolloutStatusMap(app *unstructured.Unstructured) map[string]any {
	m, _, _ := unstructured.NestedMap(app.Object, "status", "rollout")
	if m == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func rolloutInt(m map[string]any, key string) int {
	switch v := m[key].(type) {
	case int64:
		return int(v)
	case int:
		return v
	case float64:
		return int(v)
	}
	return 0
}

func rolloutString(m map[string]any, key string) string {
	v, _ := m[key].(string)
	return v
}

func deploymentImage(obj *unstructured.Unstructured) string {
	cs, _, _ := unstructured.NestedSlice(obj.Object, "spec", "template", "spec", "containers")
	if len(cs) == 0 {
		return ""
	}
	c, _ := cs[0].(map[string]any)
	img, _ := c["image"].(string)
	return img
}

func routeObjReady(obj *unstructured.Unstructured, r *Route) bool {
	if obj == nil || r == nil {
		return true
	}
	return routeReady(obj, r)
}

func (c *Controller) removeCandidateChild(ctx context.Context, resource string, app *unstructured.Unstructured) error {
	var gvr = deploymentGVR
	if resource == "service" {
		gvr = serviceGVR
	}
	r := c.resource(gvr)
	name := candidateName(app)
	obj, err := r.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !ownedBy(obj, app) {
		return fmt.Errorf("refusing to remove unowned candidate %s %s", gvr.Resource, name)
	}
	uid, rv := obj.GetUID(), obj.GetResourceVersion()
	err = r.Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

// reconcileRollout drives optional progressive delivery from the Application
// rollout intent and observed status. Ordinary Applications keep Kubernetes
// Deployment rolling updates and never enter this path.
func (c *Controller) reconcileRollout(ctx context.Context, app *unstructured.Unstructured) (state, error) {
	spec, err := decodeSpec(app, c.routes)
	if err != nil {
		return state{}, err
	}
	if spec.ReleaseRef != nil {
		image, failure, resolveErr := c.resolveRelease(ctx, *spec.ReleaseRef)
		if image == "" {
			return failure, resolveErr
		}
		spec.Image = image
	}
	if spec.Rollout == nil || spec.Kind != "web" {
		return c.reconcileChildren(ctx, app, spec)
	}
	ro := rolloutStatusMap(app)
	strategy := spec.Rollout.Strategy
	steps := spec.Rollout.Steps
	if len(steps) == 0 {
		return state{}, fmt.Errorf("rollout steps are required")
	}
	now := time.Now().UTC()
	nowText := now.Format(time.RFC3339)
	var stableDep *unstructured.Unstructured
	if existing, e := c.resource(deploymentGVR).Get(ctx, childName(app), metav1.GetOptions{}); e == nil {
		stableDep = existing
	} else if !apierrors.IsNotFound(e) {
		return state{}, e
	}
	if len(ro) == 0 || rolloutString(ro, "candidateImage") != spec.Image || rolloutString(ro, "strategy") != strategy {
		stableImage := spec.Image
		if stableDep != nil {
			if img := deploymentImage(stableDep); img != "" {
				stableImage = img
			}
		}
		ro = map[string]any{
			"strategy": strategy, "step": int64(0), "weight": int64(0),
			"phase": "Progressing", "stableImage": stableImage, "candidateImage": spec.Image,
			"startedAt": nowText, "updatedAt": nowText,
		}
	}
	if _, ok := ro["stableImage"]; !ok || rolloutString(ro, "stableImage") == "" {
		ro["stableImage"] = spec.Image
	}
	if _, ok := ro["candidateImage"]; !ok || rolloutString(ro, "candidateImage") == "" {
		ro["candidateImage"] = spec.Image
	}
	stableImage := rolloutString(ro, "stableImage")
	candidateImage := rolloutString(ro, "candidateImage")
	interval := time.Duration(spec.Rollout.IntervalSeconds) * time.Second
	if strategy == "bluegreen" && spec.Rollout.KeepSeconds > 0 && spec.Rollout.IntervalSeconds == 0 {
		interval = time.Duration(spec.Rollout.KeepSeconds) * time.Second
	}
	step := rolloutInt(ro, "step")
	if step < 0 {
		step = 0
	}
	if step >= len(steps) {
		step = len(steps) - 1
	}
	ro["step"] = int64(step)
	decision := rolloutString(ro, "decision")
	if spec.Rollout.Decision != "" {
		decision = spec.Rollout.Decision
	}
	if ann := app.GetAnnotations()["luncur.dev/rollout-decision"]; ann != "" {
		decision = ann
	}

	candidateSpec := spec
	candidateSpec.Image = candidateImage
	candidateSpec.Replicas = nil
	candidateSpec.Scaling = nil
	candidateSpec.Rollout = nil
	candidateDesiredSpec := renderCandidateDeployment(app, candidateSpec).Object["spec"]
	candidateRevisionReady := func(cand *unstructured.Unstructured) bool {
		if cand == nil || !ownedBy(cand, app) || cand.GetDeletionTimestamp() != nil ||
			deploymentImage(cand) != candidateImage {
			return false
		}
		specMap, _ := cand.Object["spec"].(map[string]any)
		desiredMap, _ := candidateDesiredSpec.(map[string]any)
		if !containsDesired(specMap, desiredMap) {
			return false
		}
		if deploymentState(cand, candidateSpec).phase != "Ready" {
			return false
		}
		if c.routes && spec.Route != nil {
			route, err := c.resource(routeGVR).Get(ctx, childName(app), metav1.GetOptions{})
			if err != nil || !ownedBy(route, app) || !routeReady(route, spec.Route) {
				return false
			}
		}
		return true
	}
	phase := rolloutString(ro, "phase")
	terminal := phase == "Done" || phase == "Aborted"
	wantAbort := decision == "abort" && !terminal
	promoting := !terminal && !wantAbort && (phase == "Promoting" || rolloutString(ro, "decision") == "promote" ||
		(stableDep != nil && deploymentImage(stableDep) == candidateImage))
	if !terminal && !wantAbort && decision == "promote" && !promoting {
		// A manual promotion is gated on the candidate still being owned and Ready.
		cand, getErr := c.resource(deploymentGVR).Get(ctx, candidateName(app), metav1.GetOptions{})
		if getErr == nil && candidateRevisionReady(cand) {
			promoting = true
		} else if getErr != nil && !apierrors.IsNotFound(getErr) {
			return state{}, getErr
		}
	}
	stableSpec := spec
	stableSpec.Image = stableImage
	if promoting {
		stableSpec.Image = candidateImage
		ro["phase"] = "Promoting"
		ro["decision"] = "promote"
	}
	stableSpec.Rollout = nil
	stableDep, err = c.apply(ctx, deploymentGVR, app, renderDeployment(app, stableSpec))
	if err != nil {
		return state{}, err
	}
	ro["stableUID"] = string(stableDep.GetUID())
	if spec.Scaling == nil {
		if err := c.remove(ctx, hpaGVR, app); err != nil {
			return state{}, err
		}
	}
	if _, err := c.apply(ctx, serviceGVR, app, renderService(app, spec)); err != nil {
		return state{}, err
	}
	cleanupCandidates := func() error {
		var errs []error
		if err := c.removeCandidateChild(ctx, "deployment", app); err != nil {
			errs = append(errs, err)
		}
		if err := c.removeCandidateChild(ctx, "service", app); err != nil {
			errs = append(errs, err)
		}
		if len(errs) > 0 {
			return fmt.Errorf("candidate cleanup pending: %v", errs)
		}
		return nil
	}
	restoreStableRoute := func() error {
		if !c.routes || spec.Route == nil {
			return nil
		}
		routeObj, err := c.apply(ctx, routeGVR, app, renderRoute(app, spec))
		if err != nil {
			return err
		}
		refs, found, _ := unstructured.NestedSlice(routeObj.Object, "spec", "rules")
		if !found || len(refs) != 1 {
			return fmt.Errorf("stable route is not restored")
		}
		rule, _ := refs[0].(map[string]any)
		backends, _ := rule["backendRefs"].([]any)
		if len(backends) != 1 {
			return fmt.Errorf("stable route still has multiple backends")
		}
		backend, _ := backends[0].(map[string]any)
		if backend["name"] != childName(app) {
			return fmt.Errorf("stable route does not target the stable service")
		}
		return nil
	}

	// Aborted is terminal for one rollout identity. Reconciles must not
	// recreate the candidate or report the stable workload as newly Ready.
	if rolloutString(ro, "phase") == "Aborted" {
		if err := restoreStableRoute(); err != nil {
			return state{}, err
		}
		if err := cleanupCandidates(); err != nil {
			return state{}, err
		}
		st := deploymentState(stableDep, stableSpec)
		st.rollout = ro
		return st, nil
	}
	if rolloutString(ro, "phase") == "Done" {
		if err := restoreStableRoute(); err != nil {
			return state{}, err
		}
		if err := cleanupCandidates(); err != nil {
			return state{}, err
		}
		st := deploymentState(stableDep, stableSpec)
		st.rollout = ro
		return st, nil
	}

	if decision == "abort" && rolloutString(ro, "phase") != "Done" && rolloutString(ro, "phase") != "Aborted" {
		if err := restoreStableRoute(); err != nil {
			return state{}, err
		}
		if err := cleanupCandidates(); err != nil {
			return state{}, err
		}
		ro["phase"] = "Aborted"
		ro["decision"] = "abort"
		ro["weight"] = int64(0)
		ro["updatedAt"] = nowText
		ro["message"] = "rollout aborted by request"
		st := deploymentState(stableDep, stableSpec)
		st.rollout = ro
		return st, nil
	}

	completePromotion := func() (state, error) {
		ro["phase"] = "Promoting"
		if deploymentImage(stableDep) != candidateImage {
			stableSpec.Image = candidateImage
			stableDep, err = c.apply(ctx, deploymentGVR, app, renderDeployment(app, stableSpec))
			if err != nil {
				return state{}, err
			}
		}
		st := deploymentState(stableDep, stableSpec)
		if st.phase != "Ready" {
			ro["updatedAt"] = nowText
			st.rollout = ro
			return st, nil
		}
		if err := restoreStableRoute(); err != nil {
			ro["updatedAt"] = nowText
			st.rollout = ro
			return st, nil
		}
		if err := cleanupCandidates(); err != nil {
			ro["updatedAt"] = nowText
			return state{}, err
		}
		ro["phase"] = "Done"
		ro["decision"] = "promote"
		ro["stableImage"] = candidateImage
		ro["weight"] = int64(100)
		ro["updatedAt"] = nowText
		return state{phase: "Ready", reason: "RolloutComplete", message: "Progressive rollout completed", desired: st.desired, ready: st.ready, image: candidateImage, rollout: ro}, nil
	}

	if promoting {
		return completePromotion()
	}

	candDep, err := c.apply(ctx, deploymentGVR, app, renderCandidateDeployment(app, candidateSpec))
	if err != nil {
		return state{}, err
	}
	ro["candidateUID"] = string(candDep.GetUID())
	if _, err := c.apply(ctx, serviceGVR, app, renderCandidateService(app, candidateSpec)); err != nil {
		return state{}, err
	}
	curWeight := rolloutInt(ro, "weight")
	if curWeight < 0 {
		curWeight = 0
	}
	var routeObj *unstructured.Unstructured
	if c.routes && spec.Route != nil {
		routeObj, err = c.apply(ctx, routeGVR, app, renderWeightedRoute(app, spec, curWeight))
		if err != nil {
			return state{}, err
		}
	}
	candState := deploymentState(candDep, candidateSpec)
	if deploymentImage(candDep) != candidateImage || !candidateRevisionReady(candDep) {
		switch candState.phase {
		case "Failed":
			// fall through to abort below
		case "Ready":
			candState.phase = "Progressing"
			candState.reason = "CandidateRevisionPending"
			candState.message = "Waiting for the requested candidate revision"
		}
	}
	if candState.phase == "Failed" {
		if err := restoreStableRoute(); err != nil {
			return state{}, err
		}
		if err := cleanupCandidates(); err != nil {
			return state{}, err
		}
		ro["phase"] = "Aborted"
		ro["decision"] = "abort"
		ro["weight"] = int64(0)
		ro["updatedAt"] = nowText
		ro["message"] = "candidate rollout failed"
		st := deploymentState(stableDep, stableSpec)
		st.rollout = ro
		return st, nil
	}
	routeOK := routeObjReady(routeObj, spec.Route)
	if candState.phase != "Ready" || !routeOK {
		ro["phase"] = "Progressing"
		ro["updatedAt"] = nowText
		msg := "Waiting for candidate rollout"
		if !routeOK {
			msg = "Waiting for weighted route"
		}
		return state{phase: "Progressing", reason: "RolloutProgressing", message: msg, desired: spec.replicas(), ready: 0, image: stableImage, rollout: ro}, nil
	}
	updatedAt := rolloutString(ro, "updatedAt")
	last, _ := time.Parse(time.RFC3339, updatedAt)
	if curWeight == 0 {
		// Open traffic only after the candidate is ready and its route is accepted.
		if interval > 0 {
			if c.routes && spec.Route != nil {
				if _, err := c.apply(ctx, routeGVR, app, renderWeightedRoute(app, spec, steps[step])); err != nil {
					return state{}, err
				}
			}
			ro["weight"] = int64(steps[step])
			ro["updatedAt"] = nowText
			ro["phase"] = "Progressing"
			return state{phase: "Progressing", reason: "RolloutProgressing", message: fmt.Sprintf("Canary at %d%%", steps[step]), desired: spec.replicas(), ready: 0, image: stableImage, rollout: ro}, nil
		}
		if step+1 < len(steps) {
			step++
		}
		if c.routes && spec.Route != nil {
			if _, err := c.apply(ctx, routeGVR, app, renderWeightedRoute(app, spec, steps[step])); err != nil {
				return state{}, err
			}
		}
		ro["step"] = int64(step)
		ro["weight"] = int64(steps[step])
		ro["updatedAt"] = nowText
		if step+1 < len(steps) {
			ro["phase"] = "Progressing"
			return state{phase: "Progressing", reason: "RolloutProgressing", message: fmt.Sprintf("Canary at %d%%", steps[step]), desired: spec.replicas(), ready: 0, image: stableImage, rollout: ro}, nil
		}
		ro["decision"] = "promote"
		return completePromotion()
	}
	if last.IsZero() || now.Sub(last) >= interval {
		if step+1 < len(steps) {
			step++
			ro["step"] = int64(step)
			ro["weight"] = int64(steps[step])
			ro["updatedAt"] = nowText
			if c.routes && spec.Route != nil {
				if _, err := c.apply(ctx, routeGVR, app, renderWeightedRoute(app, spec, steps[step])); err != nil {
					return state{}, err
				}
			}
			ro["phase"] = "Progressing"
			return state{phase: "Progressing", reason: "RolloutProgressing", message: fmt.Sprintf("Canary at %d%%", steps[step]), desired: spec.replicas(), ready: 0, image: stableImage, rollout: ro}, nil
		}
		ro["decision"] = "promote"
		return completePromotion()
	}
	ro["phase"] = "Progressing"
	return state{phase: "Progressing", reason: "RolloutProgressing", message: fmt.Sprintf("Canary at %d%%", curWeight), desired: spec.replicas(), ready: 0, image: stableImage, rollout: ro}, nil
}

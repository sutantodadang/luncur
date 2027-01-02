package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/sutantodadang/luncur/internal/render"
	"github.com/sutantodadang/luncur/internal/store"
)

// startNativeCanary starts or resumes a native canary/blue-green rollout.
func (s *server) startNativeCanary(ctx context.Context, p store.Project, env store.Environment, a store.App, d store.Deployment, strategy string) error {
	ro, err := s.st.GetRollout(d.ID)
	if errors.Is(err, store.ErrNotFound) {
		ro, err = s.st.CreateRollout(d.ID, a.ID, strategy)
	}
	if err != nil {
		return err
	}
	switch ro.Phase {
	case "starting":
		if err := s.applyNativeCanaryTrack(ctx, p, env, a, d, strategy); err != nil {
			return err
		}
		s.buildLogf(d, "%s: native canary track %s rolling out", strategy, canaryName(a.Name))
		go s.watchNativeCanaryRollout(p, env, a, d)
	case "promoting":
		return s.promoteCanary(ctx, p, env, a, d)
	case "done", "aborted":
		return nil
	default:
		go s.runCanary(p, env, a, d)
	}
	return nil
}

func (s *server) nativeCanaryReplicas(ctx context.Context, env store.Environment, a store.App, strategy string) int32 {
	stable := int32(a.Replicas)
	if st, err := s.nativeApplicationState(ctx, env.Namespace, a.Name); err == nil && st.exists && st.desired > 0 {
		stable = int32(st.desired)
	}
	if stable < 1 {
		stable = 1
	}
	if strategy == "bluegreen" {
		return stable
	}
	return 1
}

func (s *server) applyNativeCanaryTrack(ctx context.Context, p store.Project, env store.Environment, a store.App, d store.Deployment, strategy string) error {
	rendered, err := s.renderApp(p, env, a, d.ImageRef, true)
	if err != nil {
		return err
	}
	res, err := prepareNativeApp(p, env, a, rendered, d.ID+"-canary")
	if err != nil {
		return err
	}
	replicas := s.nativeCanaryReplicas(ctx, env, a, strategy)
	res.spec.Scaling = nil
	res.spec.Replicas = &replicas
	res.spec.Route = nil
	if err := s.ensureEnvNamespace(ctx, env); err != nil {
		return err
	}
	s.ensureNativeController(env.Namespace)
	var support []render.Object
	for _, object := range res.support {
		if object.Kind == "Secret" || object.Kind == "ConfigMap" {
			support = append(support, object)
		}
	}
	if err := s.applyNativeSupport(ctx, env.Namespace, support); err != nil {
		return err
	}
	name := canaryName(a.Name)
	app, err := s.upsertNativeApplicationNamed(ctx, env.Namespace, name, res.spec)
	if err != nil {
		return err
	}
	track := a
	track.Name = name
	return s.applyNativeAlias(ctx, env.Namespace, track, string(app.GetUID()), res.spec.ServicePort)
}

func (s *server) watchNativeCanaryRollout(p store.Project, env store.Environment, a store.App, d store.Deployment) {
	pol, err := s.st.GetAppPolicy(a.ID)
	if err != nil {
		pol = store.DefaultAppPolicy(a.ID)
	}
	timeout := time.Duration(pol.RolloutTimeout) * time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout+2*time.Minute)
	defer cancel()
	started := time.Now()
	name := canaryName(a.Name)
	for {
		if latest, err := s.st.LatestDeployment(a.ID); err == nil && latest.ID != d.ID {
			s.gateFailed(ctx, p, env, a, d, fmt.Sprintf("superseded by deploy #%d before it became ready", latest.Seq), false)
			return
		}
		st, err := s.nativeApplicationState(ctx, env.Namespace, name)
		switch {
		case err != nil:
			log.Printf("native canary %s/%s #%d: %v", env.Namespace, name, d.Seq, err)
		case !st.exists:
			s.gateFailed(ctx, p, env, a, d, "native canary Application was deleted during the rollout", false)
			return
		case st.observed >= st.generation:
			switch st.phase {
			case "Ready", "Suspended":
				ro, err := s.st.GetRollout(d.ID)
				if err == nil {
					switch ro.Phase {
					case "abort-requested":
						s.abortCanary(ctx, p, env, a, d, "aborted by request")
						return
					case "promote-requested":
						if err := s.promoteCanary(ctx, p, env, a, d); err != nil {
							s.abortCanary(ctx, p, env, a, d, "promote failed: "+err.Error())
						}
						return
					case "starting":
						s.startCanarySteps(p, env, a, d)
						return
					}
				}
				s.gateDone(ctx, p, env, a, d)
				return
			case "Failed":
				reason := st.reason
				if reason == "" {
					reason = "native canary rollout failed"
				}
				if st.message != "" {
					reason += ": " + st.message
				}
				s.gateFailed(ctx, p, env, a, d, reason, false)
				return
			}
		}
		if time.Since(started) > timeout {
			s.gateFailed(context.Background(), p, env, a, d, "rollout gate timed out", true)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(rolloutPoll):
		}
	}
}

// promoteNativeMain rolls only the stable native Application to the new
// image, leaving the canary route split in place until cleanup.
func (s *server) promoteNativeMain(ctx context.Context, p store.Project, env store.Environment, a store.App, d store.Deployment) error {
	rendered, err := s.renderApp(p, env, a, d.ImageRef, true)
	if err != nil {
		return err
	}
	res, err := prepareNativeApp(p, env, a, rendered, d.ID)
	if err != nil {
		return err
	}
	if err := s.ensureEnvNamespace(ctx, env); err != nil {
		return err
	}
	s.ensureNativeController(env.Namespace)
	var support []render.Object
	for _, object := range res.support {
		if object.Kind == "Secret" || object.Kind == "ConfigMap" {
			support = append(support, object)
		}
	}
	if err := s.applyNativeSupport(ctx, env.Namespace, support); err != nil {
		return err
	}
	_, err = s.upsertNativeApplication(ctx, env.Namespace, a, res.spec)
	return err
}

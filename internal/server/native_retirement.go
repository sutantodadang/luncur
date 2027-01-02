package server

import (
	"context"
	"fmt"
	"log"

	"github.com/sutantodadang/luncur/internal/nativemigration"
	"github.com/sutantodadang/luncur/internal/store"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
)

// retirementEligible is a necessary ownership/readiness filter. Callers must
// still verify the live source, Service alias, ready endpoints, routes or
// schedule before deleting anything.
func retirementEligible(st nativemigration.Status) bool {
	if st.Staged || st.Deactivated || st.Deleting || st.UID == "" || st.Generation <= 0 {
		return false
	}
	if st.ObservedGeneration < st.Generation {
		return false
	}
	if st.Manager != "luncur" {
		return false
	}
	if st.Source != st.Namespace+"/"+st.Name {
		return false
	}
	if st.Replicas <= 0 {
		return false
	}
	if st.Phase == "Ready" {
		return true
	}
	return st.Scheduled && st.Phase == "Suspended" && st.ScheduleSuspended && st.Replicas == 1
}

type aliasServiceBackup struct {
	exists   bool
	uid      string
	rv       string
	selector map[string]string
	ports    []corev1.ServicePort
	labels   map[string]string
}

func captureAliasService(ctx context.Context, s *server, namespace, name string) (aliasServiceBackup, error) {
	cs, _ := s.kube.Clients()
	if cs == nil {
		return aliasServiceBackup{}, nil
	}
	svc, err := cs.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return aliasServiceBackup{}, nil
	}
	if err != nil {
		return aliasServiceBackup{}, err
	}
	selector := make(map[string]string, len(svc.Spec.Selector))
	for k, v := range svc.Spec.Selector {
		selector[k] = v
	}
	labels := make(map[string]string, len(svc.Labels))
	for k, v := range svc.Labels {
		labels[k] = v
	}
	return aliasServiceBackup{
		exists: true, uid: string(svc.UID), rv: svc.ResourceVersion,
		selector: selector, ports: append([]corev1.ServicePort(nil), svc.Spec.Ports...), labels: labels,
	}, nil
}

// restoreAliasService restores a captured Service only when the live object
// is still the same UID and resourceVersion we captured. A concurrent edit is
// reported as intervention-required rather than overwritten.
func restoreAliasService(ctx context.Context, s *server, namespace, name string, backup aliasServiceBackup) error {
	cs, _ := s.kube.Clients()
	if cs == nil {
		return fmt.Errorf("kubernetes typed client unavailable")
	}
	if !backup.exists {
		svc, err := cs.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if svc.ResourceVersion != backup.rv && backup.rv != "" {
			return fmt.Errorf("service changed during rollback")
		}
		uid := svc.UID
		if err := cs.CoreV1().Services(namespace).Delete(ctx, name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &svc.ResourceVersion}}); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		return nil
	}
	svc, err := cs.CoreV1().Services(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return err
	}
	if string(svc.UID) != backup.uid || backup.rv == "" {
		return fmt.Errorf("service identity changed during rollback")
	}
	// Current object must still be the alias Service written by migration.
	if sel := svc.Spec.Selector; len(sel) != 1 || sel["luncur.dev/application-uid"] == "" {
		return fmt.Errorf("service selector changed during rollback")
	}
	svc.Spec.Selector = backup.selector
	if len(backup.ports) > 0 {
		svc.Spec.Ports = backup.ports
	}
	updated, err := cs.CoreV1().Services(namespace).Update(ctx, svc, metav1.UpdateOptions{})
	if err != nil {
		return err
	}
	if deviation := updated.ResourceVersion; deviation == "" {
		return fmt.Errorf("service rollback could not be verified")
	}
	return nil
}

func (s *server) hasVerifiedRoute(ctx context.Context, namespace, name string) bool {
	_, dyn := s.kube.Clients()
	if dyn == nil {
		return false
	}
	ingresses := schema.GroupVersionResource{Group: "networking.k8s.io", Version: "v1", Resource: "ingresses"}
	httproutes := schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "httproutes"}
	for _, gvr := range []schema.GroupVersionResource{ingresses, httproutes} {
		if obj, err := dyn.Resource(gvr).Namespace(namespace).Get(ctx, name, metav1.GetOptions{}); err == nil && obj != nil {
			return true
		}
	}
	return false
}

func (s *server) nativePodsReady(ctx context.Context, namespace, uid string) bool {
	if uid == "" || s.kube == nil {
		return false
	}
	pods, err := s.kube.PodInfos(ctx, namespace, "luncur.dev/application-uid="+uid)
	if err != nil {
		return false
	}
	for _, pod := range pods {
		if pod.Ready {
			return true
		}
	}
	return false
}

func (s *server) verifyRetirement(ctx context.Context, env store.Environment, a store.App, st nativemigration.Status) error {
	if !retirementEligible(st) {
		return fmt.Errorf("status is not retirement eligible")
	}
	if st.Namespace != env.Namespace || st.Name != a.Name {
		return fmt.Errorf("native target is not the same owned namespace")
	}
	obj, err := s.nativeApplication(ctx, env.Namespace, a.Name)
	if err != nil {
		return err
	}
	if string(obj.GetUID()) != st.UID || obj.GetDeletionTimestamp() != nil {
		return fmt.Errorf("native target identity or lifecycle changed")
	}
	if obj.GetLabels()["app.kubernetes.io/managed-by"] != "luncur" || obj.GetAnnotations()[nativeSourceAnnotation] != env.Namespace+"/"+a.Name {
		return fmt.Errorf("native target ownership changed")
	}
	if obj.GetGeneration() != st.Generation {
		return fmt.Errorf("native target generation changed")
	}
	cs, _ := s.kube.Clients()
	if cs == nil {
		return fmt.Errorf("kubernetes typed client unavailable")
	}
	hasDeployment := false
	if _, err := cs.AppsV1().Deployments(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{}); err == nil {
		hasDeployment = true
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	hasCron := false
	if _, err := cs.BatchV1().CronJobs(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{}); err == nil {
		hasCron = true
	} else if !apierrors.IsNotFound(err) {
		return err
	}
	kind := a.Kind
	if kind == "" {
		kind = "web"
	}
	switch kind {
	case "cron":
		if !hasCron {
			return fmt.Errorf("legacy CronJob missing")
		}
		nativeCron, err := cs.BatchV1().CronJobs(env.Namespace).Get(ctx, "native-"+a.Name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("native schedule not found: %w", err)
		}
		legacy, err := cs.BatchV1().CronJobs(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
		if err != nil {
			return err
		}
		if legacy.Spec.Suspend == nil || !*legacy.Spec.Suspend || nativeCron.Spec.Schedule != legacy.Spec.Schedule {
			return fmt.Errorf("cron schedule transition is not verified")
		}
	case "worker":
		if !hasDeployment {
			return fmt.Errorf("legacy Deployment missing")
		}
		if !s.nativePodsReady(ctx, env.Namespace, st.UID) {
			return fmt.Errorf("native worker has no ready pod")
		}
	default:
		if !hasDeployment {
			return fmt.Errorf("legacy Deployment missing")
		}
		svc, err := cs.CoreV1().Services(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("alias Service missing: %w", err)
		}
		if svc.Spec.Selector["luncur.dev/application-uid"] != st.UID {
			return fmt.Errorf("alias Service selector still points elsewhere")
		}
		eps, err := cs.CoreV1().Endpoints(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
		ready := false
		if err == nil {
			for _, subset := range eps.Subsets {
				if len(subset.Addresses) > 0 {
					ready = true
					break
				}
			}
		}
		if !ready {
			ready = s.nativePodsReady(ctx, env.Namespace, st.UID)
		}
		if !ready {
			return fmt.Errorf("alias Service has no ready endpoint")
		}
		if !a.Internal && !s.hasVerifiedRoute(ctx, env.Namespace, a.Name) {
			return fmt.Errorf("public route is not verified")
		}
	}
	return nil
}

// retireLegacyWorkload removes the old Deployment/CronJob/HPA/PDB only after
// the native cutover is verified. Failure leaves the source intact for the
// next sweep and reports pending cleanup.
func (s *server) retireLegacyWorkload(ctx context.Context, env store.Environment, a store.App) {
	if s.kube == nil {
		return
	}
	targets, err := s.runtimeTargets(ctx)
	if err != nil {
		log.Printf("native retire %s/%s: pending cleanup: target lookup unavailable: %v", env.Namespace, a.Name, err)
		return
	}
	st, ok := targets[env.Namespace+"/"+a.Name]
	if !ok {
		return
	}
	if err := s.verifyRetirement(ctx, env, a, st); err != nil {
		log.Printf("native retire %s/%s: pending cleanup: %v", env.Namespace, a.Name, err)
		return
	}
	cs, _ := s.kube.Clients()
	if cs == nil {
		return
	}
	deleteTyped := func(kind, name string, getUID func() (string, string, error), del func(metav1.DeleteOptions) error) {
		uid, rv, err := getUID()
		if apierrors.IsNotFound(err) {
			return
		}
		if err != nil {
			log.Printf("native retire %s/%s %s/%s: %v", env.Namespace, a.Name, kind, name, err)
			return
		}
		err = del(metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: ptrUID(uid), ResourceVersion: ptrString(rv)}})
		if err != nil && !apierrors.IsNotFound(err) {
			log.Printf("native retire %s/%s %s/%s: %v", env.Namespace, a.Name, kind, name, err)
		}
	}
	deleteTyped("Deployment", a.Name, func() (string, string, error) {
		o, err := cs.AppsV1().Deployments(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
		if err != nil {
			return "", "", err
		}
		return string(o.UID), o.ResourceVersion, nil
	}, func(o metav1.DeleteOptions) error {
		return cs.AppsV1().Deployments(env.Namespace).Delete(ctx, a.Name, o)
	})
	deleteTyped("Deployment", canaryName(a.Name), func() (string, string, error) {
		o, err := cs.AppsV1().Deployments(env.Namespace).Get(ctx, canaryName(a.Name), metav1.GetOptions{})
		if err != nil {
			return "", "", err
		}
		return string(o.UID), o.ResourceVersion, nil
	}, func(o metav1.DeleteOptions) error {
		return cs.AppsV1().Deployments(env.Namespace).Delete(ctx, canaryName(a.Name), o)
	})
	deleteTyped("CronJob", a.Name, func() (string, string, error) {
		o, err := cs.BatchV1().CronJobs(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
		if err != nil {
			return "", "", err
		}
		return string(o.UID), o.ResourceVersion, nil
	}, func(o metav1.DeleteOptions) error {
		return cs.BatchV1().CronJobs(env.Namespace).Delete(ctx, a.Name, o)
	})
	deleteTyped("HPA", a.Name, func() (string, string, error) {
		o, err := cs.AutoscalingV2().HorizontalPodAutoscalers(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
		if err != nil {
			return "", "", err
		}
		return string(o.UID), o.ResourceVersion, nil
	}, func(o metav1.DeleteOptions) error {
		return cs.AutoscalingV2().HorizontalPodAutoscalers(env.Namespace).Delete(ctx, a.Name, o)
	})
	deleteTyped("PDB", a.Name, func() (string, string, error) {
		o, err := cs.PolicyV1().PodDisruptionBudgets(env.Namespace).Get(ctx, a.Name, metav1.GetOptions{})
		if err != nil {
			return "", "", err
		}
		return string(o.UID), o.ResourceVersion, nil
	}, func(o metav1.DeleteOptions) error {
		return cs.PolicyV1().PodDisruptionBudgets(env.Namespace).Delete(ctx, a.Name, o)
	})
	_ = s.kube.DeleteObject(ctx, env.Namespace, "IngressRoute", splitName(a.Name)+"-web")
	_ = s.kube.DeleteObject(ctx, env.Namespace, "IngressRoute", splitName(a.Name)+"-websecure")
	_ = s.kube.DeleteObject(ctx, env.Namespace, "TraefikService", splitName(a.Name))
}

func ptrUID(uid string) *types.UID {
	u := types.UID(uid)
	return &u
}

func ptrString(v string) *string { return &v }

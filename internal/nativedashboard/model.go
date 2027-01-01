// Package nativedashboard implements the optional native dashboard.
// Only bounded projections reach SSE clients; explicit edit details use user RBAC.
package nativedashboard

import (
	"strings"
	"time"
	"unicode/utf8"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	applications = "applications"
	builds       = "builds"
	releases     = "releases"
	deployments  = "deployments"
	cronjobs     = "cronjobs"
	jobs         = "jobs"
)

type row struct {
	Key           string `json:"key"`
	Kind          string `json:"kind"`
	Namespace     string `json:"namespace"`
	Name          string `json:"name"`
	UID           string `json:"uid"`
	Phase         string `json:"phase"`
	Image         string `json:"image,omitempty"`
	Revision      string `json:"revision,omitempty"`
	Release       string `json:"release,omitempty"`
	Owner         string `json:"owner,omitempty"`
	ReplicasKnown bool   `json:"replicasKnown"`
	Desired       int64  `json:"desired"`
	Available     int64  `json:"available"`
	Created       string `json:"created,omitempty"`
}

// projected is the informer's stored object. Retain identity and resource
// version for client-go; discard raw specs, annotations, env and status prose.
type projected struct {
	metav1.TypeMeta
	metav1.ObjectMeta
	Row row
}

func (p *projected) DeepCopyObject() runtime.Object {
	copy := *p
	copy.ObjectMeta = *p.DeepCopy()
	return &copy
}

func bounded(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func project(kind string, obj *unstructured.Unstructured) *projected {
	get := func(path ...string) string {
		s, _, _ := unstructured.NestedString(obj.Object, path...)
		return bounded(s, 512)
	}
	number := func(path ...string) int64 {
		n, _, _ := unstructured.NestedInt64(obj.Object, path...)
		return n
	}
	r := row{Kind: kind, Namespace: obj.GetNamespace(), Name: obj.GetName(), UID: string(obj.GetUID()), Phase: "Pending"}
	r.Key = kind + "/" + r.Namespace + "/" + r.Name
	if ts := obj.GetCreationTimestamp(); !ts.IsZero() {
		r.Created = ts.UTC().Format(time.RFC3339)
	}
	observed := number("status", "observedGeneration")
	switch kind {
	case applications:
		r.Release = get("spec", "releaseRef", "name")
		if observed == obj.GetGeneration() && observed > 0 {
			r.ReplicasKnown = get("spec", "kind") != "cron"
			r.Desired = number("status", "desiredReplicas")
			r.Available = number("status", "availableReplicas")
			r.Phase = allowedPhase(get("status", "phase"), "Ready", "Progressing", "Failed", "Suspended")
			r.Image = get("status", "resolvedImage")
		} else if obj.GetGeneration() > 0 {
			r.Phase = "Progressing"
		}
		if r.Image == "" {
			r.Image = get("spec", "image")
		}
	case builds:
		r.Revision = get("spec", "commit")
		if observed == obj.GetGeneration() && observed > 0 {
			r.Phase = allowedPhase(get("status", "phase"), "Starting", "Running", "Succeeded", "Failed")
			r.Image = get("status", "image")
		}
	case releases:
		r.Phase = "Recorded"
		r.Image = get("spec", "image")
		r.Revision = get("spec", "sourceRevision")
	case cronjobs:
		owner := metav1.GetControllerOf(obj)
		// CronJobs must have the same UID-scoped Application ownership shape
		// as other controller-managed children.
		if owner == nil || owner.APIVersion != "luncur.dev/v1alpha1" || owner.Kind != "Application" ||
			owner.UID == "" || obj.GetName() != "native-"+owner.Name ||
			obj.GetLabels()["luncur.dev/application-uid"] != string(owner.UID) ||
			obj.GetLabels()["app.kubernetes.io/managed-by"] != "luncur-native" {
			r.Key = ""
			break
		}
		r.Owner = owner.Name
		r.Revision = get("spec", "schedule")
		r.Image = workloadImage(obj, "spec", "jobTemplate", "spec", "template", "spec", "containers")
		suspended, _, _ := unstructured.NestedBool(obj.Object, "spec", "suspend")
		active, _, _ := unstructured.NestedSlice(obj.Object, "status", "active")
		r.Phase = "Ready" // schedule declared, not proof of successful execution
		if suspended {
			r.Phase = "Suspended"
		} else if len(active) > 0 {
			r.Phase = "Running"
		}
	case jobs:
		owner := metav1.GetControllerOf(obj)
		switch obj.GetLabels()["app.kubernetes.io/managed-by"] {
		case "luncur-native":
			if owner == nil || owner.APIVersion != "batch/v1" || owner.Kind != "CronJob" ||
				owner.UID == "" || !strings.HasPrefix(owner.Name, "native-") ||
				obj.GetLabels()["luncur.dev/application-uid"] == "" {
				r.Key = ""
				break
			}
			r.Owner = owner.Name
		case "luncur-native-job-cli":
			an := obj.GetAnnotations()
			if len(obj.GetOwnerReferences()) != 0 || an["luncur.dev/release-uid"] == "" || an["luncur.dev/release-name"] == "" {
				r.Key = ""
				break
			}
			r.Release = bounded(an["luncur.dev/release-name"], 253)
		default:
			r.Key = ""
		}
		if r.Key == "" {
			break
		}
		r.Image = workloadImage(obj, "spec", "template", "spec", "containers")
		r.ReplicasKnown = true
		r.Desired = number("spec", "completions")
		if r.Desired == 0 {
			r.Desired = 1
		}
		r.Available = number("status", "succeeded")
		suspended, _, _ := unstructured.NestedBool(obj.Object, "spec", "suspend")
		switch {
		case jobCondition(obj, "Failed"):
			r.Phase = "Failed"
		case jobCondition(obj, "Complete"):
			r.Phase = "Succeeded"
		case suspended:
			r.Phase = "Suspended"
		case number("status", "active") > 0:
			r.Phase = "Running"
		}
	case deployments:
		owner := metav1.GetControllerOf(obj)
		// Label selection is an optimization, not an ownership proof.
		if owner == nil || owner.APIVersion != "luncur.dev/v1alpha1" || owner.Kind != "Application" || owner.UID == "" || obj.GetLabels()["app.kubernetes.io/managed-by"] != "luncur-native" {
			r.Key = "" // never publish unrelated Deployment data
			break
		}
		r.Owner = owner.Name
		r.ReplicasKnown = true
		r.Desired = number("spec", "replicas")
		r.Available = number("status", "availableReplicas")
		r.Phase = "Progressing"
		if observed >= obj.GetGeneration() && observed > 0 {
			switch {
			case r.Desired == 0:
				r.Phase = "Suspended"
			case deploymentFailed(obj):
				r.Phase = "Failed"
			case number("status", "updatedReplicas") == r.Desired && number("status", "replicas") == r.Desired && r.Available >= r.Desired:
				r.Phase = "Ready"
			}
		}
		r.Image = workloadImage(obj, "spec", "template", "spec", "containers")
	}
	if obj.GetDeletionTimestamp() != nil {
		r.Phase = "Terminating"
	}
	return &projected{ObjectMeta: metav1.ObjectMeta{Name: obj.GetName(), Namespace: obj.GetNamespace(), UID: obj.GetUID(), ResourceVersion: obj.GetResourceVersion()}, Row: r}
}

func allowedPhase(p string, allow ...string) string {
	for _, v := range allow {
		if p == v {
			return p
		}
	}
	return "Pending"
}
func deploymentFailed(obj *unstructured.Unstructured) bool {
	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, item := range conditions {
		c, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if (c["type"] == "Progressing" && c["status"] == "False" && c["reason"] == "ProgressDeadlineExceeded") || (c["type"] == "ReplicaFailure" && c["status"] == "True") {
			return true
		}
	}
	return false
}

func validRow(r row, kind, namespace string) bool {
	return r.Key != "" && r.Kind == kind && r.Namespace == namespace && r.Name != "" && r.UID != "" &&
		!strings.ContainsAny(r.Name, "/\n\r")
}

func workloadImage(obj *unstructured.Unstructured, path ...string) string {
	containers, _, _ := unstructured.NestedSlice(obj.Object, path...)
	for _, item := range containers {
		c, ok := item.(map[string]any)
		if !ok || c["name"] != "app" {
			continue
		}
		img, _ := c["image"].(string)
		return bounded(img, 512)
	}
	return ""
}

func jobCondition(obj *unstructured.Unstructured, kind string) bool {
	conditions, _, _ := unstructured.NestedSlice(obj.Object, "status", "conditions")
	for _, item := range conditions {
		if c, ok := item.(map[string]any); ok && c["type"] == kind && c["status"] == "True" {
			return true
		}
	}
	return false
}

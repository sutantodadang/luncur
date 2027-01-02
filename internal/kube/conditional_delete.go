package kube

import (
	"context"
	"fmt"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// DeleteObjectIfUnchanged deletes one object only when its UID and
// resourceVersion still match. Confirmed absence is idempotent.
func (c *Client) DeleteObjectIfUnchanged(ctx context.Context, namespace, kind, name string, uid types.UID, rv string) error {
	if uid == "" || rv == "" {
		return fmt.Errorf("conditional delete requires uid and resourceVersion")
	}
	gvr, ok := gvrByKind[kind]
	if !ok {
		return fmt.Errorf("no GVR for kind %q", kind)
	}
	uidCopy, rvCopy := uid, rv
	opts := metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uidCopy, ResourceVersion: &rvCopy}}
	var err error
	if clusterScoped[kind] {
		err = c.dyn.Resource(gvr).Delete(ctx, name, opts)
	} else {
		err = c.dyn.Resource(gvr).Namespace(namespace).Delete(ctx, name, opts)
	}
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("conditional delete %s/%s: %w", kind, name, err)
	}
	return nil
}

package server

import (
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

type objectIdentity struct {
	Namespace string
	Name      string
	UID       types.UID
	RV        string
}

func identityOf(obj metav1.Object) objectIdentity {
	if obj == nil {
		return objectIdentity{}
	}
	return objectIdentity{
		Namespace: obj.GetNamespace(),
		Name:      obj.GetName(),
		UID:       obj.GetUID(),
		RV:        obj.GetResourceVersion(),
	}
}

func (id objectIdentity) deleteOptions() (metav1.DeleteOptions, error) {
	if id.Namespace == "" || id.Name == "" || id.UID == "" || id.RV == "" {
		return metav1.DeleteOptions{}, fmt.Errorf("object identity requires namespace, name, uid and resourceVersion")
	}
	uid := id.UID
	rv := id.RV
	return metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid, ResourceVersion: &rv}}, nil
}

func (id objectIdentity) validate() error {
	if id.Namespace == "" || id.Name == "" || id.UID == "" || id.RV == "" {
		return fmt.Errorf("object identity requires namespace, name, uid and resourceVersion")
	}
	return nil
}

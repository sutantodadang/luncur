package services

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	ktesting "k8s.io/client-go/testing"
)

type fakeIdentity struct {
	client *dynamicfake.FakeDynamicClient
	err    error
}

func (f fakeIdentity) Client(context.Context, *http.Request) (dynamic.Interface, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.client, nil
}

func accessClient(action func(ktesting.Action) (bool, runtime.Object, error)) *dynamicfake.FakeDynamicClient {
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{})
	client.PrependReactor("create", "selfsubjectaccessreviews", action)
	return client
}

func TestKubernetesAccessServiceUsesSubjectAccessReview(t *testing.T) {
	allowed := true
	denyErr := error(nil)
	client := accessClient(func(a ktesting.Action) (bool, runtime.Object, error) {
		if denyErr != nil {
			return true, nil, denyErr
		}
		obj := a.(ktesting.CreateAction).GetObject().(*unstructured.Unstructured).DeepCopy()
		_ = unstructured.SetNestedField(obj.Object, allowed, "status", "allowed")
		return true, obj, nil
	})
	svc := NewKubernetesAccessService(fakeIdentity{client: client})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	scope := Scope{Namespace: "tenant-a", Group: "luncur.dev", Resource: "applications", Verb: "get", Name: "web"}
	if _, err := svc.Authorize(t.Context(), req, scope); err != nil {
		t.Fatalf("allowed request rejected: %v", err)
	}
	allowed = false
	if _, err := svc.Authorize(t.Context(), req, scope); !errors.Is(err, ErrForbidden) {
		t.Fatalf("denied request error = %v, want forbidden", err)
	}
	denyErr = apierrors.NewUnauthorized("expired")
	if _, err := svc.Authorize(t.Context(), req, scope); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("unauthorized review error = %v, want unauthenticated", err)
	}
	denyErr = apierrors.NewServiceUnavailable("down")
	if _, err := svc.Authorize(t.Context(), req, scope); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("unavailable review error = %v, want unavailable", err)
	}
	denyErr = nil
	allowed = true
	if _, err := svc.Authorize(t.Context(), req, Scope{Namespace: "", Resource: "applications", Verb: "get"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("missing namespace error = %v, want forbidden", err)
	}
	if len(client.Actions()) == 0 {
		t.Fatal("expected SelfSubjectAccessReview calls")
	}
}

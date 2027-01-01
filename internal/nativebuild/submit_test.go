package nativebuild

import (
	"context"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"
)

func TestSubmitBuildDryRunAndDuplicateDelivery(t *testing.T) {
	ctx := context.Background()
	_, client := newTestController(t)
	o := SubmitOptions{Namespace: "builds", GitHost: "github.com", Spec: Spec{
		GitURL: "https://github.com/org/repo.git", Commit: strings.Repeat("a", 40), Repository: "app",
	}}
	client.PrependReactor("create", "builds", func(a ktesting.Action) (bool, runtime.Object, error) {
		create := a.(ktesting.CreateActionImpl)
		obj := create.GetObject().(*unstructured.Unstructured)
		obj.SetUID("server-uid")
		if len(create.GetCreateOptions().DryRun) > 0 {
			if create.GetCreateOptions().DryRun[0] != metav1.DryRunAll {
				t.Fatal("expected server-side dry-run")
			}
			return true, obj, nil
		}
		return false, nil, nil
	})
	first, err := SubmitBuild(ctx, client, o)
	if err != nil || !first.DryRun || first.Existing {
		t.Fatalf("first: %+v, %v", first, err)
	}
	o.Apply = true
	second, err := SubmitBuild(ctx, client, o)
	if err != nil || second.DryRun || second.Existing || second.Name != first.Name {
		t.Fatalf("actual: %+v, %v", second, err)
	}
	// Equivalent defaults must have the same identity.
	o.Spec.Context = "."
	o.Spec.TimeoutSeconds = 900
	duplicate, err := SubmitBuild(ctx, client, o)
	if err != nil || !duplicate.Existing || duplicate.Name != second.Name || duplicate.UID != second.UID {
		t.Fatalf("duplicate: %+v, %v", duplicate, err)
	}
	o.Attempt = "manual-retry-1"
	retry, err := SubmitBuild(ctx, client, o)
	if err != nil || retry.Name == first.Name || retry.Existing {
		t.Fatalf("explicit retry: %+v, %v", retry, err)
	}
	for _, action := range client.Actions() {
		if action.GetResource() != BuildGVR || (action.GetVerb() != "create" && action.GetVerb() != "get") {
			t.Fatal("unexpected permission or mutation")
		}
	}
	obj, err := client.Resource(BuildGVR).Namespace(o.Namespace).Get(ctx, retry.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	obj.SetAnnotations(nil)
	if _, err := client.Resource(BuildGVR).Namespace(o.Namespace).Update(ctx, obj, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := SubmitBuild(ctx, client, o); err == nil {
		t.Fatal("foreign collision incorrectly adopted")
	}
}

func TestSubmitBuildRejectsInvalidBeforeAPI(t *testing.T) {
	_, client := newTestController(t)
	o := SubmitOptions{Namespace: "builds", GitHost: "github.com", Spec: Spec{GitURL: "https://user:secret@github.com/org/repo", Commit: strings.Repeat("a", 40), Repository: "app"}, Apply: true}
	if _, err := SubmitBuild(context.Background(), client, o); err == nil || len(client.Actions()) != 0 {
		t.Fatal("credential-bearing URL accepted")
	}
	o.Spec.GitURL = "https://other.example/org/repo"
	if _, err := SubmitBuild(context.Background(), client, o); err == nil || len(client.Actions()) != 0 {
		t.Fatal("unapproved Git host accepted")
	}
	o.Spec.GitURL = "https://github.com/org/repo"
	o.Spec.Commit = "main"
	if _, err := SubmitBuild(context.Background(), client, o); err == nil || len(client.Actions()) != 0 {
		t.Fatal("mutable revision accepted")
	}
}

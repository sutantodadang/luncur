package nativemigration

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	ktesting "k8s.io/client-go/testing"
)

func TestCopyConfigMissingSecretDryRunAndCreate(t *testing.T) {
	s, req, kube, _ := fakeService(t)
	ctx := context.Background()
	secretName := "web-env"
	if err := kube.CoreV1().Secrets(req.TargetNamespace).Delete(ctx, secretName, metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	kube.PrependReactor("create", "secrets", func(action ktesting.Action) (bool, runtime.Object, error) {
		create := action.(ktesting.CreateActionImpl)
		if len(create.GetCreateOptions().DryRun) == 0 {
			return false, nil, nil
		}
		return true, create.GetObject().(*corev1.Secret).DeepCopy(), nil
	})
	first, err := s.CopyConfig(ctx, req, true)
	if err != nil || len(first.Items) != 1 || first.Items[0].Action != "wouldCreate" || first.Items[0].Kind != "Secret" {
		t.Fatalf("dry copy: %+v %v", first, err)
	}
	if _, err := kube.CoreV1().Secrets(req.TargetNamespace).Get(ctx, secretName, metav1.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("dry-run copied a Secret")
	}
	result, err := s.CopyConfig(ctx, req, false)
	if err != nil || len(result.Items) != 1 || result.Items[0].Action != "created" {
		t.Fatalf("copy: %+v %v", result, err)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "DO-NOT-LOG-SECRET") {
		t.Fatal("copy result leaked Secret data")
	}
	target, err := kube.CoreV1().Secrets(req.TargetNamespace).Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(target.Data["TOKEN"]) != "DO-NOT-LOG-SECRET" || target.Type != corev1.SecretTypeOpaque {
		t.Fatalf("target secret not copied: %+v", target)
	}
	again, err := s.CopyConfig(ctx, req, false)
	if err != nil || len(again.Items) != 1 || again.Items[0].Action != "unchanged" {
		t.Fatalf("rerun copy: %+v %v", again, err)
	}
}

func TestCopyConfigCopiesConfigMapAndRefusesDrift(t *testing.T) {
	s, req, kube, _ := fakeService(t)
	ctx := context.Background()
	cfg := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: "web-cfg", Namespace: req.SourceNamespace, UID: "cfg-uid", ResourceVersion: "50"},
		Data:       map[string]string{"MODE": "production", "NOTE": "PRIVATE-CONFIG-VALUE"},
	}
	if _, err := kube.CoreV1().ConfigMaps(req.SourceNamespace).Create(ctx, cfg, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	dep, err := kube.AppsV1().Deployments(req.SourceNamespace).Get(ctx, req.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	dep.Spec.Template.Spec.Containers[0].EnvFrom = append([]corev1.EnvFromSource{{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "web-cfg"}}}}, dep.Spec.Template.Spec.Containers[0].EnvFrom...)
	if _, err = kube.AppsV1().Deployments(req.SourceNamespace).Update(ctx, dep, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	kube.PrependReactor("create", "configmaps", func(action ktesting.Action) (bool, runtime.Object, error) {
		create := action.(ktesting.CreateActionImpl)
		if len(create.GetCreateOptions().DryRun) == 0 {
			return false, nil, nil
		}
		return true, create.GetObject().(*corev1.ConfigMap).DeepCopy(), nil
	})
	result, err := s.CopyConfig(ctx, req, false)
	if err != nil || len(result.Items) != 2 {
		t.Fatalf("copy config: %+v %v", result, err)
	}
	byKind := map[string]ConfigCopyItem{}
	for _, item := range result.Items {
		byKind[item.Kind] = item
	}
	if byKind["ConfigMap"].Name != "web-cfg" || byKind["ConfigMap"].Action != "created" || byKind["Secret"].Action != "unchanged" {
		t.Fatalf("unexpected config copy items: %+v", result.Items)
	}
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), "PRIVATE-CONFIG-VALUE") {
		t.Fatal("copy result leaked ConfigMap data")
	}
	target, err := kube.CoreV1().ConfigMaps(req.TargetNamespace).Get(ctx, "web-cfg", metav1.GetOptions{})
	if err != nil || target.Data["MODE"] != "production" {
		t.Fatalf("target config not copied: %+v %v", target, err)
	}
	target.Data["MODE"] = "changed"
	if _, err = kube.CoreV1().ConfigMaps(req.TargetNamespace).Update(ctx, target, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CopyConfig(ctx, req, false); err == nil {
		t.Fatal("config copy overwrote a differing target ConfigMap")
	}
}

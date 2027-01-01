package nativebuild

import (
	"context"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestPrivateGitCredentialIsolatedFromBuildContainer(t *testing.T) {
	cfg := testConfig()
	cfg.PrivateGitURL = "https://github.com/org/repo.git"
	cfg.GitCredentialSecret = "git-read-only"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	b := testBuild()
	spec, err := decodeSpec(b, cfg.GitHost)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := renderJob(cfg, b, spec)
	if err != nil {
		t.Fatal(err)
	}
	var job batchv1.Job
	if err := runtime.DefaultUnstructuredConverter.FromUnstructured(raw.Object, &job); err != nil {
		t.Fatal(err)
	}
	pod := job.Spec.Template.Spec
	if len(pod.InitContainers) != 1 || len(pod.Containers) != 1 || pod.InitContainers[0].Args[0] != "fetch-only" || pod.Containers[0].Args[0] != "build-only" {
		t.Fatal("private source not isolated into dedicated init container")
	}
	mounts := func(c corev1.Container) map[string]bool {
		m := map[string]bool{}
		for _, v := range c.VolumeMounts {
			m[v.Name] = v.ReadOnly
		}
		return m
	}
	fetch, main := mounts(pod.InitContainers[0]), mounts(pod.Containers[0])
	if len(fetch) != 2 || !fetch["git-auth"] || len(main) != 3 || !main["registry-auth"] || !main["buildkit-tls"] {
		t.Fatalf("unexpected volume mounts: fetch %v, main %v", fetch, main)
	}
	if _, ok := main["git-auth"]; ok {
		t.Fatal("BuildKit container mounted Git credentials")
	}
	for _, v := range pod.Volumes {
		if v.Name == "git-auth" && (v.Secret == nil || v.Secret.SecretName != cfg.GitCredentialSecret || len(v.Secret.Items) != 2) {
			t.Fatal("wrong fixed Git credential Secret")
		}
	}
	for _, env := range pod.InitContainers[0].Env {
		if env.Name == "LUNCUR_BUILDKIT_ADDR" || env.Name == "DOCKER_CONFIG" || env.ValueFrom != nil {
			t.Fatal("fetch container received unexpected BuildKit credentials")
		}
	}
	spec.GitURL = "https://github.com/other/repo.git"
	if _, err := renderJob(cfg, b, spec); err == nil {
		t.Fatal("different repository got private credentials")
	}
	cfg.PrivateGitURL = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("credential configured without exact repository")
	}
	cfg.PrivateGitURL = "https://github.com/org/repo.git"
	cfg.GitCredentialSecret = cfg.TLSSecret
	if err := cfg.Validate(); err == nil {
		t.Fatal("shared credential secret accepted")
	}
}

func TestPrivateGitControllerFailsClosedForDifferentRepository(t *testing.T) {
	c, client := newTestController(t, testBuild())
	c.cfg.PrivateGitURL = "https://github.com/other/repo.git"
	c.cfg.GitCredentialSecret = "git"
	if err := c.cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := c.reconcile(context.Background(), "demo"); err != nil {
		t.Fatal(err)
	}
	if state := readState(getBuild(t, c)); state.phase != "Failed" || state.reason != "InvalidSpec" {
		t.Fatalf("unexpected state %+v", state)
	}
	for _, a := range client.Actions() {
		if a.GetVerb() == "create" && a.GetResource() == jobGVR {
			t.Fatal("unapproved repository created a Job")
		}
	}
}

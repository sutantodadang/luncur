package nativebuild

import (
	"fmt"
	"reflect"

	"github.com/sutantodadang/luncur/internal/native"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
)

func ptr[T any](v T) *T { return &v }

const (
	runnerName           = "build"
	serviceAccount       = "luncur-native-build-job"
	jobTTL         int32 = 3600
)

func renderJob(cfg Config, obj *unstructured.Unstructured, s Spec) (*unstructured.Unstructured, error) {
	labels := map[string]string{managedLabel: manager, native.Group + "/build-id": identity(obj)}
	env := []corev1.EnvVar{
		{Name: "LUNCUR_GIT_URL", Value: s.GitURL},
		{Name: "LUNCUR_GIT_COMMIT", Value: s.Commit},
		{Name: "LUNCUR_BUILD_CONTEXT", Value: s.Context},
		{Name: "LUNCUR_IMAGE_REF", Value: outputRepository(cfg, s) + ":build-" + identity(obj)},
		{Name: "LUNCUR_BUILDKIT_ADDR", Value: cfg.BuildkitAddress},
		{Name: "HOME", Value: "/work/home"},
		{Name: "TMPDIR", Value: "/work/tmp"},
	}
	volumes := []corev1.Volume{
		{Name: "work", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{SizeLimit: ptr(resource.MustParse("2Gi"))}}},
		{Name: "buildkit-tls", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName: cfg.TLSSecret, DefaultMode: ptr(int32(0440)),
			Items: []corev1.KeyToPath{{Key: "ca.pem", Path: "ca.pem"}, {Key: "cert.pem", Path: "cert.pem"}, {Key: "key.pem", Path: "key.pem"}},
		}}},
	}
	mounts := []corev1.VolumeMount{
		{Name: "work", MountPath: "/work"},
		{Name: "buildkit-tls", MountPath: "/buildkit-tls", ReadOnly: true},
	}
	if cfg.RegistrySecret != "" {
		env = append(env, corev1.EnvVar{Name: "DOCKER_CONFIG", Value: "/registry-auth"})
		volumes = append(volumes, corev1.Volume{Name: "registry-auth", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName: cfg.RegistrySecret, DefaultMode: ptr(int32(0440)), Items: []corev1.KeyToPath{{Key: ".dockerconfigjson", Path: "config.json"}},
		}}})
		mounts = append(mounts, corev1.VolumeMount{Name: "registry-auth", MountPath: "/registry-auth", ReadOnly: true})
	}
	job := batchv1.Job{
		TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "Job"},
		ObjectMeta: metav1.ObjectMeta{
			Name: jobName(obj), Namespace: obj.GetNamespace(), Labels: labels,
			OwnerReferences: []metav1.OwnerReference{{APIVersion: native.APIVersion, Kind: Kind, Name: obj.GetName(), UID: obj.GetUID(), Controller: ptr(true)}},
		},
		Spec: batchv1.JobSpec{
			Parallelism: ptr(int32(1)), Completions: ptr(int32(1)), BackoffLimit: ptr(int32(0)),
			PodReplacementPolicy:  ptr(batchv1.Failed),
			ActiveDeadlineSeconds: ptr(s.TimeoutSeconds),
			// TTL is deliberately NOT set until the terminal Build result is
			// durable. A long failover cannot erase the only result first.
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					ServiceAccountName: serviceAccount, AutomountServiceAccountToken: ptr(false),
					RestartPolicy: corev1.RestartPolicyNever,
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: ptr(true), RunAsUser: ptr(int64(65532)), RunAsGroup: ptr(int64(65532)), FSGroup: ptr(int64(65532)),
						SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
					},
					Volumes: volumes,
					Containers: []corev1.Container{{
						Name: runnerName, Image: cfg.RunnerImage, ImagePullPolicy: corev1.PullIfNotPresent,
						Env: env, VolumeMounts: mounts, WorkingDir: "/work",
						TerminationMessagePath: "/dev/termination-log", TerminationMessagePolicy: corev1.TerminationMessageReadFile,
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: ptr(false), ReadOnlyRootFilesystem: ptr(true),
							Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
						},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("64Mi"), corev1.ResourceEphemeralStorage: resource.MustParse("256Mi")},
							Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("512Mi"), corev1.ResourceEphemeralStorage: resource.MustParse("2Gi")},
						},
					}},
				},
			},
		},
	}
	// Private credentials exist only in the dedicated fetch init container.
	// The BuildKit client receives only an archived source tree and has no
	// Git credential mount, even if the repository contains malicious links.
	if cfg.PrivateGitURL != "" {
		if s.GitURL != cfg.PrivateGitURL || cfg.GitCredentialSecret == "" {
			return nil, fmt.Errorf("private build repository does not match the approved configuration")
		}
		pod := &job.Spec.Template.Spec
		pod.Volumes = append(pod.Volumes, corev1.Volume{Name: "git-auth", VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
			SecretName: cfg.GitCredentialSecret, DefaultMode: ptr(int32(0440)),
			Items: []corev1.KeyToPath{{Key: "username", Path: "username"}, {Key: "token", Path: "token"}},
		}}})
		main := &pod.Containers[0]
		fetch := main.DeepCopy()
		fetch.Name = "fetch"
		fetch.Args = []string{"fetch-only"}
		fetch.Env = []corev1.EnvVar{
			{Name: "LUNCUR_GIT_URL", Value: s.GitURL},
			{Name: "LUNCUR_GIT_COMMIT", Value: s.Commit},
			{Name: "LUNCUR_PRIVATE_GIT_URL", Value: cfg.PrivateGitURL},
			{Name: "HOME", Value: "/work/home"},
			{Name: "TMPDIR", Value: "/work/tmp"},
		}
		fetch.VolumeMounts = []corev1.VolumeMount{
			{Name: "work", MountPath: "/work"},
			{Name: "git-auth", MountPath: "/git-auth", ReadOnly: true},
		}
		pod.InitContainers = []corev1.Container{*fetch}
		main.Args = []string{"build-only"}
	}
	data, err := runtime.DefaultUnstructuredConverter.ToUnstructured(&job)
	return &unstructured.Unstructured{Object: data}, err
}

func ownedJob(job, build *unstructured.Unstructured) bool {
	ref := metav1.GetControllerOf(job)
	return ref != nil && ref.APIVersion == native.APIVersion && ref.Kind == Kind &&
		ref.Name == build.GetName() && ref.UID == build.GetUID() &&
		job.GetName() == jobName(build) && job.GetLabels()[managedLabel] == manager &&
		job.GetLabels()[native.Group+"/build-id"] == identity(build)
}

func jobTerminal(job *unstructured.Unstructured) (complete, failed bool) {
	conditions, _, _ := unstructured.NestedSlice(job.Object, "status", "conditions")
	for _, raw := range conditions {
		if condition, ok := raw.(map[string]any); ok && condition["status"] == "True" {
			complete = complete || condition["type"] == "Complete"
			failed = failed || condition["type"] == "Failed"
		}
	}
	return complete, failed
}

func changed(old, next *unstructured.Unstructured) bool {
	return old.GetUID() != next.GetUID() || old.GetGeneration() != next.GetGeneration() ||
		!reflect.DeepEqual(old.GetDeletionTimestamp(), next.GetDeletionTimestamp())
}

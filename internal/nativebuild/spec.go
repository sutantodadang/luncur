// Package nativebuild implements the optional, database-free Build workflow.
// The controller runs Jobs, but never handles source, registry credentials or
// BuildKit traffic itself. BuildKit is an independently provisioned backend.
package nativebuild

import (
	"crypto/sha256"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/sutantodadang/luncur/internal/native"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
)

const (
	Kind         = "Build"
	manager      = "luncur-native-build"
	managedLabel = "app.kubernetes.io/managed-by"
)

var (
	BuildGVR       = schema.GroupVersionResource{Group: native.Group, Version: native.Version, Resource: "builds"}
	jobGVR         = schema.GroupVersionResource{Group: "batch", Version: "v1", Resource: "jobs"}
	podGVR         = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	commitPattern  = regexp.MustCompile(`^[a-f0-9]{40}$`)
	segmentPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	repoPattern    = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*$`)
	digestPattern  = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
)

type Spec struct {
	GitURL         string `json:"gitURL"`
	Commit         string `json:"commit"`
	Context        string `json:"context,omitempty"`
	Repository     string `json:"repository"`
	TimeoutSeconds int64  `json:"timeoutSeconds,omitempty"`
}

// Config is supplied by the cluster administrator, never by a Build author.
// Secret names are fixed per controller and mounted only by the Job.
type Config struct {
	Namespace, RunnerImage, BuildkitAddress, GitHost, RepositoryPrefix string
	TLSSecret, RegistrySecret                                          string
	PrivateGitURL, GitCredentialSecret                                 string
	Workers                                                            int
}

func (cfg Config) Validate() error {
	if len(validation.IsDNS1123Label(cfg.Namespace)) != 0 || cfg.Workers < 1 || cfg.Workers > 16 {
		return fmt.Errorf("valid build namespace and 1–16 workers are required")
	}
	if cfg.RunnerImage == "" || len(cfg.RunnerImage) > 512 || strings.ContainsAny(cfg.RunnerImage, " \t\r\n") || strings.Contains(cfg.RunnerImage, "://") {
		return fmt.Errorf("valid trusted runner image is required")
	}
	u, err := url.Parse(cfg.BuildkitAddress)
	if err != nil || u.Scheme != "tcp" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return fmt.Errorf("buildkit address must be tcp://host:port (mTLS required)")
	}
	host, port, err := net.SplitHostPort(u.Host)
	num, portErr := strconv.Atoi(port)
	if err != nil || host == "" || portErr != nil || num < 1 || num > 65535 ||
		(net.ParseIP(host) == nil && len(validation.IsDNS1123Subdomain(host)) != 0) {
		return fmt.Errorf("invalid buildkit host or port")
	}
	if len(validation.IsDNS1123Subdomain(cfg.GitHost)) != 0 {
		return fmt.Errorf("valid approved git host is required")
	}
	host, path, found := strings.Cut(cfg.RepositoryPrefix, "/")
	if !found || len(cfg.RepositoryPrefix) > 180 || !validRegistryHost(host) || !validRepoPath(path) {
		return fmt.Errorf("registry prefix must be a registry host and repository path")
	}
	if len(validation.IsDNS1123Subdomain(cfg.TLSSecret)) != 0 || (cfg.RegistrySecret != "" && len(validation.IsDNS1123Subdomain(cfg.RegistrySecret)) != 0) {
		return fmt.Errorf("valid buildkit mTLS secret and optional registry secret are required")
	}
	if (cfg.PrivateGitURL == "") != (cfg.GitCredentialSecret == "") {
		return fmt.Errorf("private Git requires both an exact approved URL and a credential Secret")
	}
	if cfg.PrivateGitURL != "" && (!validGitURL(cfg.PrivateGitURL, cfg.GitHost) ||
		len(validation.IsDNS1123Subdomain(cfg.GitCredentialSecret)) != 0 ||
		cfg.GitCredentialSecret == cfg.TLSSecret || cfg.GitCredentialSecret == cfg.RegistrySecret) {
		return fmt.Errorf("private Git requires a credential-free approved HTTPS URL and a separate credential Secret")
	}
	return nil
}

func validRegistryHost(host string) bool {
	if strings.Contains(host, ":") {
		h, p, err := net.SplitHostPort(host)
		n, parseErr := strconv.Atoi(p)
		return err == nil && parseErr == nil && n > 0 && n <= 65535 && len(validation.IsDNS1123Subdomain(h)) == 0
	}
	// A bare first component without a dot is interpreted as a Docker Hub
	// namespace, not a registry host.
	return (strings.Contains(host, ".") || host == "localhost") && len(validation.IsDNS1123Subdomain(host)) == 0
}

func validRepoPath(path string) bool {
	for _, segment := range strings.Split(path, "/") {
		if !repoPattern.MatchString(segment) {
			return false
		}
	}
	return true
}

func validRelativePath(path string) bool {
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." || !segmentPattern.MatchString(segment) {
			return false
		}
	}
	return true
}

func decodeSpec(obj *unstructured.Unstructured, gitHost string) (Spec, error) {
	var s Spec
	data, found, err := unstructured.NestedMap(obj.Object, "spec")
	if err != nil || !found || runtime.DefaultUnstructuredConverter.FromUnstructured(data, &s) != nil {
		return s, fmt.Errorf("invalid build spec")
	}
	if obj.GetUID() == "" || obj.GetNamespace() == "" {
		return s, fmt.Errorf("build must be persisted in a namespace")
	}
	return validateSpec(s, gitHost)
}

// validateSpec normalizes input identically for CI submitters and the operator.
func validGitURL(raw, gitHost string) bool {
	u, err := url.Parse(raw)
	return err == nil && len(raw) <= 512 && !strings.ContainsAny(raw, "?#%") && u.Scheme == "https" && u.Host == gitHost && u.User == nil &&
		u.Fragment == "" && u.RawQuery == "" && !u.ForceQuery && u.RawPath == "" &&
		strings.HasPrefix(raw, "https://"+gitHost+"/") && validRelativePath(strings.TrimPrefix(u.Path, "/"))
}

func validateSpec(s Spec, gitHost string) (Spec, error) {
	if !validGitURL(s.GitURL, gitHost) {
		return s, fmt.Errorf("git URL must be credential-free HTTPS on the approved host")
	}
	if !commitPattern.MatchString(s.Commit) {
		return s, fmt.Errorf("git commit must be a full lowercase 40-character SHA")
	}
	if s.Context == "" {
		s.Context = "."
	}
	if len(s.Context) > 256 || (s.Context != "." && !validRelativePath(s.Context)) {
		return s, fmt.Errorf("build context must be a safe repo-relative path")
	}
	if len(s.Repository) > 60 || !repoPattern.MatchString(s.Repository) {
		return s, fmt.Errorf("repository must be a lowercase repository name")
	}
	if s.TimeoutSeconds == 0 {
		s.TimeoutSeconds = 900
	}
	if s.TimeoutSeconds < 60 || s.TimeoutSeconds > 3600 {
		return s, fmt.Errorf("build timeout must be between 60 and 3600 seconds")
	}
	return s, nil
}

func identity(obj *unstructured.Unstructured) string {
	sum := sha256.Sum256([]byte(obj.GetUID()))
	return fmt.Sprintf("%x", sum[:16])
}

func jobName(obj *unstructured.Unstructured) string { return "native-build-" + identity(obj) }
func outputRepository(cfg Config, s Spec) string    { return cfg.RepositoryPrefix + "/" + s.Repository }

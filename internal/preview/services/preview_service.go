// Package services contains preview environment routing, cloning, reaping and webhook policy.
package services

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sutantodadang/luncur/internal/preview/repositories"
	"github.com/sutantodadang/luncur/internal/store"
	webhookservices "github.com/sutantodadang/luncur/internal/webhooks/services"
)

const (
	DefaultPreviewTTLDays = 7
	LastActiveLayout      = "2006-01-02 15:04:05"
	MaxSanitizedBranch    = 30
)

var (
	ErrUnauthorized      = webhookservices.ErrUnauthorized
	ErrSealerUnavailable = webhookservices.ErrSealerUnavailable
	ErrNoPreview         = errors.New("no such preview environment")
	ErrBaseNotFound      = errors.New("no such base environment")
	ErrBaseNotStanding   = errors.New("base environment must be a standing environment")
)

type Dependencies struct {
	Repository         repositories.Repository
	SealerAvailable    func() bool
	Seal               func([]byte) ([]byte, error)
	Open               func([]byte) ([]byte, error)
	KubeAvailable      func() bool
	DeleteNamespace    func(ctx context.Context, namespace string) error
	EnsureEnvNamespace func(ctx context.Context, env store.Environment) error
	DeployGitApp       func(ctx context.Context, p store.Project, env store.Environment, a store.App) error
	CreateAddon        func(ctx context.Context, p store.Project, env store.Environment, typ, name, version string, sizeGB int, appName string) (store.Addon, error)
	ExecAvailable      func() bool
	DumpAddon          func(ctx context.Context, ad store.Addon) ([]byte, error)
	RestoreAddon       func(ctx context.Context, ad store.Addon, dump []byte) error
	AppURL             func(p store.Project, env store.Environment, a store.App) string
	Now                func() time.Time
	MarkAudit          func(ctx context.Context, pattern string)
}

type Service interface {
	EnableProjectWebhook(ctx context.Context, p store.Project) (string, error)
	AuthenticateProjectWebhook(ctx context.Context, projectName string, headers http.Header, body []byte) (store.Project, error)
	RouteBranch(ctx context.Context, p store.Project, branch string, isDelete bool) error
	TeardownPreview(ctx context.Context, p store.Project, env store.Environment) error
	ReapPreviews(ctx context.Context)
	EnsurePreview(ctx context.Context, p store.Project, branch string) (store.Environment, error)
	EnsurePreviewFromBase(ctx context.Context, p store.Project, branch, baseOverride string) (store.Environment, error)
	CloneEnvAddons(ctx context.Context, base, target store.Environment) (int, []string)
	PreviewJSON(ctx context.Context, p store.Project, env store.Environment) map[string]any
	ListPreviews(ctx context.Context, p store.Project) ([]map[string]any, error)
	CreatePreview(ctx context.Context, p store.Project, branch, from string) (store.Environment, error)
	DeletePreview(ctx context.Context, p store.Project, name string) error
}

type PreviewService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *PreviewService {
	if deps.Now == nil {
		deps.Now = time.Now
	}
	return &PreviewService{deps: deps}
}

func SanitizeBranch(b string) string {
	b = strings.ToLower(b)
	var sb strings.Builder
	for _, r := range b {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('-')
		}
	}
	s := sb.String()
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	s = strings.Trim(s, "-")
	if len(s) > MaxSanitizedBranch {
		s = strings.Trim(s[:MaxSanitizedBranch], "-")
	}
	if s == "" {
		s = "branch"
	}
	return s
}

func (s *PreviewService) EnableProjectWebhook(ctx context.Context, p store.Project) (string, error) {
	if s.deps.SealerAvailable == nil || !s.deps.SealerAvailable() {
		return "", ErrSealerUnavailable
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	secretHex := hex.EncodeToString(raw)
	sealed, err := s.deps.Seal([]byte(secretHex))
	if err != nil {
		return "", err
	}
	if err := s.deps.Repository.SetProjectWebhookSecret(ctx, p.ID, sealed); err != nil {
		return "", err
	}
	return secretHex, nil
}

func (s *PreviewService) AuthenticateProjectWebhook(ctx context.Context, projectName string, headers http.Header, body []byte) (store.Project, error) {
	p, err := s.deps.Repository.GetProject(ctx, projectName)
	if err != nil {
		return store.Project{}, ErrUnauthorized
	}
	if p.WebhookSecret == nil || s.deps.SealerAvailable == nil || !s.deps.SealerAvailable() {
		return store.Project{}, ErrUnauthorized
	}
	plain, err := s.deps.Open(p.WebhookSecret)
	if err != nil {
		return store.Project{}, ErrUnauthorized
	}
	if !webhookservices.VerifyWebhook(headers, body, string(plain)) {
		return store.Project{}, ErrUnauthorized
	}
	return p, nil
}

func (s *PreviewService) RouteBranch(ctx context.Context, p store.Project, branch string, isDelete bool) error {
	envs, err := s.deps.Repository.ListEnvironments(ctx, p.ID)
	if err != nil {
		return fmt.Errorf("list environments: %w", err)
	}
	for _, env := range envs {
		if env.Kind == "standing" && env.BaseBranch != "" && env.BaseBranch == branch {
			return s.deployEnvGitApps(ctx, p, env)
		}
	}
	if isDelete {
		for _, env := range envs {
			if env.Kind == "preview" && env.SourceBranch == branch {
				return s.TeardownPreview(ctx, p, env)
			}
		}
		return nil
	}
	env, err := s.EnsurePreview(ctx, p, branch)
	if err != nil {
		return fmt.Errorf("ensure preview: %w", err)
	}
	return s.deployEnvGitApps(ctx, p, env)
}

func (s *PreviewService) deployEnvGitApps(ctx context.Context, p store.Project, env store.Environment) error {
	apps, err := s.deps.Repository.ListAppsInEnv(ctx, env.ID)
	if err != nil {
		return fmt.Errorf("list apps: %w", err)
	}
	for _, a := range apps {
		if a.SourceType != "git" || a.Ejected {
			continue
		}
		if err := s.deps.DeployGitApp(ctx, p, env, a); err != nil {
			log.Printf("route branch: deploy %s/%s: %v", env.Name, a.Name, err)
		}
	}
	if err := s.deps.Repository.TouchEnvironment(ctx, env.ID); err != nil {
		log.Printf("route branch: touch environment %s: %v", env.Name, err)
	}
	return nil
}

func (s *PreviewService) TeardownPreview(ctx context.Context, p store.Project, env store.Environment) error {
	if env.Kind != "preview" {
		return fmt.Errorf("teardown preview: environment %q is kind %q, not preview - refusing", env.Name, env.Kind)
	}
	if s.deps.KubeAvailable != nil && s.deps.KubeAvailable() {
		if err := s.deps.DeleteNamespace(ctx, env.Namespace); err != nil {
			log.Printf("teardown preview %s/%s: delete namespace %s: %v", p.Name, env.Name, env.Namespace, err)
		}
	}
	addons, err := s.deps.Repository.AddonsForEnv(ctx, env.ID)
	if err != nil {
		return fmt.Errorf("list addons: %w", err)
	}
	for _, ad := range addons {
		if err := s.deps.Repository.DeleteAddon(ctx, ad.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("delete addon %s: %w", ad.Name, err)
		}
	}
	apps, err := s.deps.Repository.ListAppsInEnv(ctx, env.ID)
	if err != nil {
		return fmt.Errorf("list apps: %w", err)
	}
	for _, a := range apps {
		if err := s.deps.Repository.DeleteApp(ctx, a.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("delete app %s: %w", a.Name, err)
		}
	}
	return s.deps.Repository.DeleteEnvironment(ctx, env.ID)
}

func (s *PreviewService) PreviewTTLDays(ctx context.Context) int {
	v, err := s.deps.Repository.GetSetting(ctx, "preview_ttl_days")
	if err != nil {
		return DefaultPreviewTTLDays
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return DefaultPreviewTTLDays
	}
	return n
}

func (s *PreviewService) ReapPreviews(ctx context.Context) {
	ttl := time.Duration(s.PreviewTTLDays(ctx)) * 24 * time.Hour
	projects, err := s.deps.Repository.ListProjects(ctx)
	if err != nil {
		log.Printf("reap previews: list projects: %v", err)
		return
	}
	for _, p := range projects {
		envs, err := s.deps.Repository.ListEnvironments(ctx, p.ID)
		if err != nil {
			log.Printf("reap previews: list environments for %s: %v", p.Name, err)
			continue
		}
		for _, env := range envs {
			if env.Kind != "preview" {
				continue
			}
			last, err := time.Parse(LastActiveLayout, env.LastActiveAt)
			if err != nil {
				log.Printf("reap previews: parse last_active_at for %s/%s: %v", p.Name, env.Name, err)
				continue
			}
			if s.deps.Now().UTC().Sub(last) < ttl {
				continue
			}
			if err := s.TeardownPreview(ctx, p, env); err != nil {
				log.Printf("reap previews: teardown %s/%s: %v", p.Name, env.Name, err)
			}
		}
	}
}

func (s *PreviewService) EnsurePreview(ctx context.Context, p store.Project, branch string) (store.Environment, error) {
	return s.EnsurePreviewFromBase(ctx, p, branch, "")
}

func (s *PreviewService) EnsurePreviewFromBase(ctx context.Context, p store.Project, branch, baseOverride string) (store.Environment, error) {
	name := SanitizeBranch(branch)
	if existing, err := s.deps.Repository.GetEnvironment(ctx, p.ID, name); err == nil {
		if existing.Kind != "preview" {
			return store.Environment{}, fmt.Errorf("branch %q maps to environment name %q, which is a standing environment; rename the branch for a preview", branch, name)
		}
		return existing, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.Environment{}, fmt.Errorf("get environment: %w", err)
	}
	baseName := baseOverride
	if baseName == "" {
		baseName = p.PreviewBaseEnv
	}
	if baseName == "" {
		baseName = "develop"
	}
	base, err := s.deps.Repository.GetEnvironment(ctx, p.ID, baseName)
	if err != nil {
		return store.Environment{}, fmt.Errorf("get base environment %q: %w", baseName, err)
	}
	env, err := s.deps.Repository.CreateEnvironment(ctx, p.ID, name, "preview", "")
	if err != nil {
		return store.Environment{}, fmt.Errorf("create preview environment: %w", err)
	}
	if err := s.deps.Repository.SetEnvironmentSourceBranch(ctx, env.ID, branch); err != nil {
		return store.Environment{}, fmt.Errorf("set source branch: %w", err)
	}
	env.SourceBranch = branch
	if s.deps.KubeAvailable != nil && s.deps.KubeAvailable() && s.deps.EnsureEnvNamespace != nil {
		if err := s.deps.EnsureEnvNamespace(ctx, env); err != nil {
			return store.Environment{}, fmt.Errorf("ensure namespace: %w", err)
		}
	}
	baseApps, err := s.deps.Repository.ListAppsInEnv(ctx, base.ID)
	if err != nil {
		return store.Environment{}, fmt.Errorf("list base apps: %w", err)
	}
	for _, a := range baseApps {
		if err := s.clonePreviewApp(ctx, env, a, branch); err != nil {
			log.Printf("ensure preview: clone app %s: %v", a.Name, err)
		}
	}
	if _, warnings := s.CloneEnvAddons(ctx, base, env); len(warnings) > 0 {
		log.Printf("ensure preview: addon clone warnings: %v", warnings)
	}
	return env, nil
}

func (s *PreviewService) clonePreviewApp(ctx context.Context, env store.Environment, base store.App, branch string) error {
	a, err := s.deps.Repository.CreateAppInEnv(ctx, env.ID, base.Name, base.Port, base.Kind, base.Schedule)
	if err != nil {
		return fmt.Errorf("create app: %w", err)
	}
	replicas := base.Replicas
	if replicas > 1 {
		replicas = 1
	}
	if err := s.deps.Repository.SetReplicas(ctx, a.ID, replicas); err != nil {
		return fmt.Errorf("set replicas: %w", err)
	}
	if base.CPUMilli > 0 || base.MemoryMB > 0 {
		if err := s.deps.Repository.SetResources(ctx, a.ID, base.CPUMilli, base.MemoryMB); err != nil {
			return fmt.Errorf("set resources: %w", err)
		}
	}
	if base.HealthPath != "" {
		if err := s.deps.Repository.SetHealthPath(ctx, a.ID, base.HealthPath); err != nil {
			return fmt.Errorf("set health path: %w", err)
		}
	}
	if err := s.deps.Repository.CopyAppPolicy(ctx, base.ID, a.ID); err != nil {
		return fmt.Errorf("copy rollout policy: %w", err)
	}
	if base.Internal {
		if err := s.deps.Repository.SetInternal(ctx, a.ID, true); err != nil {
			return fmt.Errorf("set internal: %w", err)
		}
	}
	if base.GPUCount > 0 {
		if err := s.deps.Repository.SetGPU(ctx, a.ID, base.GPUCount); err != nil {
			return fmt.Errorf("set gpu: %w", err)
		}
	}
	if base.InjectS3 {
		if err := s.deps.Repository.SetInjectS3(ctx, a.ID, true); err != nil {
			return fmt.Errorf("set inject s3: %w", err)
		}
	}
	if base.SourceType == "git" {
		if err := s.deps.Repository.SetAppGitSource(ctx, a.ID, base.GitURL, branch); err != nil {
			return fmt.Errorf("set git source: %w", err)
		}
	}
	if err := s.clonePreviewEnvVars(ctx, base.ID, a.ID); err != nil {
		return fmt.Errorf("clone env vars: %w", err)
	}
	return nil
}

func (s *PreviewService) clonePreviewEnvVars(ctx context.Context, baseAppID, previewAppID int64) error {
	vars, err := s.deps.Repository.ListEnv(ctx, baseAppID)
	if err != nil {
		return err
	}
	for k, v := range vars {
		if err := s.deps.Repository.SetEnv(ctx, previewAppID, k, v); err != nil {
			return err
		}
	}
	return nil
}

func (s *PreviewService) CloneEnvAddons(ctx context.Context, base, target store.Environment) (int, []string) {
	addons, err := s.deps.Repository.AddonsForEnv(ctx, base.ID)
	if err != nil {
		return 0, []string{fmt.Sprintf("list base addons: %v", err)}
	}
	if len(addons) == 0 {
		return 0, nil
	}
	if s.deps.KubeAvailable == nil || !s.deps.KubeAvailable() {
		return 0, []string{"kubernetes unavailable, addons not cloned"}
	}
	p, err := s.deps.Repository.GetProjectByID(ctx, base.ProjectID)
	if err != nil {
		return 0, []string{fmt.Sprintf("get project: %v", err)}
	}
	existing, err := s.deps.Repository.AddonsForEnv(ctx, target.ID)
	if err != nil {
		return 0, []string{fmt.Sprintf("list target addons: %v", err)}
	}
	have := map[string]bool{}
	for _, a := range existing {
		have[a.Type] = true
	}
	cloned := 0
	var warnings []string
	for _, ad := range addons {
		if have[ad.Type] {
			continue
		}
		newAddon, err := s.deps.CreateAddon(ctx, p, target, ad.Type, "", ad.Version, ad.SizeGB, "")
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("create %s addon %s: %v", ad.Type, ad.Name, err))
			continue
		}
		cloned++
		switch ad.Type {
		case "postgres", "redis":
			if s.deps.ExecAvailable == nil || !s.deps.ExecAvailable() {
				warnings = append(warnings, fmt.Sprintf("addon %s: exec unavailable, addon created empty", ad.Name))
				continue
			}
			dump, err := s.deps.DumpAddon(ctx, ad)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("dump addon %s: %v", ad.Name, err))
				continue
			}
			if err := s.deps.RestoreAddon(ctx, newAddon, dump); err != nil {
				warnings = append(warnings, fmt.Sprintf("restore addon %s data into %s: %v", ad.Name, newAddon.Name, err))
			}
		default:
			warnings = append(warnings, fmt.Sprintf("addon %s (%s): created empty, no data clone supported", ad.Name, ad.Type))
		}
		warnings = append(warnings, s.clonePreviewAddonAttachments(ctx, target, ad, newAddon)...)
	}
	return cloned, warnings
}

func (s *PreviewService) clonePreviewAddonAttachments(ctx context.Context, preview store.Environment, base, newAddon store.Addon) []string {
	baseApps, err := s.deps.Repository.AppsForAddon(ctx, base.ID)
	if err != nil {
		return []string{fmt.Sprintf("list apps attached to %s: %v", base.Name, err)}
	}
	var warnings []string
	for _, ba := range baseApps {
		previewApp, err := s.deps.Repository.GetAppInEnv(ctx, preview.ID, ba.Name)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				continue
			}
			warnings = append(warnings, fmt.Sprintf("look up preview app %s: %v", ba.Name, err))
			continue
		}
		if err := s.deps.Repository.AttachAddon(ctx, newAddon.ID, previewApp.ID); err != nil {
			warnings = append(warnings, fmt.Sprintf("attach %s to %s: %v", newAddon.Name, ba.Name, err))
		}
	}
	return warnings
}

func internalURLFor(app, namespace string) string {
	return "http://" + app + "." + namespace + ".svc.cluster.local"
}

func (s *PreviewService) PreviewJSON(ctx context.Context, p store.Project, env store.Environment) map[string]any {
	apps, _ := s.deps.Repository.ListAppsInEnv(ctx, env.ID)
	appsOut := make([]map[string]any, 0, len(apps))
	for _, a := range apps {
		u := s.deps.AppURL(p, env, a)
		if a.Internal {
			u = internalURLFor(a.Name, env.Namespace)
		}
		appsOut = append(appsOut, map[string]any{"name": a.Name, "url": u})
	}
	return map[string]any{
		"name": env.Name, "source_branch": env.SourceBranch,
		"last_active_at": env.LastActiveAt, "apps": appsOut,
	}
}

func (s *PreviewService) ListPreviews(ctx context.Context, p store.Project) ([]map[string]any, error) {
	envs, err := s.deps.Repository.ListEnvironments(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(envs))
	for _, e := range envs {
		if e.Kind == "preview" {
			out = append(out, s.PreviewJSON(ctx, p, e))
		}
	}
	return out, nil
}

func (s *PreviewService) CreatePreview(ctx context.Context, p store.Project, branch, from string) (store.Environment, error) {
	if from != "" {
		base, err := s.deps.Repository.GetEnvironment(ctx, p.ID, from)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return store.Environment{}, ErrBaseNotFound
			}
			return store.Environment{}, err
		}
		if base.Kind != "standing" {
			return store.Environment{}, ErrBaseNotStanding
		}
	}
	return s.EnsurePreviewFromBase(ctx, p, branch, from)
}

func (s *PreviewService) DeletePreview(ctx context.Context, p store.Project, name string) error {
	env, err := s.deps.Repository.GetEnvironment(ctx, p.ID, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return ErrNoPreview
		}
		return err
	}
	if env.Kind != "preview" {
		return ErrNoPreview
	}
	return s.TeardownPreview(ctx, p, env)
}

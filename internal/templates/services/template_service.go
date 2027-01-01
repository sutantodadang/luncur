// Package services contains one-click template install orchestration.
package services

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"time"

	"github.com/sutantodadang/luncur/internal/addon"
	"github.com/sutantodadang/luncur/internal/templates"
	"github.com/sutantodadang/luncur/internal/templates/repositories"
)

var (
	ErrSealerUnavailable = errors.New("sealer is not configured")
	ErrAppExists         = repositories.ErrAppExists
)

type Step struct {
	Step   string `json:"step"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

type Result struct {
	App      string `json:"app"`
	Template string `json:"template"`
	Steps    []Step `json:"steps"`
	DeployID string `json:"deployment_id,omitempty"`
	Seq      int64  `json:"seq,omitempty"`
	URL      string `json:"url,omitempty"`
	Error    string `json:"error,omitempty"`
}

type Dependencies struct {
	Repository       repositories.TemplateRepository
	SealerAvailable  func() bool
	CreateAddon      func(ctx context.Context, p repositories.Project, env repositories.Environment, typ, name string, sizeGB int, appName string) (repositories.Addon, error)
	SetEnvBulk       func(ctx context.Context, p repositories.Project, env repositories.Environment, a repositories.App, vars map[string]string) error
	AppURL           func(a repositories.App, env, defaultEnv string) string
	HostFor          func(app, env, defaultEnv string) string
	StatefulSetReady func(ctx context.Context, namespace, name string) (bool, error)
	BuildLogf        func(d repositories.Deployment, format string, args ...any)
	ApplyImageDeploy func(ctx context.Context, p repositories.Project, env repositories.Environment, a repositories.App, d repositories.Deployment, image string) error
	ParseCPU         func(string) (int64, error)
	ParseMemory      func(string) (int64, error)
	AddonWait        func() time.Duration
	AddonPoll        func() time.Duration
}

type TemplateService interface {
	List() []templates.Template
	Install(ctx context.Context, p repositories.Project, env repositories.Environment, u repositories.User, tpl templates.Template, appName string, extra map[string]string) (Result, error)
}

type InstallService struct {
	deps Dependencies
}

func NewService(deps Dependencies) *InstallService {
	if deps.AddonWait == nil {
		deps.AddonWait = func() time.Duration { return 5 * time.Minute }
	}
	if deps.AddonPoll == nil {
		deps.AddonPoll = func() time.Duration { return 3 * time.Second }
	}
	return &InstallService{deps: deps}
}

func (s *InstallService) List() []templates.Template {
	return templates.All()
}

func (s *InstallService) Install(ctx context.Context, p repositories.Project, env repositories.Environment, u repositories.User, tpl templates.Template, appName string, extra map[string]string) (Result, error) {
	if appName == "" {
		appName = tpl.Name
	}
	res := Result{App: appName, Template: tpl.Name}
	step := func(name string, err error, detail string) error {
		st := Step{Step: name, OK: err == nil, Detail: detail}
		if err != nil {
			st.Detail = err.Error()
			res.Error = name + ": " + err.Error()
		}
		res.Steps = append(res.Steps, st)
		return err
	}
	if s.deps.SealerAvailable == nil || !s.deps.SealerAvailable() {
		return res, step("check", ErrSealerUnavailable, "")
	}
	if exists, _ := s.deps.Repository.AppExists(ctx, env.ID, appName); exists {
		return res, step("create app", ErrAppExists, "")
	}

	a, err := s.deps.Repository.CreateApp(ctx, env.ID, appName, tpl.App.Port)
	if step("create app", err, fmt.Sprintf("%s (web, port %d)", appName, tpl.App.Port)) != nil {
		return res, err
	}
	if tpl.App.HealthPath != "" {
		if err := s.deps.Repository.SetHealthPath(ctx, a.ID, tpl.App.HealthPath); step("health check", err, tpl.App.HealthPath) != nil {
			return res, err
		}
	}
	if tpl.App.CPU != "" || tpl.App.Memory != "" {
		cpu, err := s.deps.ParseCPU(tpl.App.CPU)
		if err == nil {
			var mem int64
			if mem, err = s.deps.ParseMemory(tpl.App.Memory); err == nil {
				err = s.deps.Repository.SetResources(ctx, a.ID, cpu, mem)
			}
		}
		if step("resources", err, fmt.Sprintf("cpu %s memory %s", orDash(tpl.App.CPU), orDash(tpl.App.Memory))) != nil {
			return res, err
		}
	}
	for _, v := range tpl.Volumes {
		err := s.deps.Repository.AddVolume(ctx, a.ID, v.Name, v.Path, v.SizeGB)
		if step("volume "+v.Name, err, fmt.Sprintf("%s (%dGi)", v.Path, v.SizeGB)) != nil {
			return res, err
		}
	}

	conns := map[string]templates.Conn{}
	var addonNames []string
	for _, ta := range tpl.Addons {
		name := appName + "-" + ta.Key
		ad, err := s.deps.CreateAddon(ctx, p, env, ta.Type, name, 2, appName)
		if step("addon "+name, err, ta.Type+", attached to "+appName) != nil {
			return res, err
		}
		conns[ta.Key] = templates.Conn{
			Host: addon.ServiceName(ad.Name) + "." + env.Namespace, Port: addonPort(ad.Type),
			User: ad.Creds.User, Password: ad.Creds.Password, Database: ad.Creds.DB, URL: ad.Creds.URL,
		}
		addonNames = append(addonNames, ad.Name)
	}

	res.URL = s.deps.AppURL(a, env.Name, p.DefaultEnv)
	vars, err := tpl.Resolve(res.URL, s.deps.HostFor(a.Name, env.Name, p.DefaultEnv), conns, extra)
	if err == nil && len(vars) > 0 {
		err = s.deps.SetEnvBulk(ctx, p, env, a, vars)
	}
	if step("env", err, fmt.Sprintf("%d variable(s)", len(vars))) != nil {
		return res, err
	}

	d, err := s.deps.Repository.CreateDeployment(ctx, a.ID, tpl.App.Image, u.ID)
	if step("deploy", err, tpl.App.Image+" (after addons are ready)") != nil {
		return res, err
	}
	res.DeployID, res.Seq = d.ID, d.Seq
	go s.deployWhenReady(p, env, a, d, tpl.App.Image, addonNames)
	return res, nil
}

func (s *InstallService) deployWhenReady(p repositories.Project, env repositories.Environment, a repositories.App, d repositories.Deployment, image string, addons []string) {
	wait, poll := s.deps.AddonWait(), s.deps.AddonPoll()
	ctx, cancel := context.WithTimeout(context.Background(), wait+10*time.Minute)
	defer cancel()
	deadline := time.Now().Add(wait)
	for _, name := range addons {
		for {
			ready, err := s.deps.StatefulSetReady(ctx, env.Namespace, addon.ServiceName(name))
			if err == nil && ready {
				break
			}
			if time.Now().After(deadline) {
				s.deps.BuildLogf(d, "addon %s not ready after %s - deploying anyway", name, wait)
				break
			}
			time.Sleep(poll)
		}
	}
	if err := s.deps.ApplyImageDeploy(ctx, p, env, a, d, image); err != nil {
		log.Printf("template deploy %s/%s: %v", p.Name, a.Name, err)
	}
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func addonPort(typ string) string {
	switch typ {
	case "postgres":
		return "5432"
	case "redis":
		return "6379"
	case "minio":
		return strconv.Itoa(int(addon.MinIOPort))
	}
	return ""
}

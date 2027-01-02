// Package server implements luncur's REST API.
package server

import (
	"context"
	"crypto/rand"
	"embed"
	"fmt"
	"html/template"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	accountrepositories "github.com/sutantodadang/luncur/internal/account/repositories"
	accountrouters "github.com/sutantodadang/luncur/internal/account/routers"
	accountservices "github.com/sutantodadang/luncur/internal/account/services"
	"github.com/sutantodadang/luncur/internal/acme"
	addonrestorerepositories "github.com/sutantodadang/luncur/internal/addonrestore/repositories"
	addonrestorerouters "github.com/sutantodadang/luncur/internal/addonrestore/routers"
	addonrestoreservices "github.com/sutantodadang/luncur/internal/addonrestore/services"
	"github.com/sutantodadang/luncur/internal/ai"
	appmetricsrepositories "github.com/sutantodadang/luncur/internal/appmetrics/repositories"
	appmetricsrouters "github.com/sutantodadang/luncur/internal/appmetrics/routers"
	appmetricsservices "github.com/sutantodadang/luncur/internal/appmetrics/services"
	auditrepositories "github.com/sutantodadang/luncur/internal/audit/repositories"
	auditrouters "github.com/sutantodadang/luncur/internal/audit/routers"
	auditservices "github.com/sutantodadang/luncur/internal/audit/services"
	authservices "github.com/sutantodadang/luncur/internal/auth/services"
	backuprepositories "github.com/sutantodadang/luncur/internal/backup/repositories"
	backuprouters "github.com/sutantodadang/luncur/internal/backup/routers"
	backupservices "github.com/sutantodadang/luncur/internal/backup/services"
	backupscheduleservices "github.com/sutantodadang/luncur/internal/backupschedule/services"
	"github.com/sutantodadang/luncur/internal/build"
	cronrepositories "github.com/sutantodadang/luncur/internal/cron/repositories"
	cronrouters "github.com/sutantodadang/luncur/internal/cron/routers"
	cronservices "github.com/sutantodadang/luncur/internal/cron/services"
	"github.com/sutantodadang/luncur/internal/dns"
	dnsproviderservices "github.com/sutantodadang/luncur/internal/dnsprovider/services"
	doctorrepositories "github.com/sutantodadang/luncur/internal/doctor/repositories"
	doctorrouters "github.com/sutantodadang/luncur/internal/doctor/routers"
	doctorservices "github.com/sutantodadang/luncur/internal/doctor/services"
	domainsrouters "github.com/sutantodadang/luncur/internal/domains/routers"
	domainservices "github.com/sutantodadang/luncur/internal/domains/services"
	envcopyrouters "github.com/sutantodadang/luncur/internal/envcopy/routers"
	envcopyservices "github.com/sutantodadang/luncur/internal/envcopy/services"
	forwardrouters "github.com/sutantodadang/luncur/internal/forward/routers"
	forwardservices "github.com/sutantodadang/luncur/internal/forward/services"
	gatewayservices "github.com/sutantodadang/luncur/internal/gateway/services"
	gittokenrepositories "github.com/sutantodadang/luncur/internal/gittoken/repositories"
	gittokenrouters "github.com/sutantodadang/luncur/internal/gittoken/routers"
	gittokenservices "github.com/sutantodadang/luncur/internal/gittoken/services"
	gpuquotarepositories "github.com/sutantodadang/luncur/internal/gpuquota/repositories"
	gpuquotarouters "github.com/sutantodadang/luncur/internal/gpuquota/routers"
	gpuquotaservices "github.com/sutantodadang/luncur/internal/gpuquota/services"
	hardeningservices "github.com/sutantodadang/luncur/internal/hardening/services"
	healthrepositories "github.com/sutantodadang/luncur/internal/health/repositories"
	healthrouters "github.com/sutantodadang/luncur/internal/health/routers"
	healthservices "github.com/sutantodadang/luncur/internal/health/services"
	invitesrepositories "github.com/sutantodadang/luncur/internal/invites/repositories"
	invitesrouters "github.com/sutantodadang/luncur/internal/invites/routers"
	invitesservices "github.com/sutantodadang/luncur/internal/invites/services"
	"github.com/sutantodadang/luncur/internal/kube"
	logsrouters "github.com/sutantodadang/luncur/internal/logs/routers"
	logsservices "github.com/sutantodadang/luncur/internal/logs/services"
	"github.com/sutantodadang/luncur/internal/mail"
	mailerservices "github.com/sutantodadang/luncur/internal/mailer/services"
	mlflowproxyservices "github.com/sutantodadang/luncur/internal/mlflowproxy/services"
	netpolservices "github.com/sutantodadang/luncur/internal/netpolicy/services"
	notificationsrepositories "github.com/sutantodadang/luncur/internal/notifications/repositories"
	notificationservices "github.com/sutantodadang/luncur/internal/notifications/services"
	panelservices "github.com/sutantodadang/luncur/internal/panel/services"
	podgcservices "github.com/sutantodadang/luncur/internal/podgc/services"
	podsrepositories "github.com/sutantodadang/luncur/internal/pods/repositories"
	podsrouters "github.com/sutantodadang/luncur/internal/pods/routers"
	podsservices "github.com/sutantodadang/luncur/internal/pods/services"
	previewrouters "github.com/sutantodadang/luncur/internal/preview/routers"
	previewservices "github.com/sutantodadang/luncur/internal/preview/services"
	redeployrouters "github.com/sutantodadang/luncur/internal/redeploy/routers"
	redeployservices "github.com/sutantodadang/luncur/internal/redeploy/services"
	rollbackrepositories "github.com/sutantodadang/luncur/internal/rollback/repositories"
	rollbackrouters "github.com/sutantodadang/luncur/internal/rollback/routers"
	rollbackservices "github.com/sutantodadang/luncur/internal/rollback/services"
	"github.com/sutantodadang/luncur/internal/secret"
	selfupdaterepositories "github.com/sutantodadang/luncur/internal/selfupdate/repositories"
	selfupdaterouters "github.com/sutantodadang/luncur/internal/selfupdate/routers"
	selfupdateservices "github.com/sutantodadang/luncur/internal/selfupdate/services"
	"github.com/sutantodadang/luncur/internal/settings/repositories"
	"github.com/sutantodadang/luncur/internal/settings/services"
	sshkeysrepositories "github.com/sutantodadang/luncur/internal/sshkeys/repositories"
	sshkeysrouters "github.com/sutantodadang/luncur/internal/sshkeys/routers"
	sshkeysservices "github.com/sutantodadang/luncur/internal/sshkeys/services"
	staticuiservices "github.com/sutantodadang/luncur/internal/staticui/services"
	statuspagesrepositories "github.com/sutantodadang/luncur/internal/statuspages/repositories"
	statuspagesrouters "github.com/sutantodadang/luncur/internal/statuspages/routers"
	statuspagesservices "github.com/sutantodadang/luncur/internal/statuspages/services"
	"github.com/sutantodadang/luncur/internal/store"
	templaterepositories "github.com/sutantodadang/luncur/internal/templates/repositories"
	templaterouters "github.com/sutantodadang/luncur/internal/templates/routers"
	templateservices "github.com/sutantodadang/luncur/internal/templates/services"
	tokensrepositories "github.com/sutantodadang/luncur/internal/tokens/repositories"
	tokensrouters "github.com/sutantodadang/luncur/internal/tokens/routers"
	tokensservices "github.com/sutantodadang/luncur/internal/tokens/services"
	uiliveservices "github.com/sutantodadang/luncur/internal/uilive/services"
	uptimerepositories "github.com/sutantodadang/luncur/internal/uptime/repositories"
	uptimerouters "github.com/sutantodadang/luncur/internal/uptime/routers"
	uptimeservices "github.com/sutantodadang/luncur/internal/uptime/services"
	usersrouters "github.com/sutantodadang/luncur/internal/users/routers"
	usersservices "github.com/sutantodadang/luncur/internal/users/services"
	webhookrepositories "github.com/sutantodadang/luncur/internal/webhooks/repositories"
	webhookrouters "github.com/sutantodadang/luncur/internal/webhooks/routers"
	webhookservices "github.com/sutantodadang/luncur/internal/webhooks/services"
)

//go:embed templates/*.html
var templateFS embed.FS

// Deps bundles server dependencies. Sealer and Kube may be nil (e.g. in
// tests, or when kube is unavailable at boot); handlers that need them must
// check via requireKube. DataDir enables source-build deploys: when set, a
// build.Source is constructed and multipart tarball uploads are accepted.
type Deps struct {
	Store      *store.Store
	Sealer     *secret.Sealer
	Kube       *kube.Client
	ExternalIP string

	DataDir         string
	BuilderImage    string
	RegistryHost    string
	SystemNamespace string
	DataPVC         string
	ACMEDirectory   string // override ACME directory URL ("" = setting/Let's Encrypt)
	SecretKeyPath   string // sealer key file, included in backups when set
	Version         string // server build version, reported by doctor
	NodeTokenPath   string // K3s node token ("" = up.NodeTokenPath); tests override
	VastBaseURL     string // vast.ai API base ("" = production); tests override

	// AuditRepository optionally replaces the default SQLite audit store
	// (e.g. with an external PostgreSQL/HTTP provider).
	AuditRepository auditrepositories.AuditRepository
	// AuditExporter optionally forwards audit records to an external
	// backend asynchronously after local persistence.
	AuditExporter auditservices.AuditExporter
}

type server struct {
	st             *store.Store
	sealer         *secret.Sealer
	kube           *kube.Client
	externalIP     string
	settingSecrets services.SettingSecretReader
	audit          auditservices.AuditService
	sshkeys        sshkeysservices.SSHKeyService
	tokens         tokensservices.TokenService
	auth           authservices.Service
	doctor         doctorservices.DoctorService
	backup         backupservices.BackupService
	backupSchedule backupscheduleservices.Service
	invites        invitesservices.InviteService
	statusPages    statuspagesservices.StatusPageService
	appMetrics     appmetricsservices.MetricsService
	account        accountservices.AccountService
	update         selfupdateservices.UpdateService
	pods           podsservices.PodService
	health         healthservices.HealthService
	gitTokens      gittokenservices.Service
	cron           cronservices.CronService
	notifications  notificationservices.Service
	templates      templateservices.TemplateService
	webhooks       webhookservices.Service
	redeploys      redeployservices.Service
	rollbacks      rollbackservices.Service
	uptime         uptimeservices.Service
	addonRestore   addonrestoreservices.Service
	gateway        gatewayservices.Service
	hardeningSvc   hardeningservices.Service
	logs           logsservices.Service
	users          usersservices.Service
	envCopy        envcopyservices.Service
	preview        previewservices.Service
	forward        forwardservices.Service
	mlflowProxy    mlflowproxyservices.Service
	staticUI       staticuiservices.Service
	uiLive         uiliveservices.Service
	gpuQuota       gpuquotaservices.Service
	domains        domainservices.Service
	netpolicy      netpolservices.Service
	panel          panelservices.Service
	podgc          podgcservices.Service

	src             *build.Source
	builderImage    string
	registryHost    string
	systemNamespace string
	dataPVC         string
	dataDir         string
	secretKeyPath   string
	version         string
	nodeTokenPath   string
	vastBaseURL     string

	// httpClient is used by the deploy/cert notifier (notify.go); tests may
	// swap it to point at an httptest.Server or a short-timeout client.
	httpClient *http.Client

	// execer runs commands in pods (addon dumps); s.kube in production,
	// a fake in tests. nowFn is injectable for deterministic archive names.
	execer kube.PodExecer
	nowFn  func() time.Time

	// mailer builds the invite Mailer from settings; tests override it.
	mailer    func() (mail.Mailer, error)
	mailerSvc mailerservices.Service

	// dnsProvider builds the DNS-01 provider from settings; tests override.
	dnsProvider    func() (dns.Provider, error)
	dnsProviderSvc dnsproviderservices.Service

	// sweepMLflowURLFn resolves an app's attached mlflow addon to its
	// in-cluster tracking URL ("" when none); defaults to sweepMLflowURL.
	// Tests override it to point at an httptest.Server instead of a real
	// cluster-internal DNS name, mirroring mailer/dnsProvider above.
	sweepMLflowURLFn func(store.App, string) string

	certs *certManager

	nativeMu              sync.Mutex
	nativeCtx             context.Context
	nativeControllers     map[string]bool
	nativeSupervisors     map[string]*nativeSupervisorState
	nativeMigrateAttempts map[string]time.Time

	// sweepMu serializes the sweep loop's tick/reconcile with stopSweep, and
	// pipelineMu every pipeline tick (loop, cron, manual/webhook trigger)
	// with stopPipelineRun: each tick acts on a store snapshot it read
	// earlier, so an unserialized stop or second tick could launch the same
	// pending trial/step twice, or launch one under a run already stopped.
	sweepMu    sync.Mutex
	pipelineMu sync.Mutex

	// AI assistant state (ai.go). aiProviderFn is a test seam that replaces
	// the settings-configured provider; aiAPIHandler is the in-process API
	// stack tool calls are dispatched through.
	aiProviderFn func() (ai.Provider, error)
	aiAPIOnce    sync.Once
	aiAPIHandler http.Handler
	aiConvs      aiConversations

	// hardening caches cluster facts for render's hardening knobs.
	hardening hardeningState

	// drains tracks node drains (nodes.go).
	drains drainTracker

	// canaryProbeFn replaces canary.go's HTTP probe in tests.
	canaryProbeFn func(url string) bool

	// Uptime / status pages (uptime.go, statuspage.go). uptimeProbeFn
	// replaces the HTTP probe in tests.
	uptimeProbeFn func(url string) uptimeResult
	statusLimiter *rateLimiter

	// usage folds monitor samples into hourly aggregates (insights.go).
	usage usageAccumulator

	// lastRegistryGC tracks the last completed weekly registry GC sweep,
	// in memory only — StartRegistryGC uses it to decide when to run again.
	lastRegistryGC time.Time

	// sweepMLflowDown tracks, per sweep id, whether its mlflow addon has
	// already been found unreachable this sweep's lifetime — once set, the
	// loop stops retrying mlflow and reads log-line metrics instead.
	// In-memory, loop-local state for startSweepLoop.
	sweepMLflowDown map[string]bool

	tmpl *template.Template

	// mon collects live app/node CPU/memory samples in memory; see monitor.go.
	mon *monitor

	// loginLimiter guards login endpoints against brute-force attempts;
	// see ratelimit.go.
	loginLimiter *rateLimiter

	// fwdKey signs port-forward handoff tokens and luncur_fwd cookies
	// (fwdtoken.go). Random per boot: a restart only forces re-opening.
	fwdKey []byte

	// fwdDial opens the tunnel's in-cluster TCP connection; tests point it
	// at a local listener.
	fwdDial func(ctx context.Context, network, addr string) (net.Conn, error)

	// fwdProxyTargetFn resolves a forward-host app to its in-cluster proxy
	// target (fwdproxy.go); defaults to fwdProxyTarget. Tests override it to
	// point at an httptest.Server instead of cluster-internal DNS, mirroring
	// sweepMLflowURLFn above.
	fwdProxyTargetFn func(store.Project, store.App) *url.URL
}

// newServer wires all server fields (including build config defaults) but
// does not build the route table — call handler() for that. Kept separate
// so tests can obtain a *server and call unexported methods (e.g. runBuild)
// directly.
func newServer(d Deps) *server {
	externalIP := d.ExternalIP
	if externalIP == "" {
		externalIP = "127.0.0.1"
	}
	systemNamespace := d.SystemNamespace
	if systemNamespace == "" {
		systemNamespace = "luncur-system"
	}
	registryHost := d.RegistryHost
	if registryHost == "" {
		registryHost = "registry.luncur-system:5000"
	}
	builderImage := d.BuilderImage
	if builderImage == "" {
		builderImage = build.DefaultBuilderImage
	}
	dataPVC := d.DataPVC
	if dataPVC == "" {
		dataPVC = "luncur-data"
	}

	var auditRepo auditrepositories.AuditRepository
	if d.AuditRepository != nil {
		auditRepo = d.AuditRepository
	} else if d.Store != nil {
		auditRepo = auditrepositories.NewSQLiteAuditRepository(d.Store.DB())
	}
	var auditService auditservices.AuditService
	if auditRepo != nil {
		var settings auditservices.SettingsReader
		if d.Store != nil {
			settings = d.Store
		}
		auditService = auditservices.NewAuditRecordingService(auditRepo, settings)
	}
	if auditService != nil && d.AuditExporter != nil {
		auditService = auditservices.NewExportingAuditService(auditService, d.AuditExporter, auditservices.ExportOptions{})
	}
	var sshKeyService sshkeysservices.SSHKeyService
	var tokenService tokensservices.TokenService
	var inviteService invitesservices.InviteService
	var accountService accountservices.AccountService
	var healthService healthservices.HealthService
	var gitTokenService gittokenservices.Service
	if d.Store != nil {
		sshKeyService = sshkeysservices.NewSSHKeyManagementService(sshkeysrepositories.NewSQLiteSSHKeyRepository(d.Store.DB()))
		tokenService = tokensservices.NewTokenManagementService(tokensrepositories.NewSQLiteTokenRepository(d.Store.DB()))
		inviteService = invitesservices.NewInviteManagementService(invitesrepositories.NewSQLiteInviteRepository(d.Store.DB()))
		accountService = accountservices.NewAccountManagementService(accountrepositories.NewStoreAccountRepository(d.Store))
		healthService = healthservices.NewHealthManagementService(healthrepositories.NewStoreHealthRepository(d.Store))
		gitTokenService = gittokenservices.NewService(
			gittokenrepositories.NewStoreGitTokenRepository(d.Store),
			gittokenrepositories.NewSecretSealer(d.Sealer),
		)
	}
	var doctorService doctorservices.DoctorService
	var metricsService appmetricsservices.MetricsService
	var statusPageService statuspagesservices.StatusPageService
	if d.Store != nil {
		var kubeDep doctorservices.Kubernetes
		var kubeMetrics appmetricsrepositories.KubeMetrics
		if d.Kube != nil {
			kubeDep = d.Kube
			kubeMetrics = appmetricsrepositories.NewKubeMetricsAdapter(d.Kube)
		}
		doctorService = doctorservices.NewCheckService(
			doctorrepositories.NewStoreDoctorRepository(d.Store),
			kubeDep,
			doctorrepositories.NewRegistryDoctorRepository(registryHost),
		)
		metricsService = appmetricsservices.NewAppMetricsService(
			appmetricsrepositories.NewStoreMetricsRepository(d.Store), kubeMetrics,
		)
		statusPageService = statuspagesservices.NewService(statuspagesrepositories.NewStoreStatusPageRepository(d.Store))
	}
	var imageUpdater selfupdaterepositories.ImageUpdater
	if d.Kube != nil {
		imageUpdater = d.Kube
	}
	updateService := selfupdateservices.NewSelfUpdateService(imageUpdater, systemNamespace)
	var podRepo podsrepositories.PodRepository
	if d.Kube != nil {
		podRepo = podsrepositories.NewKubePodRepository(d.Kube)
	}
	podService := podsservices.NewPodQueryService(podRepo)
	s := &server{
		st:              d.Store,
		sealer:          d.Sealer,
		settingSecrets:  services.NewSettingSecretService(repositories.NewSettingSecretRepository(d.Store), d.Sealer),
		audit:           auditService,
		sshkeys:         sshKeyService,
		tokens:          tokenService,
		doctor:          doctorService,
		invites:         inviteService,
		appMetrics:      metricsService,
		statusPages:     statusPageService,
		account:         accountService,
		update:          updateService,
		pods:            podService,
		health:          healthService,
		gitTokens:       gitTokenService,
		kube:            d.Kube,
		externalIP:      externalIP,
		builderImage:    builderImage,
		registryHost:    registryHost,
		systemNamespace: systemNamespace,
		dataPVC:         dataPVC,
		nodeTokenPath:   d.NodeTokenPath,
		vastBaseURL:     d.VastBaseURL,
		dataDir:         d.DataDir,
		secretKeyPath:   d.SecretKeyPath,
		version:         d.Version,
		nowFn:           time.Now,
		httpClient:      &http.Client{Timeout: 5 * time.Second},
		mon:             newMonitor(),
		loginLimiter:    newRateLimiter(time.Now),
		statusLimiter:   newRateLimiterWithLimit(time.Now, statusLimit),
	}
	s.auth = s.newAuthService(d.Store)
	if d.Store != nil {
		s.backup = backupservices.NewBackupManagementService(backupservices.Dependencies{
			Repository: backuprepositories.NewSQLiteBackupRepository(d.Store.DB()),
			Data:       backuprepositories.NewStoreBackupDataRepository(d.Store),
			Pod: func() backupservices.PodExecutor {
				if s.execer != nil {
					return s.execer
				}
				return nil
			},
			Secrets:       s.settingSecrets,
			DataDir:       d.DataDir,
			SecretKeyPath: d.SecretKeyPath,
			Now:           func() time.Time { return s.nowFn() },
		})
		s.backupSchedule = s.newBackupScheduleService()
		s.cron = cronservices.NewControlService(
			cronrepositories.NewStoreCronRepository(d.Store, d.Kube),
			func(ctx context.Context, app cronrepositories.App, suspend bool) error {
				p, err := s.st.GetProjectByID(app.ProjectID)
				if err != nil {
					return err
				}
				env, err := s.st.GetEnvironmentByID(app.EnvironmentID)
				if err != nil {
					return err
				}
				a, err := s.st.GetAppByID(app.ID)
				if err != nil {
					return err
				}
				a.Suspended = suspend
				return s.syncApp(ctx, p, env, a)
			},
		)
	}
	if d.Kube != nil {
		s.execer = d.Kube
	}
	s.gateway = s.newGatewayService(d.Store, d.Kube)
	s.hardeningSvc = s.newHardeningService(d.Store, d.Kube)
	s.logs = s.newLogsService()
	s.gpuQuota = s.newGPUQuotaService(d.Store, d.Kube)
	s.netpolicy = s.newNetpolicyService(d.Store, d.Kube)
	s.panel = s.newPanelService(d.Store, d.Kube)
	s.preview = s.newPreviewService(d.Store)
	s.domains = s.newDomainsService(d.Store)
	if d.Store != nil {
		s.templates = s.newTemplateService(d.Store)
		s.webhooks = s.newWebhookService(d.Store)
		s.redeploys = s.newRedeployService(d.Store)
		s.rollbacks = s.newRollbackService(d.Store)
		s.uptime = s.newUptimeService(d.Store)
		s.addonRestore = s.newAddonRestoreService(d.Store)
		s.users = s.newUsersService(d.Store)
		s.envCopy = s.newEnvCopyService(d.Store)
	}
	s.mailer = s.smtpMailer
	s.dnsProvider = s.dnsProviderFromSettings
	s.sweepMLflowURLFn = s.sweepMLflowURL
	if d.Store != nil {
		s.notifications = notificationservices.NewService(notificationservices.Dependencies{
			Settings:   notificationsrepositories.NewStoreSettingsRepository(d.Store),
			Secrets:    s.settingSecrets,
			HTTPClient: func() *http.Client { return s.httpClient },
			Mailer:     func() (mail.Mailer, error) { return s.mailer() },
			Summarizer: func(ev notificationservices.Event) string { return s.aiNotifySummary(fromNotificationsEvent(ev)) },
			RenderHTML: func(ev notificationservices.Event) (string, error) {
				return renderNotifyHTML(fromNotificationsEvent(ev))
			},
			Now: time.Now,
		})
	}

	s.fwdKey = make([]byte, 32)
	if _, err := rand.Read(s.fwdKey); err != nil {
		panic(fmt.Sprintf("fwd key: %v", err)) // crypto/rand failure is unrecoverable
	}
	s.fwdDial = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	s.fwdProxyTargetFn = fwdProxyTarget
	s.forward = s.newForwardService(d.Store)
	s.mlflowProxy = s.newMLflowProxyService(d.Store)
	s.staticUI = defaultUIStatic
	s.uiLive = defaultUILive

	if d.DataDir != "" {
		src, err := build.NewSource(d.DataDir)
		if err != nil {
			log.Printf("build source init: %v", err)
		} else {
			s.src = src
		}
	}

	s.tmpl = template.Must(template.New("").Funcs(template.FuncMap{
		"v":       func() string { return staticHash() },
		"version": func() string { return s.version },
	}).ParseFS(templateFS, "templates/*.html"))

	if d.Store != nil {
		s.certs = newCertManager(s, d.ACMEDirectory)
	}

	return s
}

// envRoutePrefix is the path prefix every app/addon route lives under —
// routeEnv splices "envs/{env}/" in right after it to build each route's
// env-scoped twin.
const envRoutePrefix = "/v1/projects/{project}/"

// routeEnv registers pattern (a full "METHOD /path" mux pattern starting
// with envRoutePrefix) under both its legacy path and an explicit-env twin
// ".../envs/{env}/..." bound to the SAME handler. The handlers underneath
// (apps.go, addons.go, and everything env-scoped by Task 7) already resolve
// the environment from r.PathValue("env") via requireEnv/requireEnvWrite —
// "" (the legacy path never sets it) resolves to the project's default
// environment, so registering the twin is all that's needed to make the
// explicit-env form reachable.
func routeEnv(mux *http.ServeMux, pattern string, handler http.HandlerFunc) {
	mux.HandleFunc(pattern, handler)
	method, path, ok := strings.Cut(pattern, " ")
	if !ok || !strings.HasPrefix(path, envRoutePrefix) {
		panic("routeEnv: pattern must be \"METHOD " + envRoutePrefix + "...\": " + pattern)
	}
	envPath := envRoutePrefix + "envs/{env}/" + strings.TrimPrefix(path, envRoutePrefix)
	mux.HandleFunc(method+" "+envPath, handler)
}

// handler builds the full API mux from an already-wired server.
func (s *server) handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /v1/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /v1/login", s.handleLogin)
	mux.HandleFunc("POST /v1/projects", s.adminOnly(s.handleCreateProject))
	mux.HandleFunc("GET /v1/projects", s.authed(s.handleListProjects))
	mux.HandleFunc("PUT /v1/projects/{project}", s.adminOnly(s.handleRenameProject))
	mux.HandleFunc("DELETE /v1/projects/{project}", s.adminOnly(s.handleDeleteProject))
	mux.HandleFunc("POST /v1/projects/{project}/members", s.adminOnly(s.handleAddMember))
	mux.HandleFunc("DELETE /v1/projects/{project}/members/{email}", s.adminOnly(s.handleRemoveMember))
	mux.HandleFunc("GET /v1/projects/{project}/envs", s.authed(s.handleListEnvs))
	mux.HandleFunc("POST /v1/projects/{project}/envs", s.authed(s.handleCreateEnv))
	mux.HandleFunc("DELETE /v1/projects/{project}/envs/{env}", s.authed(s.handleDeleteEnv))
	mux.HandleFunc("PUT /v1/projects/{project}/envs/{env}/default", s.authed(s.handleSetDefaultEnv))
	mux.HandleFunc("PUT /v1/projects/{project}/preview-base", s.authed(s.handleSetPreviewBase))
	routeEnv(mux, "POST /v1/projects/{project}/apps", s.authed(s.handleCreateApp))
	routeEnv(mux, "GET /v1/projects/{project}/apps", s.authed(s.handleListApps))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}", s.authed(s.handleGetApp))
	routeEnv(mux, "DELETE /v1/projects/{project}/apps/{app}", s.authed(s.handleDeleteApp))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/eject", s.authed(s.handleEjectApp))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/adopt", s.authed(s.handleAdoptApp))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/deploy", s.authed(s.handleDeployApp))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/deploys", s.authed(s.handleListDeploys))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/deploys/{id}", s.authed(s.handleGetDeploy))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/deploys/{id}/logs", s.authed(s.handleDeployLogs))
	routeEnv(mux, "PUT /v1/projects/{project}/apps/{app}/training", s.authed(s.handleSetTraining))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/runs", s.authed(s.handleCreateRun))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/runs", s.authed(s.handleListRuns))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/runs/{id}", s.authed(s.handleGetRun))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/runs/{id}/logs", s.authed(s.handleRunLogs))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/sweeps", s.authed(s.handleCreateSweep))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/sweeps", s.authed(s.handleListSweeps))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/sweeps/{id}", s.authed(s.handleGetSweep))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/sweeps/{id}/stop", s.authed(s.handleStopSweep))
	mux.HandleFunc("GET /v1/insights", s.authed(s.handleInsights))
	mux.HandleFunc("POST /v1/projects/{project}/pipelines", s.authed(s.handleCreatePipeline))
	mux.HandleFunc("GET /v1/projects/{project}/pipelines", s.authed(s.handleListPipelines))
	mux.HandleFunc("GET /v1/projects/{project}/pipelines/{name}", s.authed(s.handleGetPipeline))
	mux.HandleFunc("PUT /v1/projects/{project}/pipelines/{name}", s.authed(s.handleUpdatePipeline))
	mux.HandleFunc("DELETE /v1/projects/{project}/pipelines/{name}", s.authed(s.handleDeletePipeline))
	mux.HandleFunc("POST /v1/projects/{project}/pipelines/{name}/runs", s.authed(s.handleCreatePipelineRun))
	mux.HandleFunc("GET /v1/projects/{project}/pipelines/{name}/runs", s.authed(s.handleListPipelineRuns))
	mux.HandleFunc("GET /v1/projects/{project}/pipelines/{name}/runs/{id}", s.authed(s.handleGetPipelineRun))
	mux.HandleFunc("POST /v1/projects/{project}/pipelines/{name}/runs/{id}/stop", s.authed(s.handleStopPipelineRun))
	mux.HandleFunc("POST /v1/projects/{project}/pipelines/{name}/webhook-secret", s.authed(s.handleGeneratePipelineWebhookSecret))
	mux.HandleFunc("DELETE /v1/projects/{project}/pipelines/{name}/webhook-secret", s.authed(s.handleDeletePipelineWebhookSecret))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/scale", s.authed(s.handleScaleApp))
	routeEnv(mux, "PUT /v1/projects/{project}/apps/{app}/autoscale", s.authed(s.handleAutoscaleApp))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/policy", s.authed(s.handleGetPolicy))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/rollout", s.authed(s.handleGetRollout))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/rollout/promote", s.authed(s.handleRolloutAction("promote")))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/rollout/abort", s.authed(s.handleRolloutAction("abort")))
	routeEnv(mux, "PUT /v1/projects/{project}/apps/{app}/policy", s.authed(s.handlePutPolicy))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/env", s.authed(s.handleGetEnv))
	routeEnv(mux, "PUT /v1/projects/{project}/apps/{app}/env", s.authed(s.handleSetEnv))
	routeEnv(mux, "PUT /v1/projects/{project}/apps/{app}/env/bulk", s.authed(s.handleBulkSetEnv))
	routeEnv(mux, "DELETE /v1/projects/{project}/apps/{app}/env/{key}", s.authed(s.handleUnsetEnv))
	routeEnv(mux, "PUT /v1/projects/{project}/apps/{app}/overrides/{kind}", s.authed(s.handleSetOverride))
	routeEnv(mux, "DELETE /v1/projects/{project}/apps/{app}/overrides/{kind}", s.authed(s.handleDeleteOverride))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/raw", s.authed(s.handleRawManifest))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/metrics/history", s.authed(s.handleAppMetricsHistory))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/volumes", s.authed(s.handleAddVolume))
	routeEnv(mux, "GET /v1/projects/{project}/apps/{app}/volumes", s.authed(s.handleListVolumes))
	routeEnv(mux, "PATCH /v1/projects/{project}/apps/{app}/volumes/{name}", s.authed(s.handleUpdateVolume))
	routeEnv(mux, "DELETE /v1/projects/{project}/apps/{app}/volumes/{name}", s.authed(s.handleDeleteVolume))
	mux.HandleFunc("PUT /v1/projects/{project}/s3", s.authed(s.handleSetProjectS3))
	mux.HandleFunc("GET /v1/projects/{project}/s3", s.authed(s.handleGetProjectS3))
	mux.HandleFunc("DELETE /v1/projects/{project}/s3", s.authed(s.handleDeleteProjectS3))
	routeEnv(mux, "POST /v1/projects/{project}/apps/{app}/s3", s.authed(s.handleAppS3Env))
	routeEnv(mux, "POST /v1/projects/{project}/addons", s.authed(s.handleCreateAddon))
	routeEnv(mux, "GET /v1/projects/{project}/addons", s.authed(s.handleListAddons))
	routeEnv(mux, "POST /v1/projects/{project}/addons/{name}/attach", s.authed(s.handleAttachAddon))
	routeEnv(mux, "POST /v1/projects/{project}/addons/{name}/detach", s.authed(s.handleDetachAddon))
	routeEnv(mux, "DELETE /v1/projects/{project}/addons/{name}", s.authed(s.handleDeleteAddon))
	routeEnv(mux, "POST /v1/projects/{project}/addons/{name}/upgrade", s.authed(s.handleUpgradeAddon))
	routeEnv(mux, "GET /v1/projects/{project}/addons/{name}/url", s.authed(s.handleAddonURL))
	mux.HandleFunc("POST /v1/system/argo-install", s.adminOnly(s.handleArgoInstall))
	mux.HandleFunc("GET /v1/settings/{key}", s.adminOnly(s.handleGetSetting))
	mux.HandleFunc("PUT /v1/settings/{key}", s.adminOnly(s.handleSetSetting))
	mux.HandleFunc("POST /v1/registry/gc", s.adminOnly(s.handleRegistryGC))
	mux.HandleFunc("GET /v1/ai/status", s.authed(s.handleAIStatus))
	mux.HandleFunc("POST /v1/ai/explain", s.authed(s.handleAIExplain))
	mux.HandleFunc("POST /v1/ai/chat", s.authed(s.handleAIChat))
	mux.HandleFunc("POST /v1/ai/generate", s.authed(s.handleAIGenerate))
	mux.HandleFunc("GET /v1/ai/usage", s.authed(s.handleAIUsage))
	mux.HandleFunc("GET /v1/nodes", s.adminOnly(s.handleListNodes))
	mux.HandleFunc("POST /v1/nodes/{name}/cordon", s.adminOnly(s.handleNodeAction("cordon")))
	mux.HandleFunc("POST /v1/nodes/{name}/uncordon", s.adminOnly(s.handleNodeAction("uncordon")))
	mux.HandleFunc("POST /v1/nodes/{name}/drain", s.adminOnly(s.handleNodeAction("drain")))
	mux.HandleFunc("PUT /v1/gpu/key", s.adminOnly(s.handleSetGPUKey))
	mux.HandleFunc("GET /v1/gpu/offers", s.adminOnly(s.handleGPUOffers))
	mux.HandleFunc("POST /v1/gpu/instances", s.adminOnly(s.handleRentGPU))
	mux.HandleFunc("GET /v1/gpu/instances", s.adminOnly(s.handleListGPUInstances))
	mux.HandleFunc("DELETE /v1/gpu/instances/{id}", s.adminOnly(s.handleDestroyGPUInstance))

	// ACME HTTP-01 challenge path: served by luncur itself, no auth (the
	// ACME CA fetches it directly). Nil-guarded: tests may build a server
	// without a store/manager.
	if s.certs != nil {
		mux.Handle("GET "+acme.ChallengePath+"{token}", s.certs.Challenges())
	}

	// Pipeline webhook trigger: same unauthenticated-by-design convention as
	// the app deploy hook above — no additional rate-limit middleware wraps
	// either route (auditMiddleware, applied to the whole mux below, is it).
	mux.HandleFunc("POST /hooks/pipelines/{id}", s.handlePipelineWebhookTrigger)

	auditrouters.RegisterRoutes(mux, auditrouters.Dependencies{
		Service:    s.audit,
		AdminOnly:  s.adminOnly,
		UIPage:     s.uiPage,
		UIAdmin:    s.uiAdmin,
		RenderPage: s.renderPage,
		CSRF:       s.csrf,
	})
	gittokenrouters.RegisterRoutes(mux, s.gitTokenDependencies())
	redeployrouters.RegisterRoutes(mux, s.redeployDependencies())
	sshkeysrouters.RegisterRoutes(mux, sshkeysrouters.Dependencies{
		Service:    s.sshkeys,
		Authed:     s.authed,
		UIPage:     s.uiPage,
		RenderPage: s.renderPage,
		CSRF:       s.csrf,
		Flash:      flash,
	})
	tokensrouters.RegisterRoutes(mux, tokensrouters.Dependencies{
		Service:    s.tokens,
		Authed:     s.authed,
		UIPage:     s.uiPage,
		RenderPage: s.renderPage,
		CSRF:       s.csrf,
		Flash:      flash,
	})
	doctorrouters.RegisterRoutes(mux, doctorrouters.Dependencies{
		Service:    s.doctor,
		Version:    s.version,
		AdminOnly:  s.adminOnly,
		UIPage:     s.uiPage,
		UIAdmin:    s.uiAdmin,
		RenderPage: s.renderPage,
		CSRF:       s.csrf,
	})
	backuprouters.RegisterRoutes(mux, backuprouters.Dependencies{
		Service:    s.backup,
		AdminOnly:  s.adminOnly,
		UIPage:     s.uiPage,
		UIAdmin:    s.uiAdmin,
		RenderPage: s.renderPage,
		CSRF:       s.csrf,
		Flash:      flash,
	})
	invitesrouters.RegisterRoutes(mux, invitesrouters.Dependencies{
		Service:   s.invites,
		AdminOnly: s.adminOnly,
		UIPage:    s.uiPage,
		UIAdmin:   s.uiAdmin,
		Flash:     flash,
		EmailInvite: func(r *http.Request, addr string, inv invitesrepositories.Invite) error {
			return s.emailInvite(r, addr, inv)
		},
	})
	appmetricsrouters.RegisterRoutes(mux, appmetricsrouters.Dependencies{
		Service: s.appMetrics,
		Authed:  s.authed,
		ResolveApp: func(w http.ResponseWriter, r *http.Request, u store.User) (string, string, int64, bool) {
			p, env, ok := s.requireEnv(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return "", "", 0, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return "", "", 0, false
			}
			return env.Namespace, a.Name, a.ID, true
		},
		Token: func(context.Context) (string, error) { return s.sealedSetting("metrics_token") },
	})
	statuspagesrouters.RegisterRoutes(mux, statuspagesrouters.Dependencies{
		Service: s.statusPages,
		Authed:  s.authed,
		ResolveProject: func(w http.ResponseWriter, r *http.Request, u store.User) (statuspagesrepositories.Project, bool) {
			p, ok := s.requireProject(w, u, r.PathValue("project"))
			if !ok {
				return statuspagesrepositories.Project{}, false
			}
			return statuspagesrepositories.Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv}, true
		},
		ResolveProjectWrite: func(w http.ResponseWriter, r *http.Request, u store.User) (statuspagesrepositories.Project, bool) {
			p, ok := s.requireProjectWrite(w, u, r.PathValue("project"))
			if !ok {
				return statuspagesrepositories.Project{}, false
			}
			return statuspagesrepositories.Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv}, true
		},
		StatusLimited: s.statusLimited,
		RenderPublic: func(w http.ResponseWriter, _ *http.Request, v statuspagesservices.PublicStatus, slug string) {
			if err := s.tmpl.ExecuteTemplate(w, "status_public.html", map[string]any{"S": v, "Slug": slug}); err != nil {
				http.Error(w, "render error", http.StatusInternalServerError)
			}
		},
	})
	accountrouters.RegisterRoutes(mux, accountrouters.Dependencies{
		Service:    s.account,
		Authed:     s.authed,
		AdminOnly:  s.adminOnly,
		UIPage:     s.uiPage,
		UIAdmin:    s.uiAdmin,
		RenderPage: s.renderPage,
		CSRF:       s.csrf,
		Flash:      flash,
	})
	selfupdaterouters.RegisterRoutes(mux, selfupdaterouters.Dependencies{
		Service:   s.update,
		AdminOnly: s.adminOnly,
	})
	podsrouters.RegisterRoutes(mux, podsrouters.Dependencies{
		Service: s.pods,
		Authed:  s.authed,
		ResolveApp: func(w http.ResponseWriter, r *http.Request, u store.User) (string, string, bool) {
			p, env, ok := s.requireEnv(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return "", "", false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return "", "", false
			}
			return env.Namespace, a.Name, true
		},
	})
	healthrouters.RegisterRoutes(mux, healthrouters.Dependencies{
		Service: s.health,
		Authed:  s.authed,
		UIPage:  s.uiPage,

		ResolveAPI: func(w http.ResponseWriter, r *http.Request, u store.User) (healthrouters.Resolved, bool) {
			p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return healthrouters.Resolved{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return healthrouters.Resolved{}, false
			}
			return healthrouters.Resolved{
				App: healthservices.App{ID: a.ID, Kind: a.Kind, Ejected: a.Ejected, HealthPath: a.HealthPath},
				Sync: func(ctx context.Context, app healthservices.App) error {
					a.HealthPath = app.HealthPath
					s.syncIfLive(ctx, p, env, a)
					return nil
				},
			}, true
		},
		ResolveUI: func(w http.ResponseWriter, r *http.Request, u store.User) (healthrouters.UIResolved, bool) {
			p, ok := s.uiProjectWrite(w, r, u)
			if !ok {
				return healthrouters.UIResolved{}, false
			}
			a, ok := s.uiApp(w, r, p)
			if !ok {
				return healthrouters.UIResolved{}, false
			}
			env, ok := s.uiAppEnv(w, a)
			if !ok {
				return healthrouters.UIResolved{}, false
			}
			return healthrouters.UIResolved{
				App: healthservices.App{ID: a.ID, Kind: a.Kind, Ejected: a.Ejected, HealthPath: a.HealthPath},
				Sync: func(ctx context.Context, app healthservices.App) error {
					a.HealthPath = app.HealthPath
					s.syncIfLive(ctx, p, env, a)
					return nil
				},
				Redirect: func(w http.ResponseWriter, r *http.Request) {
					uiRedirect(w, r, p, a, tabObserve)
				},
			}, true
		},
		Flash: flash,
	})
	cronrouters.RegisterRoutes(mux, cronrouters.Dependencies{
		Service: s.cron,
		Authed:  s.authed,
		UIPage:  s.uiPage,
		ResolveWrite: func(w http.ResponseWriter, r *http.Request, u store.User) (cronrepositories.App, bool) {
			p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return cronrepositories.App{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return cronrepositories.App{}, false
			}
			return cronrepositories.App{ID: a.ID, ProjectID: a.ProjectID, EnvironmentID: a.EnvironmentID, Name: a.Name, Kind: a.Kind, Ejected: a.Ejected, Suspended: a.Suspended, Namespace: env.Namespace}, true
		},
		ResolveRead: func(w http.ResponseWriter, r *http.Request, u store.User) (cronrepositories.App, bool) {
			p, env, ok := s.requireEnv(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return cronrepositories.App{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return cronrepositories.App{}, false
			}
			return cronrepositories.App{ID: a.ID, ProjectID: a.ProjectID, EnvironmentID: a.EnvironmentID, Name: a.Name, Kind: a.Kind, Ejected: a.Ejected, Suspended: a.Suspended, Namespace: env.Namespace}, true
		},
		ResolveUI: func(w http.ResponseWriter, r *http.Request, u store.User) (cronrouters.UIResolved, bool) {
			p, ok := s.uiProjectWrite(w, r, u)
			if !ok {
				return cronrouters.UIResolved{}, false
			}
			a, ok := s.uiApp(w, r, p)
			if !ok {
				return cronrouters.UIResolved{}, false
			}
			env, ok := s.uiAppEnv(w, a)
			if !ok {
				return cronrouters.UIResolved{}, false
			}
			return cronrouters.UIResolved{
				App:      cronrepositories.App{ID: a.ID, ProjectID: a.ProjectID, EnvironmentID: a.EnvironmentID, Name: a.Name, Kind: a.Kind, Ejected: a.Ejected, Suspended: a.Suspended, Namespace: env.Namespace},
				Redirect: func(w http.ResponseWriter, r *http.Request) { uiRedirect(w, r, p, a, tabJobs) },
			}, true
		},
		Flash: flash,
	})
	templaterouters.RegisterRoutes(mux, templaterouters.Dependencies{
		Service: s.templates,
		Authed:  s.authed,
		UIPage:  s.uiPage,
		ResolveAPI: func(w http.ResponseWriter, r *http.Request, u store.User) (templaterouters.Resolved, bool) {
			p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return templaterouters.Resolved{}, false
			}
			return templaterouters.Resolved{
				Project:     templaterepositories.Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv},
				Environment: templaterepositories.Environment{ID: env.ID, Name: env.Name, Namespace: env.Namespace},
			}, true
		},
		ResolveUI: func(w http.ResponseWriter, r *http.Request, u store.User) (templaterouters.Resolved, bool) {
			p, ok := s.uiProjectWrite(w, r, u)
			if !ok {
				return templaterouters.Resolved{}, false
			}
			env, ok := s.uiEnv(w, r, p)
			if !ok {
				return templaterouters.Resolved{}, false
			}
			return templaterouters.Resolved{
				Project:     templaterepositories.Project{ID: p.ID, Name: p.Name, DefaultEnv: p.DefaultEnv},
				Environment: templaterepositories.Environment{ID: env.ID, Name: env.Name, Namespace: env.Namespace},
			}, true
		},
		CheckKube: s.requireKube,
		CheckKubeUI: func(w http.ResponseWriter) bool {
			if s.kube == nil {
				http.Error(w, "kubernetes is not configured", http.StatusServiceUnavailable)
				return false
			}
			return true
		},
		Flash: flash,
	})
	webhookrouters.RegisterRoutes(mux, webhookrouters.Dependencies{
		Service: s.webhooks,
		Authed:  s.authed,
		UIPage:  s.uiPage,
		ResolveWrite: func(w http.ResponseWriter, r *http.Request, u store.User) (webhookrouters.Resolved, bool) {
			p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return webhookrouters.Resolved{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return webhookrouters.Resolved{}, false
			}
			return webhookResolved(p, a), true
		},
		ResolveRead: func(w http.ResponseWriter, r *http.Request, u store.User) (webhookrouters.Resolved, bool) {
			p, env, ok := s.requireEnv(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return webhookrouters.Resolved{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return webhookrouters.Resolved{}, false
			}
			return webhookResolved(p, a), true
		},
		ResolveUI: func(w http.ResponseWriter, r *http.Request, u store.User) (webhookrouters.Resolved, bool) {
			p, ok := s.uiProjectWrite(w, r, u)
			if !ok {
				return webhookrouters.Resolved{}, false
			}
			a, ok := s.uiApp(w, r, p)
			if !ok {
				return webhookrouters.Resolved{}, false
			}
			return webhookResolved(p, a), true
		},
		RenderEnable: func(w http.ResponseWriter, r *http.Request, u store.User, p webhookrepositories.Project, a webhookrepositories.App, secret string) {
			sp, err := s.st.GetProjectByID(p.ID)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			sa, err := s.st.GetAppByID(a.ID)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			sa.WebhookSecret = []byte("x")
			s.renderAppDetail(w, r, u, sp, sa, tabShip, map[string]any{"WebhookSecretOnce": secret})
		},
		RedirectDisable: func(w http.ResponseWriter, r *http.Request, p webhookrepositories.Project, a webhookrepositories.App) {
			sp, err := s.st.GetProjectByID(p.ID)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			sa, err := s.st.GetAppByID(a.ID)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			uiRedirect(w, r, sp, sa, tabShip)
		},
		Flash: flash,
	})
	rollbackrouters.RegisterRoutes(mux, rollbackrouters.Dependencies{
		Service: s.rollbacks,
		Authed:  s.authed,
		UIPage:  s.uiPage,
		ResolveAPI: func(w http.ResponseWriter, r *http.Request, u store.User) (rollbackrouters.ResolvedAPI, bool) {
			p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return rollbackrouters.ResolvedAPI{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return rollbackrouters.ResolvedAPI{}, false
			}
			return rollbackrouters.ResolvedAPI{
				Project:     rollbackrepositories.Project{ID: p.ID, Name: p.Name},
				Environment: rollbackrepositories.Environment{ID: env.ID, Name: env.Name, Namespace: env.Namespace},
				App:         rollbackrepositories.App{ID: a.ID, Name: a.Name, Ejected: a.Ejected},
			}, true
		},
		ResolveUI: func(w http.ResponseWriter, r *http.Request, u store.User) (rollbackrouters.ResolvedUI, bool) {
			p, ok := s.uiProjectWrite(w, r, u)
			if !ok {
				return rollbackrouters.ResolvedUI{}, false
			}
			a, ok := s.uiApp(w, r, p)
			if !ok {
				return rollbackrouters.ResolvedUI{}, false
			}
			return rollbackrouters.ResolvedUI{
				Project: rollbackrepositories.Project{ID: p.ID, Name: p.Name},
				App:     rollbackrepositories.App{ID: a.ID, Name: a.Name, Ejected: a.Ejected},
			}, true
		},
		ResolveUIEnv: func(w http.ResponseWriter, _ rollbackrepositories.Project, a rollbackrepositories.App) (rollbackrepositories.Environment, bool) {
			sa, err := s.st.GetAppByID(a.ID)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return rollbackrepositories.Environment{}, false
			}
			env, ok := s.uiAppEnv(w, sa)
			if !ok {
				return rollbackrepositories.Environment{}, false
			}
			return rollbackrepositories.Environment{ID: env.ID, Name: env.Name, Namespace: env.Namespace}, true
		},
		CheckKube: s.requireKube,
		CheckKubeUI: func(w http.ResponseWriter) bool {
			if s.kube == nil {
				http.Error(w, "kubernetes is not configured", http.StatusServiceUnavailable)
				return false
			}
			return true
		},
		ValidDeployID: validDeployID,
		Flash:         flash,
		RedirectUI: func(w http.ResponseWriter, r *http.Request, p rollbackrepositories.Project, a rollbackrepositories.App) {
			sp, err := s.st.GetProjectByID(p.ID)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			sa, err := s.st.GetAppByID(a.ID)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			uiRedirect(w, r, sp, sa, tabShip)
		},
	})
	uptimerouters.RegisterRoutes(mux, uptimerouters.Dependencies{
		Service: s.uptime,
		Authed:  s.authed,
		UIPage:  s.uiPage,
		ResolveEnvRead: func(w http.ResponseWriter, r *http.Request, u store.User) (uptimerouters.ResolvedApp, bool) {
			p, env, ok := s.requireEnv(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return uptimerouters.ResolvedApp{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return uptimerouters.ResolvedApp{}, false
			}
			return uptimeResolved(p, env, a), true
		},
		ResolveEnvWrite: func(w http.ResponseWriter, r *http.Request, u store.User) (uptimerouters.ResolvedApp, bool) {
			p, env, ok := s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return uptimerouters.ResolvedApp{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return uptimerouters.ResolvedApp{}, false
			}
			return uptimeResolved(p, env, a), true
		},
		ResolveProjectRead: func(w http.ResponseWriter, r *http.Request, u store.User) (uptimerepositories.Project, bool) {
			p, ok := s.requireProject(w, u, r.PathValue("project"))
			if !ok {
				return uptimerepositories.Project{}, false
			}
			return uptimeProject(p), true
		},
		ResolveProjectWrite: func(w http.ResponseWriter, r *http.Request, u store.User) (uptimerepositories.Project, bool) {
			p, ok := s.requireProjectWrite(w, u, r.PathValue("project"))
			if !ok {
				return uptimerepositories.Project{}, false
			}
			return uptimeProject(p), true
		},
		ResolveUIApp: func(w http.ResponseWriter, r *http.Request, u store.User) (uptimerepositories.Project, uptimerepositories.App, bool) {
			p, ok := s.uiProjectWrite(w, r, u)
			if !ok {
				return uptimerepositories.Project{}, uptimerepositories.App{}, false
			}
			a, ok := s.uiApp(w, r, p)
			if !ok {
				return uptimerepositories.Project{}, uptimerepositories.App{}, false
			}
			return uptimeProject(p), uptimeApp(a), true
		},
		ResolveUIProject: func(w http.ResponseWriter, r *http.Request, u store.User) (uptimerepositories.Project, bool) {
			p, ok := s.uiProjectWrite(w, r, u)
			if !ok {
				return uptimerepositories.Project{}, false
			}
			return uptimeProject(p), true
		},
		Flash: flash,
		RedirectAppUI: func(w http.ResponseWriter, r *http.Request, p uptimerepositories.Project, a uptimerepositories.App) {
			sp, err := s.st.GetProjectByID(p.ID)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			sa, err := s.st.GetAppByID(a.ID)
			if err != nil {
				http.Error(w, "internal error", http.StatusInternalServerError)
				return
			}
			uiRedirect(w, r, sp, sa, tabObserve)
		},
		RedirectProjectUI: func(w http.ResponseWriter, r *http.Request, p uptimerepositories.Project) {
			http.Redirect(w, r, "/ui/projects/"+p.Name, http.StatusSeeOther)
		},
		InvalidateStatus: s.invalidateStatus,
	})
	addonrestorerouters.RegisterRoutes(mux, addonrestorerouters.Dependencies{
		Service: s.addonRestore,
		Authed:  s.authed,
		ResolveProjectWrite: func(w http.ResponseWriter, r *http.Request, u store.User) (addonrestorerepositories.Project, bool) {
			p, ok := s.requireProjectWrite(w, u, r.PathValue("project"))
			if !ok {
				return addonrestorerepositories.Project{}, false
			}
			return addonrestorerepositories.Project{ID: p.ID, Name: p.Name}, true
		},
		CheckKube: s.requireKube,
	})
	logsrouters.RegisterRoutes(mux, logsrouters.Dependencies{
		Service: s.logsService(),
		Authed:  s.authed,
		Resolve: func(w http.ResponseWriter, r *http.Request, u store.User) (logsrouters.Resolved, bool) {
			p, env, ok := s.requireEnv(w, r, u, r.PathValue("project"), r.PathValue("env"))
			if !ok {
				return logsrouters.Resolved{}, false
			}
			a, ok := s.requireApp(w, p, env, r.PathValue("app"))
			if !ok {
				return logsrouters.Resolved{}, false
			}
			namespace := env.Namespace
			selector := "app.kubernetes.io/name=" + a.Name
			if st, migrated := s.nativeMigrationStatuses(r.Context())[env.Namespace+"/"+a.Name]; migrated {
				namespace = st.Namespace
				selector = "luncur.dev/application-uid=" + st.UID
			}
			return logsrouters.Resolved{Namespace: namespace, Selector: selector}, true
		},
		CheckKube: s.requireKube,
		SSEStart:  sseStart,
		SSEData:   sseData,
		SSEEnd:    sseEnd,
	})
	usersrouters.RegisterRoutes(mux, usersrouters.Dependencies{
		Service:     s.users,
		Authed:      s.authed,
		AdminOnly:   s.adminOnly,
		UIPage:      s.uiPage,
		UIAdmin:     s.uiAdmin,
		ListInvites: s.listInviteRows,
		RenderPage:  func(w http.ResponseWriter, r *http.Request, name string, data any) { s.renderPage(w, r, name, data) },
		CSRF:        func(w http.ResponseWriter, r *http.Request) string { return s.csrf(w, r) },
		Flash:       flash,
	})
	envcopyrouters.RegisterRoutes(mux, s.envCopyDependencies())
	gpuquotarouters.RegisterRoutes(mux, gpuquotarouters.Dependencies{
		Service:   s.gpuQuota,
		AdminOnly: s.adminOnly,
		UIPage:    s.uiPage,
		ResolveProject: func(w http.ResponseWriter, r *http.Request, u store.User) (gpuquotarepositories.Project, bool) {
			p, ok := s.requireProject(w, u, r.PathValue("project"))
			if !ok {
				return gpuquotarepositories.Project{}, false
			}
			return quotaProject(p), true
		},
		UIAdmin: s.uiAdmin,
		ResolveUIProject: func(w http.ResponseWriter, r *http.Request, u store.User) (gpuquotarepositories.Project, bool) {
			p, ok := s.uiProject(w, r, u)
			if !ok {
				return gpuquotarepositories.Project{}, false
			}
			return quotaProject(p), true
		},
		Flash: flash,
	})
	previewrouters.RegisterRoutes(mux, previewrouters.Dependencies{
		Service: s.preview,
		Authed:  s.authed,
		UIPage:  s.uiPage,
		ResolveProjectRead: func(w http.ResponseWriter, r *http.Request, u store.User) (store.Project, bool) {
			return s.requireProject(w, u, r.PathValue("project"))
		},
		ResolveProjectWrite: func(w http.ResponseWriter, r *http.Request, u store.User) (store.Project, bool) {
			return s.requireProjectWrite(w, u, r.PathValue("project"))
		},
		CheckKube: s.requireKube,
		Replay:    s.webhookReplay,
		MarkAudit: func(ctx context.Context, pattern string) {
			if info := auditrouters.FromContext(ctx); info != nil {
				info.Email = "webhook"
				info.Pattern = pattern
			}
		},
		Flash: flash,
	})
	domainsrouters.RegisterRoutes(mux, domainsrouters.Dependencies{
		Service: s.domains,
		Authed:  s.authed,
		UIPage:  s.uiPage,
		ResolveEnvRead: func(w http.ResponseWriter, r *http.Request, u store.User) (store.Project, store.Environment, bool) {
			return s.requireEnv(w, r, u, r.PathValue("project"), r.PathValue("env"))
		},
		ResolveEnvWrite: func(w http.ResponseWriter, r *http.Request, u store.User) (store.Project, store.Environment, bool) {
			return s.requireEnvWrite(w, r, u, r.PathValue("project"), r.PathValue("env"))
		},
		ResolveApp: func(w http.ResponseWriter, p store.Project, env store.Environment, name string) (store.App, bool) {
			return s.requireApp(w, p, env, name)
		},
		RefuseEjected:         s.refuseEjected,
		ResolveUIProjectWrite: s.uiProjectWrite,
		ResolveUIApp:          s.uiApp,
		ResolveUIAppEnv:       s.uiAppEnv,
		Flash:                 flash,
		RedirectApp: func(w http.ResponseWriter, r *http.Request, p store.Project, a store.App) {
			uiRedirect(w, r, p, a, tabWire)
		},
	})
	forwardRouter := forwardrouters.NewRouter(forwardrouters.Dependencies{
		Service: s.forward,
		Authed:  s.authed,
		UIPage:  s.uiPage,
		ResolveEnv: func(w http.ResponseWriter, r *http.Request, u store.User) (store.Project, store.Environment, bool) {
			return s.requireEnv(w, r, u, r.PathValue("project"), r.PathValue("env"))
		},
		ResolveApp: func(w http.ResponseWriter, p store.Project, env store.Environment, name string) (store.App, bool) {
			return s.requireApp(w, p, env, name)
		},
		ResolveUIProject: s.uiProject,
		ResolveUIApp:     s.uiApp,
	})
	forwardRouter.RegisterRoutes(mux)
	s.uiRoutes(mux)

	// Fallback for unmatched paths keeps every response envelope-compliant
	// instead of falling through to the stdlib's plain-text 404, except for
	// the root path which redirects into the web UI.
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/ui/", http.StatusSeeOther)
			return
		}
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})

	// Forward-host requests ({app}--{project}.<parent>) are app traffic, not
	// control-plane actions: they branch off before auditMiddleware/routing
	// so they skip both the audit log and the /ui, /v1 route tables
	// entirely. The /open click that mints their handoff token, on the
	// panel host, IS audited like any other UI GET/POST through the normal
	// chain below.
	h := auditrouters.Middleware(s.audit, mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, a, ok := s.forward.ResolveForwardHost(r.Context(), r.Host); ok {
			forwardRouter.HandleForwardHost(w, r, p, a)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// New builds the full API handler. Later plans add their routes here.
func New(d Deps) http.Handler {
	h, _, _ := NewWithBackend(d)
	return h
}

// requireKube writes a 503 and returns false when no kube client is
// configured, so handlers can bail out early.
func (s *server) requireKube(w http.ResponseWriter) bool {
	if s.kube == nil {
		writeError(w, http.StatusServiceUnavailable, "kubernetes_unavailable", "kubernetes is not configured")
		return false
	}
	return true
}

// StartCerts launches the builtin cert manager loop when the provider is
// builtin; call in a goroutine-managing context (serve.go).
// StartGPUIdleLoop launches the idle auto-destroy loop for rented GPU
// instances; call alongside StartCerts (serve/push).
func (s *server) StartGPUIdleLoop(ctx context.Context) {
	go s.runGPUIdleLoop(ctx)
}

func (s *server) StartCerts(ctx context.Context) {
	if s.certProviderName() != "builtin" || s.kube == nil {
		return
	}
	go s.certs.Run(ctx)
}

package api

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/nats-io/nats.go"
	callout "github.com/synadia-io/callout.go"

	agenthandlers "github.com/yassinebenameur/probara/api/internal/handlers/agent"
	ailabelshandlers "github.com/yassinebenameur/probara/api/internal/handlers/ailabels"
	aisettingshandlers "github.com/yassinebenameur/probara/api/internal/handlers/aisettings"
	alertchannelhandlers "github.com/yassinebenameur/probara/api/internal/handlers/alertchannels"
	alerthandlers "github.com/yassinebenameur/probara/api/internal/handlers/alerts"
	apikeyhandlers "github.com/yassinebenameur/probara/api/internal/handlers/apikeys"
	audithandlers "github.com/yassinebenameur/probara/api/internal/handlers/audit"
	authhandlers "github.com/yassinebenameur/probara/api/internal/handlers/auth"
	dashboardhandlers "github.com/yassinebenameur/probara/api/internal/handlers/dashboard"
	depsuggesthandlers "github.com/yassinebenameur/probara/api/internal/handlers/depsuggest"
	discoveryhandlers "github.com/yassinebenameur/probara/api/internal/handlers/discovery"
	importhandlers "github.com/yassinebenameur/probara/api/internal/handlers/import"
	incidenthandlers "github.com/yassinebenameur/probara/api/internal/handlers/incidents"
	locationhandlers "github.com/yassinebenameur/probara/api/internal/handlers/locations"
	maintenancewindowhandlers "github.com/yassinebenameur/probara/api/internal/handlers/maintenancewindows"
	meshhandlers "github.com/yassinebenameur/probara/api/internal/handlers/mesh"
	metricsqueryhandlers "github.com/yassinebenameur/probara/api/internal/handlers/metricsquery"
	monitorhandlers "github.com/yassinebenameur/probara/api/internal/handlers/monitors"
	notificationsettingshandlers "github.com/yassinebenameur/probara/api/internal/handlers/notificationsettings"
	oauthhandlers "github.com/yassinebenameur/probara/api/internal/handlers/oauth"
	oidcmappinghandlers "github.com/yassinebenameur/probara/api/internal/handlers/oidcmappings"
	otlphandlers "github.com/yassinebenameur/probara/api/internal/handlers/otlp"
	pushhandlers "github.com/yassinebenameur/probara/api/internal/handlers/push"
	slahandlers "github.com/yassinebenameur/probara/api/internal/handlers/slas"
	statuspagehandlers "github.com/yassinebenameur/probara/api/internal/handlers/statuspages"
	tenanthandlers "github.com/yassinebenameur/probara/api/internal/handlers/tenants"
	userhandlers "github.com/yassinebenameur/probara/api/internal/handlers/users"
	mcpserver "github.com/yassinebenameur/probara/api/internal/mcp"
	apimiddleware "github.com/yassinebenameur/probara/api/internal/middleware"
	adminauthservice "github.com/yassinebenameur/probara/api/internal/services/adminauth"
	adminusersservice "github.com/yassinebenameur/probara/api/internal/services/adminusers"
	agentservice "github.com/yassinebenameur/probara/api/internal/services/agent"
	ailabelsservice "github.com/yassinebenameur/probara/api/internal/services/ailabels"
	aisettingsservice "github.com/yassinebenameur/probara/api/internal/services/aisettings"
	alertchannelservice "github.com/yassinebenameur/probara/api/internal/services/alertchannels"
	alertservice "github.com/yassinebenameur/probara/api/internal/services/alerts"
	apikeyservice "github.com/yassinebenameur/probara/api/internal/services/apikeys"
	auditservice "github.com/yassinebenameur/probara/api/internal/services/audit"
	dashboardservice "github.com/yassinebenameur/probara/api/internal/services/dashboard"
	depservice "github.com/yassinebenameur/probara/api/internal/services/dependencies"
	depsuggestservice "github.com/yassinebenameur/probara/api/internal/services/depsuggest"
	discoveryservice "github.com/yassinebenameur/probara/api/internal/services/discovery"
	groupservice "github.com/yassinebenameur/probara/api/internal/services/groups"
	importservice "github.com/yassinebenameur/probara/api/internal/services/import"
	incidentservice "github.com/yassinebenameur/probara/api/internal/services/incidents"
	locationnatsauthservice "github.com/yassinebenameur/probara/api/internal/services/locationnatsauth"
	locationservice "github.com/yassinebenameur/probara/api/internal/services/locations"
	maintenancewindowservice "github.com/yassinebenameur/probara/api/internal/services/maintenancewindows"
	mcpoauthservice "github.com/yassinebenameur/probara/api/internal/services/mcpoauth"
	meshservice "github.com/yassinebenameur/probara/api/internal/services/mesh"
	metricsqueryservice "github.com/yassinebenameur/probara/api/internal/services/metricsquery"
	monitorservice "github.com/yassinebenameur/probara/api/internal/services/monitors"
	notificationsettingsservice "github.com/yassinebenameur/probara/api/internal/services/notificationsettings"
	oidcauthservice "github.com/yassinebenameur/probara/api/internal/services/oidcauth"
	oidcmappingsservice "github.com/yassinebenameur/probara/api/internal/services/oidcmappings"
	otlpservice "github.com/yassinebenameur/probara/api/internal/services/otlp"
	pagesubscriberservice "github.com/yassinebenameur/probara/api/internal/services/pagesubscribers"
	pushservice "github.com/yassinebenameur/probara/api/internal/services/push"
	reportscheduleservice "github.com/yassinebenameur/probara/api/internal/services/reportschedules"
	resultservice "github.com/yassinebenameur/probara/api/internal/services/results"
	slaservice "github.com/yassinebenameur/probara/api/internal/services/slas"
	statuspagedomainservice "github.com/yassinebenameur/probara/api/internal/services/statuspagedomains"
	statuspageservice "github.com/yassinebenameur/probara/api/internal/services/statuspages"
	tenantservice "github.com/yassinebenameur/probara/api/internal/services/tenants"
	sharedanalytics "github.com/yassinebenameur/probara/shared/analytics"
	"github.com/yassinebenameur/probara/shared/bootstrap"
	"github.com/yassinebenameur/probara/shared/clientip"
	"github.com/yassinebenameur/probara/shared/config"
	"github.com/yassinebenameur/probara/shared/db"
	"github.com/yassinebenameur/probara/shared/logger"
	"github.com/yassinebenameur/probara/shared/metrics"
	"github.com/yassinebenameur/probara/shared/natsconn"
	"github.com/yassinebenameur/probara/shared/queue"
	"github.com/yassinebenameur/probara/shared/statusupdates"
)

// Server represents the API HTTP server
type Server struct {
	config             *config.APIConfig
	logger             *logger.Logger
	metrics            *metrics.Registry
	db                 *db.Client
	queue              *queue.Client
	http               *http.Server
	alertSubscriber    *alertservice.Subscriber
	statusPublisher    *statusupdates.Publisher
	auditRecorder      *auditservice.Recorder
	auditPruner        *auditservice.Pruner
	sessionPruner      *adminauthservice.SessionPruner
	reportRunner       *reportscheduleservice.Runner
	subscriberRunner   *pagesubscriberservice.Runner
	domainRunner       *statuspagedomainservice.Runner
	locationAuthorizer *locationnatsauthservice.Service
	locationAuth       *callout.AuthorizationService
	locationAuthConn   *nats.Conn
	locationAuthErr    error
	mcpErr             error
}

type monitorStatusNotifier struct {
	publisher *statusupdates.Publisher
}

func (n monitorStatusNotifier) PublishStatusUpdate(_ context.Context, monitorID, tenantID uuid.UUID) {
	if n.publisher == nil {
		return
	}
	_ = n.publisher.Publish(statusupdates.Event{
		Type:      "history_deleted",
		MonitorID: monitorID.String(),
		TenantID:  tenantID.String(),
		Timestamp: time.Now().UTC(),
	})
}

// NewServer creates a new API server
func NewServer(cfg *config.APIConfig, log *logger.Logger, metricsRegistry *metrics.Registry, dbClient *db.Client) *Server {
	r := chi.NewRouter()

	// Middleware chain
	r.Use(apimiddleware.RequestIDMiddleware)
	r.Use(apimiddleware.RecoveryMiddleware(log))
	r.Use(apimiddleware.LoggingMiddleware(log))
	r.Use(apimiddleware.MetricsMiddleware(cfg.ServiceName))
	// Client address for audit, session IPs and rate limits: forwarding
	// headers count only from TRUSTED_PROXY_CIDRS peers (shared/clientip).
	r.Use(clientip.NewResolver(cfg.TrustedProxyCIDRs).Middleware)
	r.Use(middleware.RequestID)
	r.Use(middleware.Recoverer)
	// Edge security (routes_edge.go): headers, CORS allowlist, anonymous rate limit.
	rateLimiter := useEdgeSecurity(r, cfg, log)

	// Health and metrics endpoints (no auth required)
	healthHandlers := NewHandlers(cfg, log, metricsRegistry, dbClient)
	r.Get("/healthz", healthHandlers.Healthz)
	r.Get("/readyz", healthHandlers.Readyz)
	r.Get("/metrics", metricsRegistry.Handler().ServeHTTP)

	// Static files for agent binaries (no auth required)
	// Serve from ./static directory
	staticDir := http.Dir("./static")
	r.Get("/static/*", func(w http.ResponseWriter, r *http.Request) {
		http.StripPrefix("/static/", http.FileServer(staticDir)).ServeHTTP(w, r)
	})

	// Encryption for sensitive alert channel config fields. Falls back to a
	// no-op encryptor in dev when PROBARA_SECRETS_KEY is not set — existing
	// plaintext rows still serve, but new writes will be stored unencrypted.
	secretsEncryptor, keyConfigured, err := bootstrap.PlatformEncryptor()
	if err != nil {
		log.WithError(err).Fatal("Invalid PROBARA_SECRETS_KEY")
	}
	if !keyConfigured {
		log.Warn("PROBARA_SECRETS_KEY not set; alert channel secrets will be stored unencrypted")
	}

	locationSvc := locationservice.NewService(dbClient)
	locationSvc.ConfigureEncryption(secretsEncryptor)
	locationSvc.ConfigureWorkerImage(cfg.LocationWorkerImage)
	locationSvc.ConfigureQueues(cfg.CheckJobStream, cfg.CheckJobSubject, cfg.CheckResultSubject)
	var locationAuthorizer *locationnatsauthservice.Service
	var locationAuthErr error
	if cfg.NATSLocationAuthIssuerSeed != "" {
		locationAuthorizer, locationAuthErr = locationnatsauthservice.New(
			cfg.NATSLocationAuthIssuerSeed,
			locationSvc,
			locationnatsauthservice.Options{
				CheckJobStream: cfg.CheckJobStream,
				ResultSubject:  cfg.CheckResultSubject,
			},
		)
	}

	// Status update publisher (optional)
	statusPublisher, err := statusupdates.NewPublisher(cfg.NATSURL)
	if err != nil {
		log.WithError(err).Warn("Failed to initialize status update publisher")
		statusPublisher = nil
	}

	// Check job publisher (optional, used by on-demand monitor runs)
	checkJobQueue, err := queue.NewClient(cfg.NATSURL)
	if err != nil {
		log.WithError(err).Warn("Failed to initialize NATS queue for on-demand monitor runs")
		checkJobQueue = nil
	}

	// Push service and handlers (created here to use in both public and authenticated routes)
	pushSvc := pushservice.NewService(dbClient.DB, statusPublisher)
	pushHandlers := pushhandlers.NewHandler(pushSvc, log, cfg.PublicBaseURL)
	// Push/agent staleness detection moved to the scheduler's absence
	// watchdog (S-F4, docs/state-semantics.md) — one advisory-locked detector
	// fleet-wide instead of one per API replica.
	alertHub := alertservice.NewHub()
	alertSubscriber := alertservice.NewSubscriber(checkJobQueue, alertHub, cfg, log)

	// Audit trail: async recorder + retention pruner (lifecycle on Server).
	auditRecorder := auditservice.NewRecorder(dbClient, log)
	auditPruner := auditservice.NewPruner(dbClient, log, cfg.AuditRetentionDays)
	sessionPruner := adminauthservice.NewSessionPruner(dbClient, log, time.Duration(cfg.AdminRefreshTTLDays)*24*time.Hour)
	auditSvc := auditservice.NewService(dbClient)

	// Push webhook endpoints (no auth - uses token in URL for authentication)
	mountPushWebhookRoutes(r, pushHandlers)

	// Emailed SLA report schedules and their runner (routes_reportschedules.go).
	reportScheduleHandlers, reportRunner := newReportSchedules(cfg, dbClient, auditRecorder, log)
	// Status-page email subscribers and their runner (routes_statuspage_subscribers.go).
	subscriberHandlers, subscriberRunner := newStatusPageSubscribers(cfg, dbClient, auditRecorder, statusPublisher, log)

	// Status page custom domains and their re-verification runner (routes_statuspage_domains.go).
	domainHandlers, domainRunner := newStatusPageDomains(cfg, dbClient, statusPublisher, auditRecorder, log)

	// MCP: OAuth authorization server discovery at the well-known paths
	// clients probe (path insertion and appending, OAuth and OpenID names).
	// Which browser origins may write with the session cookie (CSRF;
	// middleware/origin.go): the auth middleware, sign-in/refresh/sign-out and
	// OAuth consent share it.
	origins := apimiddleware.NewOriginPolicy(cfg.AppBaseURL, cfg.PublicBaseURL, cfg.AllowedOrigins, cfg.TrustedProxyCIDRs, log)
	authMiddleware := apimiddleware.AuthMiddleware(dbClient, log, cfg.AdminJWTSecret, origins)
	authMiddleware = rateLimiter.Authenticate(authMiddleware) // per-credential rate limit (routes_edge.go)
	oauthHandlers := oauthhandlers.NewHandlers(mcpoauthservice.NewService(dbClient), log, auditRecorder, cfg.PublicBaseURL, cfg.AppBaseURL).WithOriginPolicy(origins)
	mcpHandler := mcpserver.NewHandler(log, oauthHandlers.ResourceMetadataURL)
	mountOAuthDiscoveryRoutes(r, oauthHandlers)

	// Kubernetes discovery collector config and snapshot upload: no session
	// or API key, authenticated by the integration-scoped collector token.
	discoveryHandlers := &discoveryhandlers.Handlers{Service: discoveryservice.New(dbClient), Log: log, Audit: auditRecorder}
	r.Route("/api/v1/discovery-collectors", discoveryHandlers.CollectorRoutes)

	// API v1 routes
	r.Route("/api/v1", func(r chi.Router) {
		// MCP endpoint: bearer credentials only (API key or MCP OAuth
		// token). It sits outside the protected group because the outer
		// request is not itself a write: every tool call is dispatched as
		// its own REST request through the full middleware chain.
		r.With(oauthhandlers.PublicCORS).Handle("/mcp", mcpHandler.Protect(authMiddleware))

		// MCP OAuth authorization server.
		mountOAuthRoutes(r, oauthHandlers, authMiddleware)

		adminUsersSvc := adminusersservice.NewService(dbClient, cfg.AdminBcryptCost)
		adminUsersSvc.ConfigureSetupCode(cfg.BootstrapSetupCode != "")
		adminUsersHandlers := userhandlers.NewHandlers(adminUsersSvc, log).WithAudit(auditRecorder).WithSetupCode(cfg.BootstrapSetupCode)

		// Auth endpoints (no auth required)
		authService := adminauthservice.NewService(dbClient, cfg.AdminBcryptCost)
		oidcService := oidcauthservice.NewService(cfg.OIDC, dbClient, log)
		oidcService.ConfigureSetupCode(cfg.BootstrapSetupCode != "")
		authHandlers := authhandlers.NewHandlers(authService, cfg, log, auditRecorder).WithOIDC(oidcService)
		mountAuthRoutes(r, authHandlers, adminUsersHandlers, origins)
		// Sign-in lockout and sessions: superadmin unlock and user sessions
		// (handlers/users/security.go), the signed-in user's own sessions
		// (routes_account.go).
		adminUsersHandlers.WithAccountSecurity(authService)
		// Invites, resets, email change and two-factor (routes_account.go).
		accountMailer := wireAccountSecurity(cfg, log, authService, secretsEncryptor, keyConfigured, authHandlers, adminUsersHandlers, oidcService)
		mountAccountRoutes(r, authMiddleware, authService, accountMailer, log, auditRecorder)

		mountAlertActionRoutes(r, dbClient, alertHub, auditRecorder, log) // signed acknowledge links (routes_alertactions.go)
		mountReportUnsubscribeRoutes(r, reportScheduleHandlers)           // signed unsubscribe links of report emails
		mountStatusPageSubscriberPublicRoutes(r, subscriberHandlers)      // status-page subscribe forward and subscriber mail links

		// Protected API routes
		r.Route("/", func(r chi.Router) {
			// Apply auth middleware to all API routes
			r.Use(authMiddleware)
			// Audit wraps the write gate so denied mutations are recorded too
			// (RequireWrite 403s surface as outcome=denied).
			r.Use(apimiddleware.AuditMutations(auditRecorder))
			// Viewers and read-scope API keys are blocked from mutations here.
			r.Use(apimiddleware.RequireWrite)

			// Effective identity of the current credential (cookie or API key).
			// Lives at /auth-context (not /auth/context) because the outer
			// unauthenticated /auth subrouter shadows that subtree.
			r.Get("/auth-context", authHandlers.AuthContext)
			mountOpenAPIRoute(r, mcpHandler) // GET /openapi.json (routes_openapi.go)

			// Agent service and handlers (needed by monitors route)
			agentService := agentservice.NewService(dbClient.DB)
			agentHandlers := agenthandlers.NewHandler(agentService, log, cfg.PublicBaseURL)

			// OTLP metrics ingest (OTel collector push for agent monitors)
			otlpService := otlpservice.NewService(dbClient.DB, statusPublisher, cfg.OTLPMaxSeriesPerMonitor, cfg.OTLPMonitorRatePerMin)
			otlpHandlers := otlphandlers.NewHandler(otlpService, log)

			// Metric store read access for the UI (series discovery + range queries)
			metricsQueryService := metricsqueryservice.NewService(dbClient.DB)
			metricsQueryHandlers := metricsqueryhandlers.NewHandler(metricsQueryService, log)

			// Workspace enablement and installation-owned local service status.
			aiSettingsSvc := aisettingsservice.NewService(dbClient, cfg.LocalAI)

			// AI dependency suggestions (co-firing alerts -> proposed edges)
			depSuggestSvc := depsuggestservice.NewService(dbClient, aiSettingsSvc)
			depSuggestHdlrs := depsuggesthandlers.NewHandlers(depSuggestSvc, log)
			// Operator verdicts on AI output (writes: NOT in postReadPaths) and
			// their training export. No model call, so local AI may be off.
			aiLabelHdlrs := ailabelshandlers.NewHandlers(ailabelsservice.NewService(dbClient, depSuggestSvc), log)
			aiSettingsHdlrs := aisettingshandlers.NewHandlers(aiSettingsSvc, log)
			mountAISettingsRoutes(r, aiSettingsHdlrs)

			// Incident service and handlers
			incidentService := incidentservice.NewService(dbClient, statusPublisher)
			incidentHandlers := incidenthandlers.NewHandlers(incidentService, log)
			// AI root cause analysis: enqueue jobs onto the AI_RCA subject. The
			// feature uses shared installation/workspace enablement.
			incidentHandlers.ConfigureAIAnalysis(checkJobQueue, cfg.AIRCASubject, aiSettingsSvc)

			// Alert service and handlers (shared across alerts + dashboard routes)
			alertSvc := alertservice.NewService(dbClient, incidentService)
			analyticsRepo := sharedanalytics.NewRepository(dbClient)
			alertHandlers := alerthandlers.NewHandlers(alertSvc, alertHub, log).WithAudit(auditRecorder)

			// Tenant service (constructed early so dashboardSvc can read group tags)
			tenantSvc := tenantservice.NewService(dbClient)

			// Dashboard service and handlers
			dashboardSvc := dashboardservice.NewService(dbClient, alertSvc, analyticsRepo, tenantSvc, log)
			dashboardHandlers := dashboardhandlers.NewHandlers(dashboardSvc, log)

			// Monitor services
			groupSvc := groupservice.NewService(dbClient)
			monitorService := monitorservice.NewService(monitorservice.NewPostgresRepository(dbClient))
			monitorService.ConfigureHistoryDependencies(groupSvc, monitorStatusNotifier{publisher: statusPublisher})
			monitorService.ConfigureEncryption(secretsEncryptor)
			monitorService.ConfigureVersionLog(log)
			resultSvc := resultservice.NewService(dbClient, groupSvc, analyticsRepo)
			monitorHandlers := monitorhandlers.NewHandlers(monitorService, groupSvc, resultSvc, log, cfg.SyntheticArtifactsDir)
			monitorHandlers.ConfigureCheckJobs(checkJobQueue, cfg.CheckJobSubject)
			monitorHandlers.ConfigureLocationSecurity(locationSvc)
			monitorHandlers.ConfigureDependencies(depservice.NewService(dbClient))

			// Import service and handlers
			importSvc := importservice.NewService(dbClient, monitorService, groupSvc)
			importHdlrs := importhandlers.NewHandlers(importSvc, log)
			importHdlrs.ConfigureAudit(auditRecorder)

			// Private locations (remote worker deployments)
			locationHandlers := locationhandlers.NewHandlers(locationSvc, cfg.PublicNATSURL, log)
			mountLocationRoutes(r, locationHandlers)

			// Inter-location connectivity mesh
			meshSvc := meshservice.NewService(dbClient, cfg.MeshProbeIntervalSeconds)
			meshHdlrs := meshhandlers.NewHandlers(meshSvc, nil, cfg.MeshProbeTimeoutSeconds, log)
			if checkJobQueue != nil {
				meshHdlrs = meshhandlers.NewHandlers(meshSvc, checkJobQueue, cfg.MeshProbeTimeoutSeconds, log)
			}
			mountMeshRoutes(r, meshHdlrs)

			// Kubernetes discovery, operator side: integrations, coverage,
			// approval and links. The collector side is mounted outside auth
			// above (discovery-collectors).
			r.Route("/discovery", discoveryHandlers.Routes)

			// SLAs and their reports (live, issued, exported)
			slaHandlers := &slahandlers.Handlers{Service: slaservice.NewService(dbClient, analyticsRepo, cfg.LocalAI.Disabled || !cfg.AITriageEnabled), Log: log}
			r.Route("/slas", slaHandlers.Routes)
			r.Route("/sla-reports", slaHandlers.ReportRoutes)
			mountReportScheduleRoutes(r, reportScheduleHandlers)

			// Maintenance windows
			maintenanceService := maintenancewindowservice.NewService(dbClient)
			maintenanceHandlers := maintenancewindowhandlers.NewHandlers(maintenanceService, log)
			mountMaintenanceWindowRoutes(r, maintenanceHandlers)

			mountMonitorRoutes(r, monitorHandlers, importHdlrs, depSuggestHdlrs, aiLabelHdlrs, metricsQueryHandlers, agentHandlers, pushHandlers, maintenanceHandlers)
			mountInventoryRoutes(r, dbClient, log) // certificate and domain inventory (routes_inventory.go)

			// Legacy custom-agent push — retired 2026-11-18, superseded by
			// OTLP below. A 410 tombstone that names the successor.
			r.Post("/agent/metrics", agentHandlers.HandleLegacyMetricsGone)

			// OTLP/HTTP metrics export. The path ends in /v1/metrics because
			// the collector's otlphttp exporter appends it: its config is
			// just `endpoint: <base>/api/v1/otlp`.
			r.Post("/otlp/v1/metrics", otlpHandlers.HandleExportMetrics)

			// Dashboard
			mountDashboardRoutes(r, dashboardHandlers)

			// Alerts
			mountAlertRoutes(r, alertHandlers, aiLabelHdlrs)

			// Incidents
			mountIncidentRoutes(r, incidentHandlers, aiLabelHdlrs)

			// AI label training export (tenant admins and superadmins only).
			mountAILabelRoutes(r, aiLabelHdlrs)

			// Alert policies — retired; all endpoints return 410 Gone.
			// Use /notification-settings instead.
			mountRetiredAlertPolicyRoutes(r)

			// Alert channels
			alertChannelService := alertchannelservice.NewService(dbClient, secretsEncryptor).WithLogger(log)
			alertChannelHandlers := alertchannelhandlers.NewHandlers(alertChannelService, log)
			mountAlertChannelRoutes(r, alertChannelHandlers)
			mountDeliveryRoutes(r, dbClient, log) // notification delivery history (routes_deliveries.go)

			// Notification settings (workspace default routing, reminders, auto-incident)
			notificationSettingsSvc := notificationsettingsservice.NewService(dbClient)
			notificationSettingsHdlrs := notificationsettingshandlers.NewHandlers(notificationSettingsSvc, log)
			mountNotificationSettingsRoutes(r, notificationSettingsHdlrs)

			// API keys
			apiKeyService := apikeyservice.NewService(dbClient)
			apiKeyHandlers := apikeyhandlers.NewHandlers(apiKeyService, log).WithAudit(auditRecorder)
			mountAPIKeyRoutes(r, apiKeyHandlers)

			// Status pages
			statusPageService := statuspageservice.NewService(dbClient, statusPublisher)
			statusPageService.ConfigureSubscriberMail(subscriberHandlers.Service.SubscriptionProblems)
			statusPageHandlers := statuspagehandlers.NewHandlers(statusPageService, log)
			mountStatusPageRoutes(r, statusPageHandlers, subscriberHandlers.Routes)
			mountStatusPageDomainRoutes(r, domainHandlers)

			// Tenants (membership-filtered for members, all for superadmins)
			tenantHandlers := tenanthandlers.NewHandlers(tenantSvc, log)
			mountTenantRoutes(r, tenantHandlers, newWorkspaceHandlers(tenantSvc, cfg, auditRecorder, log))

			// Audit log (tenant admins and superadmins)
			auditHandlers := audithandlers.NewHandlers(auditSvc, log)
			mountAuditLogRoutes(r, auditHandlers)

			// Users (superadmin only)
			mountUserRoutes(r, adminUsersHandlers)

			// OIDC group→role mappings (superadmin only)
			oidcMappingHandlers := oidcmappinghandlers.NewHandlers(oidcmappingsservice.NewService(dbClient), cfg.OIDC, log)
			mountOIDCMappingRoutes(r, oidcMappingHandlers)
		})
	})

	// Resolve the MCP tool catalog against the finished router: a tool whose
	// route is gone is a startup error, never a tool that always 404s.
	mcpErr := mcpHandler.Bind(r, mcpHandler.Extras())

	httpServer := &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.HTTPPort),
		Handler:      r,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 0,
		IdleTimeout:  60 * time.Second,
	}

	return &Server{
		config:             cfg,
		logger:             log,
		metrics:            metricsRegistry,
		db:                 dbClient,
		queue:              checkJobQueue,
		http:               httpServer,
		alertSubscriber:    alertSubscriber,
		statusPublisher:    statusPublisher,
		auditRecorder:      auditRecorder,
		auditPruner:        auditPruner,
		sessionPruner:      sessionPruner,
		reportRunner:       reportRunner,
		subscriberRunner:   subscriberRunner,
		domainRunner:       domainRunner,
		locationAuthorizer: locationAuthorizer,
		locationAuthErr:    locationAuthErr,
		mcpErr:             mcpErr,
	}
}

// Start starts the HTTP server
func (s *Server) Start() error {
	s.logger.WithFields(map[string]interface{}{
		"port": s.config.HTTPPort,
	}).Info("Starting HTTP server")
	if s.locationAuthErr != nil {
		return fmt.Errorf("configure NATS location authorization: %w", s.locationAuthErr)
	}
	if s.mcpErr != nil {
		return fmt.Errorf("configure MCP server: %w", s.mcpErr)
	}
	if s.locationAuthorizer != nil {
		nc, err := natsconn.Connect(s.config.NATSURL)
		if err != nil {
			return fmt.Errorf("connect NATS location authorization service: %w", err)
		}
		auth, err := s.locationAuthorizer.Start(nc)
		if err != nil {
			nc.Close()
			return fmt.Errorf("start NATS location authorization service: %w", err)
		}
		s.locationAuthConn = nc
		s.locationAuth = auth
		s.logger.WithFields(map[string]interface{}{"nats_address": natsconn.Address(nc)}).
			Info("NATS location authorization service started")
	}

	if s.alertSubscriber != nil {
		if err := s.alertSubscriber.Start(context.Background()); err != nil {
			return fmt.Errorf("start alert subscriber: %w", err)
		}
	}
	if s.auditRecorder != nil {
		s.auditRecorder.Start()
	}
	if s.auditPruner != nil {
		s.auditPruner.Start()
	}
	if s.sessionPruner != nil {
		s.sessionPruner.Start()
	}
	if s.reportRunner != nil {
		s.reportRunner.Start()
	}
	if s.subscriberRunner != nil {
		s.subscriberRunner.Start()
	}
	if s.domainRunner != nil {
		s.domainRunner.Start()
	}

	return s.http.ListenAndServe()
}

// Shutdown gracefully shuts down the server
func (s *Server) Shutdown(ctx context.Context) error {
	s.logger.Info("Shutting down HTTP server")
	if s.locationAuth != nil {
		if err := s.locationAuth.Stop(); err != nil {
			s.logger.WithError(err).Warn("Failed to stop NATS location authorization service")
		}
	}
	if s.locationAuthConn != nil {
		s.locationAuthConn.Close()
	}
	if s.alertSubscriber != nil {
		s.alertSubscriber.Stop()
	}
	// Before the audit recorder: a period claimed during shutdown still
	// records its send event.
	if s.reportRunner != nil {
		s.reportRunner.Stop()
	}
	if s.subscriberRunner != nil {
		s.subscriberRunner.Stop()
	}
	if s.domainRunner != nil {
		s.domainRunner.Stop()
	}
	if s.auditRecorder != nil {
		s.auditRecorder.Stop()
	}
	if s.auditPruner != nil {
		s.auditPruner.Stop()
	}
	if s.sessionPruner != nil {
		s.sessionPruner.Stop()
	}
	if s.statusPublisher != nil {
		s.statusPublisher.Close()
	}
	if s.queue != nil {
		s.queue.Close()
	}
	return s.http.Shutdown(ctx)
}

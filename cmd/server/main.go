// Command server is the API composition root: it constructs all
// dependencies explicitly (no DI framework, PRD 27.4) and starts the HTTP
// server with REST, WebSocket, and MCP Streamable HTTP endpoints.
package main

import (
	"context"
	"fmt"
	"log/slog"
	nethttp "net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	appactivity "github.com/kanbanos/platform/internal/application/activity"
	appagent "github.com/kanbanos/platform/internal/application/agent"
	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	appanalytics "github.com/kanbanos/platform/internal/application/analytics"
	appaudit "github.com/kanbanos/platform/internal/application/audit"
	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appboard "github.com/kanbanos/platform/internal/application/board"
	appconfig "github.com/kanbanos/platform/internal/application/configuration"
	appcycle "github.com/kanbanos/platform/internal/application/cycle"
	appentity "github.com/kanbanos/platform/internal/application/entity"
	"github.com/kanbanos/platform/internal/application/eventsteps"
	appfeatureflag "github.com/kanbanos/platform/internal/application/featureflag"
	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	appsearch "github.com/kanbanos/platform/internal/application/search"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	apptask "github.com/kanbanos/platform/internal/application/task"
	apptenant "github.com/kanbanos/platform/internal/application/tenant"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/infrastructure/storage"
	"github.com/kanbanos/platform/internal/shared/agentsocket"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/observability"
	"github.com/kanbanos/platform/internal/transport/http"
	"github.com/kanbanos/platform/internal/transport/limits"
	mcpserver "github.com/kanbanos/platform/internal/transport/mcp"
	"github.com/kanbanos/platform/internal/transport/pprof"
	"github.com/kanbanos/platform/internal/transport/websocket"
)

// config carries runtime configuration (environment variables, PRD 4.1).
type config struct {
	HTTPAddr                   string
	DatabaseURL                string
	AuthSecret                 string
	MCPEnabled                 bool
	MCPAddr                    string
	MetricsAddr                string
	PProfAddr                  string
	LogLevel                   string
	Storage                    storage.Config
	AttachmentTenantQuotaBytes int64
	MaxAttachmentsPerTask      int
	Email                      appnotification.EmailConfig
}

func loadConfig() config {
	cfg := config{
		HTTPAddr:    envOr("HTTP_ADDR", ":8080"),
		DatabaseURL: envOr("DATABASE_URL", "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable"),
		AuthSecret:  envOr("AUTH_SECRET", ""),
		MCPEnabled:  envOr("MCP_HTTP_ENABLED", "false") == "true",
		MCPAddr:     envOr("MCP_HTTP_ADDR", ":8081"),
		MetricsAddr: envOr("METRICS_ADDR", ":9090"),
		PProfAddr:   envOr("PPROF_ADDR", "off"),
		LogLevel:    envOr("LOG_LEVEL", "info"),
		Storage: storage.Config{
			Driver:   envOr("STORAGE_DRIVER", storage.DriverLocal),
			LocalDir: envOr("STORAGE_LOCAL_DIR", "./data/attachments"),
			S3: storage.S3Config{
				Endpoint:  os.Getenv("S3_ENDPOINT"),
				Bucket:    os.Getenv("S3_BUCKET"),
				Region:    os.Getenv("S3_REGION"),
				AccessKey: os.Getenv("S3_ACCESS_KEY"),
				SecretKey: os.Getenv("S3_SECRET_KEY"),
			},
		},
		AttachmentTenantQuotaBytes: envInt64("STORAGE_TENANT_QUOTA_BYTES", 0),
		MaxAttachmentsPerTask:      envInt("STORAGE_MAX_ATTACHMENTS_PER_TASK", 50),
	}
	if cfg.AuthSecret == "" {
		fmt.Fprintln(os.Stderr, "AUTH_SECRET must be set (see .env.example)")
		os.Exit(1)
	}
	emailCfg, err := appnotification.EmailConfigFromEnv(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid email configuration: "+err.Error())
		os.Exit(1)
	}
	cfg.Email = emailCfg
	return cfg
}

// listenChannels are the PostgreSQL channels this process waits on. They all
// share the one listener connection created in main.
var listenChannels = []string{postgres.ReadLimitsChannel, postgres.EventsChannel, postgres.NotificationsChannel, postgres.AgentMessagesChannel, postgres.ReadScopesChannel}

func main() {
	cfg := loadConfig()
	logger := newLogger(cfg.LogLevel)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := postgres.OpenFromEnv(ctx, cfg.DatabaseURL, 5*time.Second, logger)
	if err != nil {
		logger.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer store.Close()
	logger.Info("database connected")
	// Most of the board works without some table, and this process is the one
	// that can tell people about it, so it starts (see handleHealth).
	missing, err := store.MissingSchema(ctx)
	if err != nil || len(missing) > 0 {
		logger.Error(postgres.SchemaAdvice, "missing", missing, "error", err)
	}
	readLimits, err := store.NewReadLimits(ctx, logger)
	if err != nil {
		logger.Error("read limits", "error", err)
		os.Exit(1)
	}

	// Observability: Prometheus metrics on METRICS_ADDR and OTLP tracing
	// when OTEL_EXPORTER_OTLP_ENDPOINT is set (no-op otherwise).
	metrics := observability.NewMetrics()
	metrics.SetDBPoolCollector(func() observability.DBPoolStats { return store.PoolStat() })
	tracer := observability.TracerFromEnv("kanbanos-server")
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tracer.Shutdown(shutdownCtx)
	}()
	if cfg.MetricsAddr != "" && cfg.MetricsAddr != "off" {
		logger.Info("metrics listening", "addr", cfg.MetricsAddr)
	}
	go func() {
		if err := metrics.Serve(ctx, cfg.MetricsAddr); err != nil && ctx.Err() == nil {
			logger.Error("metrics server failed", "error", err)
		}
	}()

	// Repositories.
	tenantRepo := postgres.NewTenantRepo(store)
	identityRepo := postgres.NewIdentityRepo(store)
	policyRepo := postgres.NewPolicyRepo(store)
	configRepo := postgres.NewConfigRepo(store)
	hierarchyRepo := postgres.NewHierarchyRepo(store)
	workflowRepo := postgres.NewWorkflowRepo(store)
	taskRepo := postgres.NewTaskRepo(store)
	taskTypeRepo := postgres.NewTaskTypeRepo(store)
	boardRepo := postgres.NewBoardRepo(store)
	cycleRepo := postgres.NewCycleRepo(store)
	tagRepo := postgres.NewTagRepo(store)
	entityRepo := postgres.NewEntityRepo(store)
	agentRepo := postgres.NewAgentRepo(store)
	agentEventRepo := postgres.NewAgentEventRepo(store)
	activityRepo := postgres.NewActivityRepo(store)
	analyticsRepo := postgres.NewAnalyticsRepo(store)
	automationRepo := postgres.NewAutomationRepo(store)
	notificationRepo := postgres.NewNotificationRepo(store)
	auditRepo := postgres.NewAuditRepo(store)

	// Cross-cutting adapters.
	events := postgres.NewOutboxPublisher(store)
	blobStore, err := storage.New(cfg.Storage)
	if err != nil {
		logger.Error("attachment storage init failed", "error", err)
		os.Exit(1)
	}

	// Services (explicit constructor injection).
	policySvc := apppolicy.NewService(policyRepo, apppolicy.WithReadLimits(readLimits))
	auditService := appaudit.NewService(auditRepo, policySvc)
	tenantSvc := apptenant.NewService(tenantRepo, policySvc)
	readingSvc := apptenant.NewReading(tenantRepo, policySvc, auditService)
	identitySvc := appidentity.NewService(identityRepo, policySvc)
	// Email routing needs a recipient address; identities without one are
	// simply skipped. This lookup is internal, not an API permission check.
	emailResolver := func(ctx context.Context, tenantID, identityID string) (string, error) {
		idn, err := identitySvc.GetIdentity(ctx, tenantID, identityID)
		if err != nil {
			if apperrors.Is(err, apperrors.CodeNotFound) {
				return "", nil
			}
			return "", err
		}
		return idn.Email, nil
	}
	configSvc := appconfig.NewService(configRepo, policySvc)
	hierarchySvc := apphierarchy.NewService(hierarchyRepo, policySvc, events)
	workflowSvc := appworkflow.NewService(workflowRepo)
	taskTypeSvc := apptask.NewTaskTypeService(taskTypeRepo, policySvc)
	taskSvc := apptask.NewService(taskRepo, workflowSvc, taskTypeSvc, policySvc, events, store, identitySvc,
		apptask.WithBlobStore(blobStore), apptask.WithAttachmentStore(taskRepo),
		apptask.WithAttachmentLimits(apptask.AttachmentLimits{
			TenantQuotaBytes: cfg.AttachmentTenantQuotaBytes,
			MaxPerTask:       cfg.MaxAttachmentsPerTask,
		}),
		apptask.WithVersionStore(postgres.NewTaskVersionRepo(store)))
	boardSvc := appboard.NewService(boardRepo, taskSvc, workflowSvc, policySvc)
	cycleSvc := appcycle.NewService(cycleRepo, boardSvc, workflowSvc, policySvc)
	tagSvc := apptag.NewService(tagRepo, policySvc, taskSvc)
	entitySvc := appentity.NewService(entityRepo, policySvc)
	featureFlagSvc := appfeatureflag.NewService(postgres.NewFeatureFlagRepo(store), policySvc)
	agentSvc := appagent.NewService(agentRepo, taskSvc, taskTypeSvc, identitySvc, policySvc, events, store,
		appagent.WithTaskFiler(taskSvc), appagent.WithBoardReader(boardSvc))
	agentEventSvc := appagentevents.NewService(agentEventRepo, policySvc)
	listener := store.NewListener(logger, listenChannels...)
	agentMessageSvc := appagentmsg.NewService(postgres.NewAgentMessageRepo(store), policySvc, taskSvc, cfg.AuthSecret, appagentmsg.Options{
		Limits: appagentmsg.LimitsFromEnv(), Wakeups: listener.AgentMessageWakeups, Stopping: ctx.Done(),
	})
	if sockets, err := agentsocket.FromEnv(os.Getenv); err != nil {
		logger.Error("socket delivery is off: invalid configuration", "error", err)
	} else if sockets != nil {
		agentEventSvc.EnableSocketDelivery(appagentevents.SocketDelivery{Check: sockets.Check, MasterSecret: cfg.AuthSecret})
	}
	activitySvc := appactivity.NewService(activityRepo, policySvc)
	analyticsSvc := appanalytics.NewService(analyticsRepo, policySvc)
	automationSvc := appautomation.NewService(automationRepo, policySvc, nil) // executor wired below
	notificationSvc := appnotification.NewService(notificationRepo, policySvc,
		appnotification.WithEmailConfig(cfg.Email),
		appnotification.WithEmailResolver(emailResolver),
		appnotification.WithTaskWatchers(taskRepo),
		appnotification.WithCards(taskRepo))
	taskSvc.SetNotifier(notificationSvc) // post-transition notify actions
	searchSvc := appsearch.NewService(searchAdapters{
		tasks:    taskSvc,
		entities: entitySvc,
		nodes:    hierarchySvc,
		boards:   boardSvc,
	})
	savedSearchSvc := appsearch.NewSavedService(postgres.NewSavedSearchRepo(store))

	// Configuration publication hooks materialize published documents into
	// engine runtime tables (PRD 8.2); validators are domain-specific (8.5).
	wireConfigurationEngine(configSvc, hierarchySvc, workflowSvc, taskTypeSvc)

	// Retries and replays run through the same executor as the worker, but as
	// the caller: taskSvc and tagSvc check the caller's permissions.
	executor := appautomation.NewExecutor(taskSvc, tagSvc, notificationSvc, identitySvc,
		appagent.NewAssignCheck(agentRepo, taskTypeSvc), policySvc)
	automationSvc = appautomation.NewService(automationRepo, policySvc, executor).WithAlerts(notificationSvc).
		WithBoardLoads(appboard.NewLoadReader(boardRepo, taskRepo))

	go readLimits.Run(ctx, listener.Subscribe(postgres.ReadLimitsChannel, nil).C())
	go listener.Run(ctx)

	// WebSocket hub: tails the event log and the notifications table.
	hub := websocket.NewHub(logger, cfg.AuthSecret, identitySvc, store, policySvc)
	readScopes := listener.Subscribe(postgres.ReadScopesChannel, nil)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-readScopes.C():
				hub.ReloadScopes()
			}
		}
	}()
	go hub.Run(ctx, listener.Subscribe(postgres.EventsChannel, nil).C(),
		listener.Subscribe(postgres.NotificationsChannel, nil).C())

	// HTTP server.
	httpLimits := limits.FromEnv(logger)
	srv := http.NewServer(http.Config{AuthSecret: cfg.AuthSecret, Metrics: metrics, Tracer: tracer, TransferTimeout: httpLimits.Transfer}, http.ServerDeps{
		Logger: logger, Tenants: tenantSvc, Reading: readingSvc, Identities: identitySvc, Configs: configSvc,
		Hierarchy: hierarchySvc, Workflows: workflowSvc, TaskTypes: taskTypeSvc, Tasks: taskSvc,
		Boards: boardSvc, Cycles: cycleSvc, Tags: tagSvc, Entities: entitySvc, FeatureFlags: featureFlagSvc, Agents: agentSvc, AgentEvents: agentEventSvc, EventSteps: eventsteps.NewService(postgres.NewEventStepRepo(store), policySvc), AgentMessages: agentMessageSvc, Activity: activitySvc, Analytics: analyticsSvc,
		Automations: automationSvc, Notifications: notificationSvc, Audit: auditService,
		Search: searchSvc, SavedSearches: savedSearchSvc, Policies: policySvc, Store: store, Hub: hub,
	})

	// MCP Streamable HTTP endpoint (PRD 19.2 remote deployments).
	rateLimiter := mcpserver.NewRateLimiter(mcpserver.RateLimitConfigFromEnv(), metrics)
	mcpSrv := mcpserver.NewServer(mcpserver.Deps{
		Logger:      logger,
		Secret:      cfg.AuthSecret,
		Identities:  identitySvc,
		RateLimiter: rateLimiter,
		Tools: mcpserver.BuildTools(mcpserver.ToolDeps{
			Tenants: tenantSvc, Identities: identitySvc, Hierarchy: hierarchySvc,
			Boards: boardSvc, Workflows: workflowSvc, Tasks: taskSvc,
			TaskTypes: taskTypeSvc, Agents: agentSvc, Search: searchSvc, Messages: agentMessageSvc,
			Notifications: notificationSvc, AgentEvents: agentEventSvc,
		}),
		Resources: mcpserver.StaticResources(),
		Prompts:   mcpserver.BuildPrompts(),
		Recorder:  newMCPRecorder(store),
		Metrics:   metrics,
		Tracer:    tracer,
		ToolsDeps: mcpserver.ToolDeps{
			Tenants: tenantSvc, Identities: identitySvc, Hierarchy: hierarchySvc,
			Boards: boardSvc, Workflows: workflowSvc, Tasks: taskSvc,
			TaskTypes: taskTypeSvc, Agents: agentSvc, Search: searchSvc, Messages: agentMessageSvc,
			Notifications: notificationSvc, AgentEvents: agentEventSvc,
		},
	})

	mux := nethttp.NewServeMux()
	mux.Handle("/", srv.Handler())
	if cfg.MCPEnabled {
		mcpMux := nethttp.NewServeMux()
		mcpMux.Handle("/mcp", mcpSrv.StreamableHTTPHandler())
		var mcpHandler nethttp.Handler = mcpMux
		mcpHandler = metrics.Middleware(mcpHandler)
		mcpHandler = tracer.Middleware(mcpHandler)
		go func() {
			logger.Info("mcp http listening", "addr", cfg.MCPAddr)
			if err := httpLimits.Server(cfg.MCPAddr, mcpHandler).ListenAndServe(); err != nil {
				logger.Error("mcp http server failed", "error", err)
			}
		}()
	}

	// Profiling on a separate debug listener, never the public API port.
	// Off by default; every request is authenticated and tenant-admin only.
	var pprofServer *nethttp.Server
	if cfg.PProfAddr != "" && cfg.PProfAddr != "off" {
		// No write timeout: a CPU profile takes as long as it is asked to.
		pprofServer = &nethttp.Server{Addr: cfg.PProfAddr, ReadHeaderTimeout: httpLimits.ReadHeader, IdleTimeout: httpLimits.Idle, Handler: pprof.Handler(pprof.Config{
			AuthSecret:  cfg.AuthSecret,
			Enforcer:    policySvc,
			Credentials: identitySvc,
		})}
		go func() {
			logger.Info("pprof debug listening (tenant-admin only)", "addr", cfg.PProfAddr)
			if err := pprofServer.ListenAndServe(); err != nil && err != nethttp.ErrServerClosed {
				logger.Error("pprof debug server failed", "error", err)
			}
		}()
	}

	httpServer := httpLimits.Server(cfg.HTTPAddr, mux)
	go func() {
		logger.Info("http listening", "addr", cfg.HTTPAddr)
		if err := httpServer.ListenAndServe(); err != nil && err != nethttp.ErrServerClosed {
			logger.Error("http server failed", "error", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Hijacked WebSocket connections are not covered by httpServer.Shutdown.
	if err := hub.Shutdown(shutdownCtx); err != nil {
		logger.Warn("websocket connections did not close in time", "error", err)
	}
	_ = httpServer.Shutdown(shutdownCtx)
	if pprofServer != nil {
		_ = pprofServer.Shutdown(shutdownCtx)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// envInt64 reads a non-negative integer setting, falling back to def when it
// is unset or invalid.
func envInt64(key string, def int64) int64 {
	raw := os.Getenv(key)
	if raw == "" {
		return def
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v < 0 {
		return def
	}
	return v
}

func envInt(key string, def int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 {
		return def
	}
	return v
}

func newLogger(level string) *slog.Logger {
	var lv slog.Level
	switch level {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	default:
		lv = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lv}))
}

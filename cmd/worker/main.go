// Command worker runs background jobs (PRD 27.8): domain event
// consumption (automation + notifications), scheduled due-date checks,
// and webhook delivery placeholders. Long-running work never executes
// inside HTTP handlers.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appboard "github.com/kanbanos/platform/internal/application/board"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/infrastructure/storage"
	"github.com/kanbanos/platform/internal/shared/agentsocket"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/observability"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	databaseURL := envOr("DATABASE_URL", "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable")
	pollInterval := durationFromEnv(logger, "WORKER_POLL_INTERVAL", 2*time.Second)
	messageRetention := durationFromEnv(logger, "AGENT_MESSAGE_RETENTION", 24*time.Hour)
	routingRetention := durationFromEnv(logger, "AUTOMATION_ROUTING_RETENTION", 90*24*time.Hour)

	retainDeliveries, err := deliveryRetention(os.Getenv("DELIVERY_RETENTION"))
	if err != nil {
		logger.Error("invalid DELIVERY_RETENTION", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := postgres.OpenFromEnv(ctx, databaseURL, time.Minute, logger)
	if err != nil {
		logger.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer store.Close()
	readLimits, err := store.NewReadLimits(ctx, logger)
	if err != nil {
		logger.Error("read limits", "error", err)
		os.Exit(1)
	}

	// Observability: per-process metrics on METRICS_ADDR (compose gives the
	// worker its own network namespace) and optional OTLP tracing.
	metrics := observability.NewMetrics()
	metrics.SetDBPoolCollector(func() observability.DBPoolStats { return store.PoolStat() })
	tracer := observability.TracerFromEnv("kanbanos-worker")
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tracer.Shutdown(shutdownCtx)
	}()
	go func() {
		if err := metrics.Serve(ctx, envOr("METRICS_ADDR", ":9090")); err != nil && ctx.Err() == nil {
			logger.Error("metrics server failed", "error", err)
		}
	}()

	automationRepo := postgres.NewAutomationRepo(store)
	notificationRepo := postgres.NewNotificationRepo(store)
	tagRepo := postgres.NewTagRepo(store)
	agentMessageRepo := postgres.NewAgentMessageRepo(store)
	agentEventRepo := postgres.NewAgentEventRepo(store)
	taskRepo := postgres.NewTaskRepo(store)
	agentEventDispatcher := appagentevents.NewDispatcher(agentEventRepo, logger, appagentevents.DispatcherOptions{})

	webhookConfig := appnotification.DefaultWebhookConfig()
	webhookConfig.AllowedCIDRs, err = appnotification.ParseAllowedCIDRs(os.Getenv("WEBHOOK_ALLOWED_CIDRS"))
	if err != nil {
		logger.Error("invalid WEBHOOK_ALLOWED_CIDRS", "error", err)
		os.Exit(1)
	}

	// Attachment storage is shared with the server. The worker only needs it
	// to garbage-collect orphaned blobs left behind by cascade-deleted tasks.
	blobStore, err := storage.New(storage.Config{
		Driver:   envOr("STORAGE_DRIVER", storage.DriverLocal),
		LocalDir: envOr("STORAGE_LOCAL_DIR", "./data/attachments"),
		S3: storage.S3Config{
			Endpoint:  os.Getenv("S3_ENDPOINT"),
			Bucket:    os.Getenv("S3_BUCKET"),
			Region:    os.Getenv("S3_REGION"),
			AccessKey: os.Getenv("S3_ACCESS_KEY"),
			SecretKey: os.Getenv("S3_SECRET_KEY"),
		},
	})
	if err != nil {
		logger.Error("attachment storage init failed", "error", err)
		os.Exit(1)
	}
	lister, ok := blobStore.(storage.ListerDeleter)
	if !ok {
		logger.Error("attachment storage driver cannot list objects; garbage collection disabled")
	}
	gcTick, gcRun := attachmentGC(lister, taskRepo, logger)
	if gcRun != nil {
		go gcRun(ctx) // one pass at startup, then on every tick
	}

	// Email delivery (KOS-IMP-35): configuration is validated once at
	// startup; an invalid SMTP setting is a deployment error, not a runtime
	// surprise. Without SMTP_HOST the channel is disabled.
	emailCfg, err := appnotification.EmailConfigFromEnv(os.Getenv)
	if err != nil {
		logger.Error("invalid email configuration", "error", err)
		os.Exit(1)
	}
	identityRepo := postgres.NewIdentityRepo(store)
	emailResolver := func(ctx context.Context, tenantID, identityID string) (string, error) {
		idn, err := identityRepo.GetIdentity(ctx, tenantID, identityID)
		if err != nil {
			if apperrors.Is(err, apperrors.CodeNotFound) {
				return "", nil
			}
			return "", err
		}
		return idn.Email, nil
	}
	notificationOpts := []appnotification.Option{
		appnotification.WithWebhookConfig(webhookConfig),
		appnotification.WithEmailConfig(emailCfg),
		appnotification.WithEmailResolver(emailResolver),
		appnotification.WithTaskWatchers(taskRepo),
		appnotification.WithCards(taskRepo),
	}
	if emailCfg.Enabled() {
		notificationOpts = append(notificationOpts, appnotification.WithEmailSender(appnotification.NewSMTPSender(emailCfg)))
		logger.Info("email delivery enabled",
			"smtp_host", emailCfg.Host, "smtp_port", emailCfg.Port, "smtp_tls", emailCfg.TLSMode,
			"from", emailCfg.From, "password_set", emailCfg.Password != "")
	}
	policySvc := apppolicy.NewService(postgres.NewPolicyRepo(store), apppolicy.WithReadLimits(readLimits))
	notificationSvc := appnotification.NewService(notificationRepo, policySvc, notificationOpts...)

	// Automation actions run as the platform, not as a request identity. The
	// dedicated task service still uses the real workflow engine (guards,
	// history, events) but authorizes the trusted worker path.
	identitySvc := appidentity.NewService(identityRepo, policySvc)
	automationTypes := apptask.NewTaskTypeService(postgres.NewTaskTypeRepo(store), policySvc)
	automationTasks := apptask.NewService(
		taskRepo,
		appworkflow.NewService(postgres.NewWorkflowRepo(store)),
		automationTypes,
		automationEnforcer{},
		postgres.NewOutboxPublisher(store),
		store,
		identitySvc,
	)

	executor := appautomation.NewExecutor(automationTasks, apptag.NewService(tagRepo, policySvc), notificationSvc, identitySvc,
		appagent.NewAssignCheck(postgres.NewAgentRepo(store), automationTypes), policySvc)
	automationSvc := appautomation.NewService(automationRepo, policySvc, executor).WithAlerts(notificationSvc).
		WithBoardLoads(appboard.NewLoadReader(postgres.NewBoardRepo(store), taskRepo))

	logger.Info("worker started", "poll_interval", pollInterval.String())

	dueTicker := time.NewTicker(time.Minute)
	defer dueTicker.Stop()

	// Publishers notify EventsChannel on commit; subscribing before the first
	// fetch means no event can slip between a fetch and the wait after it.
	listener := store.NewListener(logger, postgres.ReadLimitsChannel, postgres.EventsChannel, postgres.AgentPushChannel)
	outboxEvents := listener.Subscribe(postgres.EventsChannel, nil)
	defer outboxEvents.Close()
	go readLimits.Run(ctx, listener.Subscribe(postgres.ReadLimitsChannel, nil).C())
	go listener.Run(ctx)
	defer startDelivery(ctx, "webhook", pollInterval, notificationSvc.DeliverDueWebhooks, logger)()
	defer startDelivery(ctx, "email", pollInterval, notificationSvc.DeliverDueEmails, logger)()
	defer startDelivery(ctx, "automation alert", pollInterval, notificationSvc.DeliverDueAlerts, logger)()
	defer startPusher(ctx, policySvc, agentEventRepo, listener, logger)()

	// handleEvent writes only through ctx, the event's transaction. A consumer
	// that fails is logged and neither stops the others nor is retried.
	handleEvent := func(ctx context.Context, evt devent.Event, failed func(consumer string, err error)) {
		// Automation engine (PRD 22).
		if err := automationSvc.HandleEvent(ctx, evt); err != nil {
			failed("automation handling", err)
		}
		// Notification routing (PRD 23).
		var payload map[string]any
		_ = json.Unmarshal(evt.Payload, &payload)
		if err := notificationSvc.DispatchEvent(ctx, payload, evt.TenantID, evt.Type, evt.AggregateType, evt.AggregateID); err != nil {
			failed("notification dispatch", err)
		}
		// Webhook fan-out (KOS-IMP-19): only queues deliveries, startDelivery
		// sends them.
		if err := notificationSvc.EnqueueWebhookEvent(ctx, evt); err != nil {
			failed("webhook enqueue", err)
		}
		// Agent event subscriptions (KOS-IMP-28).
		if err := agentEventDispatcher.Emit(ctx, evt); err != nil {
			failed("agent event fan-out", err)
		}
	}

	(&loop{
		batchSize:    outboxBatchSize,
		pollInterval: pollInterval,
		wake:         outboxEvents.C(),
		dueTick:      dueTicker.C,
		gcTick:       gcTick,
		gc:           gcRun,
		dueScan: func(ctx context.Context) {
			scanCtx, scanSpan := tracer.Start(ctx, "worker.due_date_scan", observability.SpanKindInternal)
			if err := errors.Join(notificationSvc.SendDueReminders(scanCtx, clock.Now(), store.InTx), automationSvc.ScanDueDates(scanCtx, clock.Now())); err != nil && ctx.Err() == nil {
				logger.Error("due date scan failed", "error", err)
				scanSpan.RecordError(err)
			}
			scanSpan.End()
			staleCtx, staleSpan := tracer.Start(ctx, "worker.stale_automation_scan", observability.SpanKindInternal)
			if err := automationSvc.ScanSchedules(staleCtx, clock.Now(), store.InSteps); err != nil && ctx.Err() == nil {
				logger.Error("schedule scan failed", "error", err)
				staleSpan.RecordError(err)
			}
			if err := automationSvc.ScanWIPRules(staleCtx, clock.Now(), store.InSteps); err != nil && ctx.Err() == nil {
				logger.Error("WIP limit rule scan failed", "error", err)
				staleSpan.RecordError(err)
			}
			fired, err := automationSvc.ScanStale(staleCtx, time.Now().UTC())
			if err != nil {
				logger.Error("stale automation scan failed", "error", err)
				staleSpan.RecordError(err)
			}
			if fired > 0 {
				logger.Info("stale automations fired", "count", fired)
			}
			if sent, err := automationSvc.FlushDigests(staleCtx, time.Now().UTC()); err != nil {
				logger.Error("automation digest flush failed", "error", err)
				staleSpan.RecordError(err)
			} else if sent > 0 {
				logger.Info("automation digests queued", "count", sent)
			}
			staleSpan.End()
			metrics.IncDueScan()
			pruneAgentMessages(ctx, agentMessageRepo, messageRetention, logger)
			pruneRoutingAudit(ctx, automationRepo, routingRetention, logger)
			agentEventDispatcher.Prune(ctx)
			pruneDeliveries(ctx, notificationRepo.PruneDeliveries, retainDeliveries, logger)
			if backlog, err := store.OutboxBacklog(ctx); err == nil {
				metrics.SetOutboxBacklog(backlog)
			}
		},
		consume: (&consumer{
			store: store, metrics: metrics, tracer: tracer, logger: logger,
			handle: handleEvent, notifyPushes: agentEventRepo.NotifyPushes,
			setAsideFor: 30 * pollInterval,
		}).consumeBatch,
	}).run(ctx)
	logger.Info("worker stopping")
}

// durationFromEnv reads a positive Go duration, or returns def.
func durationFromEnv(logger *slog.Logger, key string, def time.Duration) time.Duration {
	raw := os.Getenv(key)
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		logger.Warn("invalid "+key+", using the default", "value", raw, "default", def.String())
		return def
	}
	return d
}

// startPusher pushes agent events to Unix domain sockets (KOS-IMP-38) next to
// the outbox loop, never inside it. The returned function waits until all
// connections have ended, which happens once ctx is cancelled.
func startPusher(ctx context.Context, policySvc *apppolicy.Service, repo *postgres.AgentEventRepo, listener *postgres.Listener, logger *slog.Logger) (wait func()) {
	sockets, err := agentsocket.FromEnv(os.Getenv)
	master := os.Getenv("AUTH_SECRET")
	switch {
	case err != nil:
		logger.Error("socket delivery is off: invalid configuration", "error", err)
		return func() {}
	case sockets == nil:
		return func() {}
	case master == "":
		logger.Error("socket delivery is off: AUTH_SECRET is not set")
		return func() {}
	}
	pusher := appagentevents.NewPusher(repo, policySvc, sockets.Dial, master,
		func(match func(string) bool) (<-chan struct{}, func()) {
			sub := listener.Subscribe(postgres.AgentPushChannel, match)
			return sub.C(), sub.Close
		}, logger, appagentevents.PusherOptions{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		pusher.Run(ctx)
	}()
	logger.Info("socket delivery enabled")
	return func() { <-done }
}

// pruneAgentMessages deletes agent messages past their retention, bounded per
// run so the worker stays responsive.
func pruneAgentMessages(ctx context.Context, repo *postgres.AgentMessageRepo, retain time.Duration, logger *slog.Logger) {
	const batch = 1000
	for i := 0; i < 10; i++ {
		n, err := repo.PruneAgentMessages(ctx, retain, batch)
		if err != nil {
			if ctx.Err() == nil {
				logger.Error("agent message cleanup failed", "error", err)
			}
			return
		}
		if n < batch {
			return
		}
	}
}

// pruneRoutingAudit bounds the routing audit by age while keeping each
// automation's newest entry, even when that entry is older than the window.
func pruneRoutingAudit(ctx context.Context, repo *postgres.AutomationRepo, retain time.Duration, logger *slog.Logger) {
	const batch = 1000
	cutoff := time.Now().UTC().Add(-retain)
	for i := 0; i < 10; i++ {
		n, err := repo.PruneRoutingAudit(ctx, cutoff, batch)
		if err != nil {
			if ctx.Err() == nil {
				logger.Error("routing audit cleanup failed", "error", err)
			}
			return
		}
		if n < batch {
			return
		}
	}
}

// attachmentGC builds the periodic orphan-blob collector. A nil function
// means collection is disabled or the driver cannot list objects.
func attachmentGC(store storage.ListerDeleter, refs storage.ReferenceSource, logger *slog.Logger) (<-chan time.Time, func(context.Context)) {
	if store == nil || envOr("STORAGE_GC_ENABLED", "true") == "false" {
		return nil, nil
	}
	every := envDuration(logger, "STORAGE_GC_INTERVAL", 6*time.Hour)
	grace := envDuration(logger, "STORAGE_GC_GRACE", time.Hour)
	ticker := time.NewTicker(every)
	return ticker.C, func(ctx context.Context) {
		res, err := storage.RunGC(ctx, store, refs, storage.GCConfig{Grace: grace})
		if err != nil && ctx.Err() == nil {
			logger.Error("attachment garbage collection failed", "error", err)
		}
		if res.Deleted > 0 {
			logger.Info("attachment garbage collection removed orphaned blobs",
				"deleted", res.Deleted, "freed_bytes", res.FreedBytes, "scanned", res.Scanned)
		}
	}
}

// envDuration reads a Go duration setting, falling back to def when it is
// unset, invalid or non-positive.
func envDuration(logger *slog.Logger, key string, def time.Duration) time.Duration {
	raw := os.Getenv(key)
	if raw == "" {
		return def
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		logger.Warn("invalid duration setting, using the default", "key", key, "value", raw, "default", def.String())
		return def
	}
	return d
}

// automationEnforcer authorizes the worker's trusted automation actions.
// Nothing here is reachable from an HTTP request; the real permission checks
// happen when the rule is configured and, for assigning, for the rule's owner.
type automationEnforcer struct{}

func (automationEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true, Reason: "trusted automation worker"}
}

func (automationEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

var _ = clock.Now
var _ dnotification.Channel

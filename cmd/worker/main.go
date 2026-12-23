// Command worker runs background jobs (PRD 27.8): domain event
// consumption (automation + notifications), scheduled due-date checks,
// and webhook delivery placeholders. Long-running work never executes
// inside HTTP handlers.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/infrastructure/storage"
	"github.com/kanbanos/platform/internal/shared/agentsocket"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/observability"
)

// outboxBatchSize is the most events handled in one outbox transaction.
const outboxBatchSize = 50

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	databaseURL := envOr("DATABASE_URL", "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable")
	pollInterval := durationFromEnv(logger, "WORKER_POLL_INTERVAL", 2*time.Second)
	messageRetention := durationFromEnv(logger, "AGENT_MESSAGE_RETENTION", 24*time.Hour)
	routingRetention := durationFromEnv(logger, "AUTOMATION_ROUTING_RETENTION", 90*24*time.Hour)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := postgres.New(ctx, databaseURL)
	if err != nil {
		logger.Error("database connection failed", "error", err)
		os.Exit(1)
	}
	defer store.Close()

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
	}
	if emailCfg.Enabled() {
		notificationOpts = append(notificationOpts, appnotification.WithEmailSender(appnotification.NewSMTPSender(emailCfg)))
		logger.Info("email delivery enabled",
			"smtp_host", emailCfg.Host, "smtp_port", emailCfg.Port, "smtp_tls", emailCfg.TLSMode,
			"from", emailCfg.From, "password_set", emailCfg.Password != "")
	}
	policySvc := apppolicy.NewService(postgres.NewPolicyRepo(store))
	notificationSvc := appnotification.NewService(notificationRepo, policySvc, notificationOpts...)

	// Automation actions run as the platform, not as a request identity. The
	// dedicated task service still uses the real workflow engine (guards,
	// history, events) but authorizes the trusted worker path.
	automationTasks := apptask.NewService(
		taskRepo,
		appworkflow.NewService(postgres.NewWorkflowRepo(store)),
		apptask.NewTaskTypeService(postgres.NewTaskTypeRepo(store), policySvc),
		automationEnforcer{},
		postgres.NewOutboxPublisher(store),
		store,
		appidentity.NewService(identityRepo, policySvc),
	)

	// Automation engine consumes task/tag/notification actions; the task
	// comment action is handled with a direct store write in this worker.
	executor := &workerActionExecutor{
		store: store, tags: apptag.NewService(tagRepo, policySvc),
		notifications: notificationSvc, tasks: automationTasks,
	}
	automationSvc := appautomation.NewService(automationRepo, policySvc, executor).WithAlerts(notificationSvc)

	logger.Info("worker started", "poll_interval", pollInterval.String())

	dueTicker := time.NewTicker(time.Minute)
	defer dueTicker.Stop()
	webhookTicker := time.NewTicker(pollInterval)
	defer webhookTicker.Stop()
	emailTicker := time.NewTicker(pollInterval)
	defer emailTicker.Stop()

	// Publishers notify EventsChannel on commit; subscribing before the first
	// fetch means no event can slip between a fetch and the wait after it.
	listener := store.NewListener(logger, postgres.EventsChannel, postgres.AgentPushChannel)
	outboxEvents := listener.Subscribe(postgres.EventsChannel, nil)
	defer outboxEvents.Close()
	go listener.Run(ctx)
	defer startPusher(ctx, store, agentEventRepo, listener, logger)()

	(&loop{
		batchSize:    outboxBatchSize,
		pollInterval: pollInterval,
		wake:         outboxEvents.C(),
		webhookTick:  webhookTicker.C,
		webhooks:     func(ctx context.Context) { drainWebhooks(ctx, notificationSvc, logger) },
		emailTick:    emailTicker.C,
		emails:       func(ctx context.Context) { drainEmails(ctx, notificationSvc, logger) },
		dueTick:      dueTicker.C,
		gcTick:       gcTick,
		gc:           gcRun,
		dueScan: func(ctx context.Context) {
			scanCtx, scanSpan := tracer.Start(ctx, "worker.due_date_scan", observability.SpanKindInternal)
			runDueDateScan(scanCtx, store, notificationSvc, logger)
			scanSpan.End()
			staleCtx, staleSpan := tracer.Start(ctx, "worker.stale_automation_scan", observability.SpanKindInternal)
			if fired, err := automationSvc.ScanStale(staleCtx, time.Now().UTC()); err != nil {
				logger.Error("stale automation scan failed", "error", err)
				staleSpan.RecordError(err)
			} else if fired > 0 {
				logger.Info("stale automations fired", "count", fired)
			}
			if sent, err := automationSvc.FlushDigests(staleCtx, time.Now().UTC()); err != nil {
				logger.Error("automation digest flush failed", "error", err)
				staleSpan.RecordError(err)
			} else if sent > 0 {
				logger.Info("automation digests sent", "count", sent)
			}
			staleSpan.End()
			metrics.IncDueScan()
			pruneAgentMessages(ctx, agentMessageRepo, messageRetention, logger)
			pruneRoutingAudit(ctx, automationRepo, routingRetention, logger)
			if backlog, err := store.OutboxBacklog(ctx); err == nil {
				metrics.SetOutboxBacklog(backlog)
			}
		},
		consume: func(ctx context.Context) (int, error) {
			consumed, firstSeq := 0, int64(0)
			consumeStart := time.Now()
			err := store.ConsumeBatch(ctx, outboxBatchSize, func(events []devent.Event) error {
				consumed, firstSeq = len(events), events[0].Seq
				batchStart := time.Now()
				batchCtx, batchSpan := tracer.Start(ctx, "outbox.consume_batch", observability.SpanKindConsumer,
					observability.Int("outbox.batch_size", int64(len(events))))
				defer batchSpan.End()
				for _, evt := range events {
					evtCtx, evtSpan := tracer.Start(batchCtx, "outbox.process "+evt.Type, observability.SpanKindConsumer,
						observability.String("event.id", evt.ID),
						observability.String("event.type", evt.Type),
						observability.String("event.aggregate_type", evt.AggregateType),
						observability.String("event.aggregate_id", evt.AggregateID),
						observability.String("tenant.id", evt.TenantID))
					if evt.WorkspaceID != nil {
						evtSpan.SetAttribute("workspace.id", *evt.WorkspaceID)
					}
					// Automation engine (PRD 22).
					if err := automationSvc.HandleEvent(evtCtx, evt); err != nil {
						logger.Error("automation handling failed", "event", evt.Type, "error", err)
						evtSpan.RecordError(err)
					}
					// Notification routing (PRD 23).
					var payload map[string]any
					_ = json.Unmarshal(evt.Payload, &payload)
					if err := notificationSvc.DispatchEvent(evtCtx, payload, evt.TenantID, evt.Type, evt.AggregateType, evt.AggregateID); err != nil {
						logger.Error("notification dispatch failed", "event", evt.Type, "error", err)
						evtSpan.RecordError(err)
					}
					// Webhook fan-out (KOS-IMP-19): enqueue delivery records
					// in the same outbox transaction, drain them outside it.
					if err := notificationSvc.EnqueueWebhookEvent(evtCtx, evt); err != nil {
						logger.Error("webhook enqueue failed", "event", evt.Type, "error", err)
						evtSpan.RecordError(err)
					}
					// Agent event subscriptions (KOS-IMP-28): fan out to
					// matching subscriptions and bound delivery retention.
					if err := agentEventDispatcher.Emit(evtCtx, evt); err != nil {
						logger.Error("agent event fan-out failed", "event", evt.Type, "error", err)
						evtSpan.RecordError(err)
					}
					evtSpan.End()
				}
				metrics.ObserveOutboxBatch("ok", len(events), time.Since(batchStart))
				return nil
			})
			if err != nil && ctx.Err() == nil {
				metrics.ObserveOutboxBatch("error", 0, time.Since(consumeStart))
				logger.Error("consume batch failed", "error", err)
			}
			if err == nil && consumed > 0 {
				// Only a hint: the pushers also poll.
				if err := agentEventRepo.NotifyPushes(ctx, firstSeq); err != nil && ctx.Err() == nil {
					logger.Error("waking socket pushes failed", "error", err)
				}
			}
			return consumed, err
		},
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
func startPusher(ctx context.Context, store *postgres.Store, repo *postgres.AgentEventRepo, listener *postgres.Listener, logger *slog.Logger) (wait func()) {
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
	pusher := appagentevents.NewPusher(repo, apppolicy.NewService(postgres.NewPolicyRepo(store)), sockets.Dial, master,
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

// drainWebhooks claims and sends due webhook deliveries outside any
// transaction, bounded per tick so the worker stays responsive.
func drainWebhooks(ctx context.Context, notifications *appnotification.Service, logger *slog.Logger) {
	for i := 0; i < 5; i++ {
		n, err := notifications.DeliverDueWebhooks(ctx, 20)
		if err != nil {
			if ctx.Err() == nil {
				logger.Error("webhook delivery failed", "error", err)
			}
			return
		}
		if n == 0 {
			return
		}
	}
}

// drainEmails claims and sends due email deliveries outside any transaction,
// bounded per tick so the worker stays responsive.
func drainEmails(ctx context.Context, notifications *appnotification.Service, logger *slog.Logger) {
	for i := 0; i < 5; i++ {
		n, err := notifications.DeliverDueEmails(ctx, 20)
		if err != nil {
			if ctx.Err() == nil {
				logger.Error("email delivery failed", "error", err)
			}
			return
		}
		if n == 0 {
			return
		}
	}
}

// runDueDateScan emits due-date-approaching notifications for tasks due
// within 24 hours (scheduled trigger, PRD 22.2).
func runDueDateScan(ctx context.Context, store *postgres.Store, notifications *appnotification.Service, logger *slog.Logger) {
	rows, err := store.Query(ctx, `
		SELECT id, tenant_id, assignee_ids, title, due_date FROM tasks
		WHERE archived_at IS NULL AND due_date IS NOT NULL
		  AND due_date BETWEEN now() AND now() + interval '24 hours'`)
	if err != nil {
		logger.Debug("due date scan skipped", "error", err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var taskID, tenantID, title string
		var assignees []byte
		var due time.Time
		if err := rows.Scan(&taskID, &tenantID, &assignees, &title, &due); err != nil {
			continue
		}
		var ids []string
		_ = json.Unmarshal(assignees, &ids)
		for _, assignee := range ids {
			var payload = map[string]any{"assignee_ids": []any{assignee}, "title": title}
			if err := notifications.DispatchEvent(ctx, payload, tenantID, "task.due_date_approaching", "task", taskID); err != nil {
				logger.Debug("due notification failed", "error", err)
			}
		}
	}
}

// automationEnforcer authorizes the worker's trusted automation actions.
// Nothing here is reachable from an HTTP request; the real permission check
// happens when the rule is configured.
type automationEnforcer struct{}

func (automationEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true, Reason: "trusted automation worker"}
}

// workerActionExecutor executes declarative automation actions inside the
// worker process (PRD 22.4).
type workerActionExecutor struct {
	store         *postgres.Store
	tags          *apptag.Service
	notifications *appnotification.Service
	tasks         *apptask.Service
}

func (e *workerActionExecutor) Execute(ctx context.Context, def *dautomation.Definition, action dautomation.Action, evt devent.Event) error {
	switch action.Type {
	case "add_tag":
		tagKey, _ := jsonStr(action.Config, "tag_key")
		if tagKey != "" {
			// Replays/retries must not fail (or duplicate) when the tag is
			// already on the card.
			if existing, err := e.tags.TagsForTarget(ctx, evt.TenantID, "task", evt.AggregateID); err == nil {
				for _, key := range existing {
					if key == tagKey {
						return nil
					}
				}
			}
			return e.tags.TagTarget(ctx, evt.TenantID, tagKey, "task", evt.AggregateID)
		}
	case "remove_tag":
		tagKey, _ := jsonStr(action.Config, "tag_key")
		if tagKey != "" {
			return e.tags.UntagTarget(ctx, evt.TenantID, tagKey, "task", evt.AggregateID)
		}
	case "create_comment":
		body, _ := jsonStr(action.Config, "body")
		if body != "" {
			// The marker is derived from the original run and action index, so
			// a retry/replay of the same action recognizes its earlier comment.
			origin, index := automationMeta(evt)
			marker := fmt.Sprintf("[automation:%s:%s:%d]", def.Key, origin, index)
			var exists bool
			rows, err := e.store.Query(ctx,
				`SELECT EXISTS(SELECT 1 FROM task_comments WHERE tenant_id=$1 AND task_id=$2 AND strpos(body, $3) = 1)`,
				evt.TenantID, evt.AggregateID, marker)
			if err != nil {
				return err
			}
			if rows.Next() {
				if err := rows.Scan(&exists); err != nil {
					rows.Close()
					return err
				}
			}
			rows.Close()
			if exists {
				return nil
			}
			_, err = e.store.Exec(ctx, `
				INSERT INTO task_comments (id, tenant_id, task_id, author_id, author_type, body, internal, mentions, created_at, updated_at)
				VALUES ($1,$2,$3,'system','system',$4,false,'[]'::jsonb,now(),now())`,
				id.NewID(), evt.TenantID, evt.AggregateID, marker+" "+body)
			return err
		}
	case "send_notification":
		// Stale events set ActorID to an assignee; an explicit identity_id in
		// the action config wins when the rule targets someone specific.
		recipient := evt.ActorID
		if who, _ := jsonStr(action.Config, "identity_id"); who != "" {
			recipient = who
		}
		return e.notifications.DispatchEvent(ctx, map[string]any{
			"automation": def.Key, "title": def.Name, "assignee_ids": []any{recipient},
		}, evt.TenantID, "task.assigned", evt.AggregateType, evt.AggregateID)
	case dautomation.ActionChangeState:
		transitionKey, _ := jsonStr(action.Config, "transition_key")
		if transitionKey == "" {
			return apperrors.Validation("change_status action requires transition_key")
		}
		note, _ := jsonStr(action.Config, "note")
		actor := appctx.IdentityContext{ID: "automation", TenantID: evt.TenantID, Type: appctx.ActorSystem}
		_, err := e.tasks.Transition(appctx.WithIdentity(ctx, actor), evt.TenantID, evt.AggregateID,
			apptask.TransitionInput{TransitionKey: transitionKey, Note: note})
		return err
	}
	return nil
}

func jsonStr(raw json.RawMessage, key string) (string, error) {
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return "", err
	}
	v, _ := m[key].(string)
	return v, nil
}

// automationMeta reads the idempotency identity the automation service adds to
// every action event: the original run and the action's definition index.
func automationMeta(evt devent.Event) (origin string, index int) {
	var payload map[string]any
	_ = json.Unmarshal(evt.Payload, &payload)
	origin, _ = payload["_automation_origin"].(string)
	if origin == "" {
		origin = "unknown"
	}
	if v, ok := payload["_automation_action"].(float64); ok {
		index = int(v)
	}
	return origin, index
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

var _ = clock.Now
var _ dnotification.Channel

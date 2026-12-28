// Command mcp-stdio exposes the MCP server over stdio (PRD 19.2 local
// integrations). Authentication uses the KANBANOS_TOKEN environment
// variable (a platform JWT); the caller identity always comes from that
// authenticated token, never from tool arguments (PRD 19.4).
//
// Usage:
//
//	KANBANOS_TOKEN=<agent token JWT> kanbanos-mcp-stdio \
//	  -database "$DATABASE_URL"
//
// Connect from an MCP client (e.g. Claude Desktop):
//
//	{"mcpServers": {"kanbanos": {"command": "./bin/kanbanos-mcp-stdio",
//	  "env": {"KANBANOS_TOKEN": "<jwt>", "DATABASE_URL": "..."}}}}
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	appaudit "github.com/kanbanos/platform/internal/application/audit"
	appboard "github.com/kanbanos/platform/internal/application/board"
	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	appsearch "github.com/kanbanos/platform/internal/application/search"
	apptask "github.com/kanbanos/platform/internal/application/task"
	apptenant "github.com/kanbanos/platform/internal/application/tenant"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/observability"
	"github.com/kanbanos/platform/internal/shared/pagination"
	mcpserver "github.com/kanbanos/platform/internal/transport/mcp"
)

func main() {
	database := flag.String("database", envOr("DATABASE_URL", "postgres://kanbanos:kanbanos@localhost:5432/kanbanos?sslmode=disable"), "database URL")
	secret := flag.String("auth-secret", envOr("AUTH_SECRET", ""), "JWT signing secret")
	token := flag.String("token", envOr("KANBANOS_TOKEN", ""), "platform JWT for the calling identity")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))

	if *secret == "" {
		fmt.Fprintln(os.Stderr, "AUTH_SECRET or -auth-secret is required")
		os.Exit(1)
	}
	if *token == "" {
		fmt.Fprintln(os.Stderr, "KANBANOS_TOKEN or -token is required (issue via POST /api/v1/identities/{id}/credentials or login)")
		os.Exit(1)
	}

	ctx := context.Background()
	store, err := postgres.New(ctx, *database)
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
	go readLimits.Run(ctx, nil) // polls, like the agent messages below

	// Optional tracing for tool calls; a no-op unless an OTLP endpoint is
	// configured (stdio has no HTTP listener of its own, so no /metrics).
	tracer := observability.TracerFromEnv("kanbanos-mcp-stdio")
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = tracer.Shutdown(shutdownCtx)
	}()

	// Services (same composition as the API server; PRD 19: shared
	// application services, no duplicated business logic).
	policySvc := apppolicy.NewService(postgres.NewPolicyRepo(store), apppolicy.WithReadLimits(readLimits))
	tenantSvc := apptenant.NewService(postgres.NewTenantRepo(store), policySvc)
	identitySvc := appidentity.NewService(postgres.NewIdentityRepo(store), policySvc)
	events := postgres.NewOutboxPublisher(store)
	hierarchySvc := apphierarchy.NewService(postgres.NewHierarchyRepo(store), policySvc, events)
	workflowSvc := appworkflow.NewService(postgres.NewWorkflowRepo(store))
	taskTypeSvc := apptask.NewTaskTypeService(postgres.NewTaskTypeRepo(store), policySvc)
	taskSvc := apptask.NewService(postgres.NewTaskRepo(store), workflowSvc, taskTypeSvc, policySvc, events, store, identitySvc, apptask.WithVersionStore(postgres.NewTaskVersionRepo(store)))
	boardSvc := appboard.NewService(postgres.NewBoardRepo(store), taskSvc, workflowSvc, policySvc)
	agentSvc := appagent.NewService(postgres.NewAgentRepo(store), taskSvc, taskTypeSvc, identitySvc, policySvc, events, store,
		appagent.WithTaskFiler(taskSvc), appagent.WithBoardReader(boardSvc))
	agentEventSvc := appagentevents.NewService(postgres.NewAgentEventRepo(store), policySvc)
	notificationSvc := appnotification.NewService(postgres.NewNotificationRepo(store), policySvc)
	taskSvc.SetNotifier(notificationSvc)
	// No notification listener here: a waiting receive polls instead, which
	// saves a database connection per agent.
	agentMessageSvc := appagentmsg.NewService(postgres.NewAgentMessageRepo(store), policySvc, taskSvc, *secret,
		appagentmsg.Options{Limits: appagentmsg.LimitsFromEnv()})
	searchSvc := appsearch.NewService(stdioSearch{taskSvc, hierarchySvc, boardSvc})

	toolsDeps := mcpserver.ToolDeps{
		Tenants: tenantSvc, Identities: identitySvc, Hierarchy: hierarchySvc,
		Boards: boardSvc, Workflows: workflowSvc, Tasks: taskSvc,
		TaskTypes: taskTypeSvc, Agents: agentSvc, Search: searchSvc, Messages: agentMessageSvc,
		Notifications: notificationSvc, AgentEvents: agentEventSvc,
	}
	// In-process counters for the rate limiter; stdio has no scrape endpoint.
	metrics := observability.NewMetrics()
	server := mcpserver.NewServer(mcpserver.Deps{
		Logger:      logger,
		Secret:      *secret,
		Identities:  identitySvc,
		Tools:       mcpserver.BuildTools(toolsDeps),
		Resources:   mcpserver.StaticResources(),
		Prompts:     mcpserver.BuildPrompts(),
		RateLimiter: mcpserver.NewRateLimiter(mcpserver.RateLimitConfigFromEnv(), metrics),
		Tracer:      tracer,
		ToolsDeps:   toolsDeps,
	})

	// Authenticate the stdio session up-front: identity comes from the
	// token, and every tool call runs within that identity context.
	authCtx, err := server.AuthContext(ctx, "Bearer "+*token)
	if err != nil {
		logger.Error("stdio authentication failed", "error", err)
		os.Exit(1)
	}
	// Verify credential revocation status.
	claims, err := authx.ParseToken([]byte(*secret), *token)
	if err != nil {
		logger.Error("token invalid", "error", err)
		os.Exit(1)
	}
	if credID, ok := claims[authx.ClaimCred].(string); ok && credID != "" {
		if err := identitySvc.CheckCredentialActive(ctx, credID); err != nil {
			logger.Error("credential rejected", "error", err)
			os.Exit(1)
		}
	}

	if err := server.ServeStdio(authCtx); err != nil {
		logger.Error("stdio loop failed", "error", err)
		os.Exit(1)
	}
	_ = appctx.ActorID(authCtx)
	_ = appaudit.NewService
}

// stdioSearch implements the unified search sources for stdio mode.
type stdioSearch struct {
	tasks  *apptask.Service
	nodes  *apphierarchy.Service
	boards *appboard.Service
}

func (s stdioSearch) Tasks(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dtask.Task], error) {
	return s.tasks.List(ctx, tenantID, dtask.Filter{WorkspaceID: workspaceID, Search: query}, page)
}

func (s stdioSearch) Entities(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dentity.Entity], error) {
	return pagination.Page[dentity.Entity]{Items: []dentity.Entity{}}, nil
}

func (s stdioSearch) Nodes(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dhierarchy.Node], error) {
	return s.nodes.Search(ctx, tenantID, workspaceID, query, nil, page)
}

func (s stdioSearch) Boards(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dboard.BoardDefinition], error) {
	return s.boards.List(ctx, tenantID, workspaceID, "", page)
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

package http

import (
	"encoding/json"
	"log/slog"
	"net/http"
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
	"github.com/kanbanos/platform/internal/shared/observability"
	"github.com/kanbanos/platform/internal/transport/limits"
	"github.com/kanbanos/platform/internal/transport/websocket"
)

// Config carries transport settings.
type Config struct {
	AuthSecret string
	// Metrics and Tracer are optional observability hooks; nil disables
	// instrumentation without changing behavior.
	Metrics *observability.Metrics
	Tracer  *observability.Tracer
	// TransferTimeout limits one attachment upload or download; 0 does not.
	TransferTimeout time.Duration
}

// Server is the REST transport adapter. It holds application services
// composed by the composition root; handlers delegate to them exclusively
// (anti-pattern 34.11: no transport-layer business logic).
type Server struct {
	config        Config
	logger        *slog.Logger
	tenants       *apptenant.Service
	reading       *apptenant.Reading
	identities    *appidentity.Service
	configs       *appconfig.Service
	hierarchy     *apphierarchy.Service
	workflows     *appworkflow.Service
	taskTypes     *apptask.TaskTypeService
	tasks         *apptask.Service
	boards        *appboard.Service
	cycles        *appcycle.Service
	tags          *apptag.Service
	entities      *appentity.Service
	featureFlags  *appfeatureflag.Service
	agents        *appagent.Service
	agentEvents   *appagentevents.Service
	eventSteps    *eventsteps.Service
	agentMessages *appagentmsg.Service
	activity      *appactivity.Service
	analytics     *appanalytics.Service
	automations   *appautomation.Service
	notifications *appnotification.Service
	audit         *appaudit.Service
	search        *appsearch.Service
	savedSearches *appsearch.SavedService
	policies      *apppolicy.Service
	store         *postgres.Store
	hub           *websocket.Hub
}

// ServerDeps is the injected dependency set.
type ServerDeps struct {
	Logger        *slog.Logger
	Tenants       *apptenant.Service
	Reading       *apptenant.Reading
	Identities    *appidentity.Service
	Configs       *appconfig.Service
	Hierarchy     *apphierarchy.Service
	Workflows     *appworkflow.Service
	TaskTypes     *apptask.TaskTypeService
	Tasks         *apptask.Service
	Boards        *appboard.Service
	Cycles        *appcycle.Service
	Tags          *apptag.Service
	Entities      *appentity.Service
	FeatureFlags  *appfeatureflag.Service
	Agents        *appagent.Service
	AgentEvents   *appagentevents.Service
	EventSteps    *eventsteps.Service
	AgentMessages *appagentmsg.Service
	Activity      *appactivity.Service
	Analytics     *appanalytics.Service
	Automations   *appautomation.Service
	Notifications *appnotification.Service
	Audit         *appaudit.Service
	Search        *appsearch.Service
	SavedSearches *appsearch.SavedService
	Policies      *apppolicy.Service
	Store         *postgres.Store
	Hub           *websocket.Hub
}

func NewServer(config Config, deps ServerDeps) *Server {
	return &Server{
		config: config, logger: deps.Logger,
		tenants: deps.Tenants, reading: deps.Reading, identities: deps.Identities, configs: deps.Configs,
		hierarchy: deps.Hierarchy, workflows: deps.Workflows, taskTypes: deps.TaskTypes,
		tasks: deps.Tasks, boards: deps.Boards, cycles: deps.Cycles, tags: deps.Tags, entities: deps.Entities,
		featureFlags: deps.FeatureFlags,
		agents:       deps.Agents, agentEvents: deps.AgentEvents, eventSteps: deps.EventSteps, agentMessages: deps.AgentMessages, activity: deps.Activity, analytics: deps.Analytics, automations: deps.Automations, notifications: deps.Notifications,
		audit: deps.Audit, search: deps.Search, savedSearches: deps.SavedSearches, policies: deps.Policies,
		store: deps.Store, hub: deps.Hub,
	}
}

// busyBody is the error envelope for a request that got no database connection.
const busyBody = `{"data":{"error":{"code":"unavailable","message":"the database is busy; try again","details":{"retry_after_seconds":2}}}}`

// Handler builds the fully-wired HTTP handler chain.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	// Health (public).
	mux.HandleFunc("GET /api/v1/health", s.handleHealth)

	// Authentication (public).
	mux.HandleFunc("POST /api/v1/auth/login", s.handleLogin)

	// Authenticated API routes (mounted with prefix stripping so route
	// patterns are relative to /api/v1).
	api := http.NewServeMux()

	// Tenants and workspaces.
	api.HandleFunc("GET /tenants", s.handleListTenants)
	api.HandleFunc("POST /tenants", s.handleCreateTenant)
	api.HandleFunc("GET /tenants/{id}", s.handleGetTenant)
	api.HandleFunc("PUT /tenants/{id}", s.handleUpdateTenant)
	api.HandleFunc("GET /tenants/{id}/reading", s.handleGetReading)
	api.HandleFunc("PUT /tenants/{id}/reading", s.handleSetReading)
	api.HandleFunc("GET /workspaces", s.handleListWorkspaces)
	api.HandleFunc("POST /workspaces", s.handleCreateWorkspace)
	api.HandleFunc("GET /workspaces/{id}", s.handleGetWorkspace)

	// Tenant feature flags.
	api.HandleFunc("GET /feature-flags", s.handleListFeatureFlags)
	api.HandleFunc("GET /feature-flags/{key}", s.handleGetFeatureFlag)
	api.HandleFunc("PUT /feature-flags/{key}", s.handleSetFeatureFlag)
	api.HandleFunc("DELETE /feature-flags/{key}", s.handleDeleteFeatureFlag)

	// Me.
	api.HandleFunc("GET /me", s.handleMe)

	// Identities and memberships.
	api.HandleFunc("GET /identities", s.handleListIdentities)
	api.HandleFunc("POST /identities", s.handleCreateIdentity)
	api.HandleFunc("GET /identities/{id}", s.handleGetIdentity)
	api.HandleFunc("PUT /identities/{id}", s.handleUpdateIdentity)
	api.HandleFunc("POST /identities/{id}/credentials", s.handleCreateCredential)
	api.HandleFunc("GET /identities/{id}/credentials", s.handleListCredentials)
	api.HandleFunc("DELETE /credentials/{id}", s.handleRevokeCredential)
	api.HandleFunc("GET /memberships", s.handleListMemberships)
	api.HandleFunc("POST /memberships", s.handleGrantMembership)
	api.HandleFunc("DELETE /memberships/{id}", s.handleRevokeMembership)

	// Configuration engine.
	api.HandleFunc("GET /configurations", s.handleListConfigurations)
	api.HandleFunc("POST /configurations", s.handleCreateConfiguration)
	api.HandleFunc("GET /configurations/{id}", s.handleGetConfiguration)
	api.HandleFunc("PUT /configurations/{id}/draft", s.handleUpdateDraft)
	api.HandleFunc("POST /configurations/{id}/publish", s.handlePublishConfiguration)
	api.HandleFunc("GET /configurations/{id}/versions", s.handleListConfigurationVersions)
	api.HandleFunc("GET /configurations/{id}/versions/{version}", s.handleGetConfigurationVersion)
	api.HandleFunc("GET /configurations/{id}/effective", s.handleEffectiveConfiguration)
	api.HandleFunc("GET /configurations/{id}/validate", s.handleValidateConfiguration)
	api.HandleFunc("GET /configurations/{id}/diff", s.handleDiffConfiguration)
	api.HandleFunc("POST /configurations/import", s.handleImportConfigurations)
	api.HandleFunc("GET /configurations/export", s.handleExportConfigurations)

	// Hierarchy engine.
	api.HandleFunc("GET /hierarchy-schemas/{schemaID}/node-types", s.handleListNodeTypes)
	api.HandleFunc("GET /hierarchy-schemas/{schemaID}/rules", s.handleListRelationshipRules)
	api.HandleFunc("GET /hierarchy/search", s.handleSearchNodes)
	api.HandleFunc("POST /hierarchy-nodes", s.handleCreateNode)
	api.HandleFunc("GET /hierarchy-nodes/{id}", s.handleGetNode)
	api.HandleFunc("PUT /hierarchy-nodes/{id}", s.handleUpdateNode)
	api.HandleFunc("DELETE /hierarchy-nodes/{id}", s.handleArchiveNode)
	api.HandleFunc("POST /hierarchy-nodes/{id}/restore", s.handleRestoreNode)
	api.HandleFunc("POST /hierarchy-nodes/{id}/move", s.handleMoveNode)
	api.HandleFunc("GET /hierarchy-nodes/{id}/children", s.handleNodeChildren)
	api.HandleFunc("GET /hierarchy-nodes/{id}/ancestors", s.handleNodeAncestors)
	api.HandleFunc("GET /hierarchy-nodes/{id}/descendants", s.handleNodeDescendants)
	api.HandleFunc("GET /hierarchy-nodes/{id}/relationships", s.handleNodeRelationships)
	api.HandleFunc("POST /hierarchy-node-relationships", s.handleCreateNodeRelationship)

	// Boards.
	api.HandleFunc("GET /boards", s.handleListBoards)
	api.HandleFunc("POST /boards", s.handleCreateBoard)
	api.HandleFunc("GET /boards/{id}", s.handleGetBoard)
	api.HandleFunc("PUT /boards/{id}", s.handleUpdateBoard)
	api.HandleFunc("DELETE /boards/{id}", s.handleArchiveBoard)
	api.HandleFunc("GET /boards/{id}/snapshot", s.handleBoardSnapshot)
	api.HandleFunc("GET /boards/{id}/export", s.handleExportBoard)
	api.HandleFunc("POST /boards/import", s.handleImportBoard)
	// Cycles (sprints) over a board.
	api.HandleFunc("GET /boards/{id}/cycles", s.handleListCycles)
	api.HandleFunc("POST /boards/{id}/cycles", s.handleCreateCycle)
	api.HandleFunc("GET /boards/{id}/velocity", s.handleBoardVelocity)
	api.HandleFunc("PUT /cycles/{id}", s.handleUpdateCycle)
	api.HandleFunc("DELETE /cycles/{id}", s.handleDeleteCycle)
	api.HandleFunc("GET /cycles/{id}/tasks", s.handleCycleTasks)
	api.HandleFunc("POST /cycles/{id}/tasks", s.handleAssignCycleTask)
	api.HandleFunc("DELETE /cycles/{id}/tasks/{taskId}", s.handleUnassignCycleTask)
	api.HandleFunc("POST /cycles/{id}/roll-forward", s.handleRollForwardCycle)
	api.HandleFunc("GET /cycles/{id}/burndown", s.handleCycleBurndown)
	api.HandleFunc("GET /views", s.handleListViews)
	api.HandleFunc("POST /views", s.handleSaveView)
	api.HandleFunc("PUT /views/{id}", s.handleUpdateView)
	api.HandleFunc("DELETE /views/{id}", s.handleDeleteView)

	// Workflows.
	api.HandleFunc("GET /workflows", s.handleListWorkflows)
	api.HandleFunc("GET /workflows/{key}", s.handleGetWorkflow)
	api.HandleFunc("GET /tasks/{id}/transitions", s.handleTaskTransitions)
	api.HandleFunc("GET /tasks/{id}/history", s.handleTaskHistory)
	api.HandleFunc("GET /tasks/{id}/timeline", s.handleTaskTimeline)
	api.HandleFunc("GET /tasks/{id}/reactions", s.handleListTaskReactions)
	api.HandleFunc("POST /tasks/{id}/reactions", s.handleToggleTaskReaction)
	api.HandleFunc("GET /tasks/{id}/versions", s.handleTaskVersions)

	// Saved card queries (per user, optionally shared).
	api.HandleFunc("GET /saved-searches", s.handleListSavedSearches)
	api.HandleFunc("POST /saved-searches", s.handleCreateSavedSearch)
	api.HandleFunc("GET /saved-searches/{id}", s.handleGetSavedSearch)
	api.HandleFunc("PUT /saved-searches/{id}", s.handleUpdateSavedSearch)
	api.HandleFunc("DELETE /saved-searches/{id}", s.handleDeleteSavedSearch)

	// Task types and tasks.
	api.HandleFunc("GET /task-types", s.handleListTaskTypes)
	api.HandleFunc("POST /task-types", s.handleCreateTaskType)
	api.HandleFunc("GET /milestones", s.handleListMilestones)
	api.HandleFunc("POST /milestones", s.handleCreateMilestone)
	api.HandleFunc("GET /milestones/{id}", s.handleGetMilestone)
	api.HandleFunc("PUT /milestones/{id}", s.handleUpdateMilestone)
	api.HandleFunc("DELETE /milestones/{id}", s.handleDeleteMilestone)
	api.HandleFunc("PUT /milestones/{id}/tasks/{taskId}", s.handleAssignMilestone)
	api.HandleFunc("DELETE /milestones/{id}/tasks/{taskId}", s.handleUnassignMilestone)
	api.HandleFunc("GET /milestones/{id}/release-notes", s.handleMilestoneReleaseNotes)

	api.HandleFunc("GET /card-templates", s.handleListCardTemplates)
	api.HandleFunc("POST /card-templates", s.handleCreateCardTemplate)
	api.HandleFunc("GET /card-templates/{id}", s.handleGetCardTemplate)
	api.HandleFunc("PUT /card-templates/{id}", s.handleUpdateCardTemplate)
	api.HandleFunc("DELETE /card-templates/{id}", s.handleDeleteCardTemplate)
	api.HandleFunc("GET /tasks", s.handleListTasks)
	api.HandleFunc("POST /tasks", s.handleCreateTask)
	// Triage inbox: new cards wait here until accepted, assigned,
	// duplicated or declined; boards hide them meanwhile.
	api.HandleFunc("GET /triage", s.handleListTriage)
	api.HandleFunc("POST /triage/actions", s.handleTriageActions)
	api.HandleFunc("GET /tasks/{id}", s.handleGetTask)
	api.HandleFunc("GET /tasks/{id}/engagement", s.handleTaskEngagement)
	api.HandleFunc("POST /tasks/{id}/watch", s.handleWatchTask)
	api.HandleFunc("DELETE /tasks/{id}/watch", s.handleUnwatchTask)
	api.HandleFunc("POST /tasks/{id}/vote", s.handleVoteTask)
	api.HandleFunc("DELETE /tasks/{id}/vote", s.handleUnvoteTask)
	api.HandleFunc("PUT /tasks/{id}", s.handleUpdateTask)
	api.HandleFunc("DELETE /tasks/{id}", s.handleArchiveTask)
	api.HandleFunc("POST /tasks/{id}/transitions", s.handleTaskTransition)
	api.HandleFunc("POST /tasks/{id}/revert", s.handleRevertTaskState)
	api.HandleFunc("POST /tasks/{id}/cancel", s.handleCancelTask)
	api.HandleFunc("POST /tasks/{id}/reopen", s.handleReopenTask)
	api.HandleFunc("POST /tasks/{id}/restore", s.handleRestoreTask)
	api.HandleFunc("GET /tasks/{id}/comments", s.handleListComments)
	api.HandleFunc("POST /tasks/{id}/comments", s.handleAddComment)
	// --- Threaded comments (KOS-IMP-06) ---
	api.HandleFunc("POST /tasks/{id}/comments/{commentId}/resolve", s.handleResolveComment)
	api.HandleFunc("POST /tasks/{id}/comments/{commentId}/unresolve", s.handleUnresolveComment)
	api.HandleFunc("GET /tasks/{id}/relationships", s.handleListTaskRelationships)
	api.HandleFunc("POST /tasks/{id}/relationships", s.handleCreateTaskRelationship)
	api.HandleFunc("DELETE /task-relationships/{id}", s.handleDeleteTaskRelationship)
	api.HandleFunc("GET /tasks/{id}/attachments", s.handleListAttachments)
	api.HandleFunc("POST /tasks/{id}/attachments", limits.Transfer(s.config.TransferTimeout, s.handleAddAttachment))
	api.HandleFunc("GET /tasks/{id}/worklogs", s.handleListWorklogs)
	api.HandleFunc("POST /tasks/{id}/worklogs", s.handleCreateWorklog)
	api.HandleFunc("PUT /tasks/{id}/worklogs/{worklogId}", s.handleUpdateWorklog)
	api.HandleFunc("DELETE /tasks/{id}/worklogs/{worklogId}", s.handleDeleteWorklog)
	api.HandleFunc("GET /worklogs/rollup", s.handleWorklogRollup)
	api.HandleFunc("GET /components", s.handleListComponents)
	api.HandleFunc("POST /components", s.handleCreateComponent)
	api.HandleFunc("PUT /components/{id}", s.handleUpdateComponent)
	api.HandleFunc("DELETE /components/{id}", s.handleDeleteComponent)
	api.HandleFunc("GET /versions", s.handleListReleaseVersions)
	api.HandleFunc("POST /versions", s.handleCreateReleaseVersion)
	api.HandleFunc("PUT /versions/{id}", s.handleUpdateReleaseVersion)
	api.HandleFunc("DELETE /versions/{id}", s.handleDeleteReleaseVersion)
	api.HandleFunc("PUT /tasks/{id}/classification", s.handleSetClassification)
	api.HandleFunc("GET /attachments/{id}/content", limits.Transfer(s.config.TransferTimeout, s.handleGetAttachmentContent))
	api.HandleFunc("DELETE /attachments/{id}", s.handleDeleteAttachment)

	// Tags.
	api.HandleFunc("GET /tag-categories", s.handleListTagCategories)
	api.HandleFunc("POST /tag-categories", s.handleCreateTagCategory)
	api.HandleFunc("GET /tags", s.handleListTags)
	api.HandleFunc("POST /tags", s.handleUpsertTag)
	api.HandleFunc("POST /tags/bind", s.handleTagTarget)
	api.HandleFunc("POST /tags/unbind", s.handleUntagTarget)
	api.HandleFunc("GET /tags/for-target", s.handleTagsForTarget)

	// Entities.
	api.HandleFunc("GET /entity-types", s.handleListEntityTypes)
	api.HandleFunc("POST /entity-types", s.handleUpsertEntityType)
	api.HandleFunc("GET /entities", s.handleListEntities)
	api.HandleFunc("POST /entities", s.handleCreateEntity)
	api.HandleFunc("GET /entities/{id}", s.handleGetEntity)
	api.HandleFunc("PUT /entities/{id}", s.handleUpdateEntity)
	api.HandleFunc("DELETE /entities/{id}", s.handleArchiveEntity)
	api.HandleFunc("GET /entities/{id}/relationships", s.handleListEntityRelationships)
	api.HandleFunc("POST /entity-relationships", s.handleCreateEntityRelationship)

	// Agents (administration) and the agent-facing API (PRD 20.3).
	api.HandleFunc("GET /agents", s.handleListAgents)
	api.HandleFunc("POST /agents", s.handleRegisterAgent)
	api.HandleFunc("GET /agents/{id}", s.handleGetAgent)
	api.HandleFunc("PUT /agents/{id}", s.handleUpdateAgent)
	api.HandleFunc("GET /agent/capabilities", s.handleAgentCapabilities)
	api.HandleFunc("GET /agent/me", s.handleAgentMe)
	api.HandleFunc("GET /agent/tasks", s.handleAgentDiscoverTasks)
	api.HandleFunc("POST /agent/tasks", s.handleAgentFileTask)
	api.HandleFunc("GET /agent/tasks/filed", s.handleAgentListFiledTasks)
	api.HandleFunc("POST /agent/tasks/{id}/claim", s.handleAgentClaimTask)
	api.HandleFunc("POST /agent/tasks/{id}/release", s.handleAgentReleaseTask)
	api.HandleFunc("POST /agent/tasks/{id}/complete", s.handleAgentCompleteTask)
	api.HandleFunc("POST /agent/tasks/{id}/comments", s.handleAgentAddComment)
	api.HandleFunc("GET /agent/tasks/{id}/transitions", s.handleTaskTransitions)
	api.HandleFunc("POST /agent/tasks/{id}/delegate", s.handleAgentDelegate)
	api.HandleFunc("GET /agent/executions", s.handleListAgentExecutions)
	api.HandleFunc("POST /agent/executions/{id}/progress", s.handleAgentExecutionProgress)
	api.HandleFunc("POST /agent/executions/{id}/complete", s.handleAgentExecutionComplete)
	api.HandleFunc("POST /agent/executions/{id}/fail", s.handleAgentExecutionFail)

	// Review workflow and agent handoffs (KOS-IMP-04, KOS-IMP-05).
	api.HandleFunc("POST /tasks/{id}/review-requests", s.handleRequestReview)
	api.HandleFunc("GET /tasks/{id}/reviews", s.handleListReviews)
	api.HandleFunc("POST /tasks/{id}/review-verdicts", s.handleRecordReviewVerdict)
	api.HandleFunc("GET /review-queue", s.handleReviewQueue)
	api.HandleFunc("POST /tasks/{id}/handoffs", s.handleCreateHandoff)
	api.HandleFunc("GET /tasks/{id}/handoffs", s.handleListHandoffs)

	// --- Agent presence and board activity feed (KOS-IMP-07) ---
	api.HandleFunc("POST /agent/presence", s.handleAgentHeartbeat)
	api.HandleFunc("GET /agent/presence", s.handleListAgentPresence)
	api.HandleFunc("GET /boards/{id}/activity", s.handleBoardActivity)
	api.HandleFunc("GET /analytics", s.handleAnalyticsReport)

	// --- Agent event subscriptions and stream (KOS-IMP-28) ---
	api.HandleFunc("POST /agent/subscriptions", s.handleCreateAgentSubscription)
	api.HandleFunc("GET /agent/subscriptions", s.handleListAgentSubscriptions)
	api.HandleFunc("GET /agent/subscriptions/{id}", s.handleGetAgentSubscription)
	api.HandleFunc("PATCH /agent/subscriptions/{id}", s.handleUpdateAgentSubscription)
	api.HandleFunc("DELETE /agent/subscriptions/{id}", s.handleDeleteAgentSubscription)
	api.HandleFunc("GET /agent/events", s.handleListAgentEvents)
	api.HandleFunc("GET /agent/events/stream", limits.LongLived(s.handleAgentEventStream))
	api.HandleFunc("POST /agent/events/{id}/ack", s.handleAckAgentEvent)

	// Agent endpoints and agent-to-agent messages (KOS-IMP-36).
	api.HandleFunc("PUT /agent/endpoints", s.handlePublishEndpoint)
	api.HandleFunc("GET /agent/endpoints", s.handleListEndpoints)
	api.HandleFunc("DELETE /agent/endpoints/{id}", s.handleWithdrawEndpoint)
	api.HandleFunc("GET /agent/topics", s.handleListTopics)
	api.HandleFunc("PUT /agent/topics/{topic}", s.handleSubscribeTopic)
	api.HandleFunc("DELETE /agent/topics/{topic}", s.handleUnsubscribeTopic)
	api.HandleFunc("POST /agent/messages", s.handleSendMessage)
	api.HandleFunc("GET /agent/messages", limits.LongLived(s.handleReceiveMessages))
	api.HandleFunc("GET /agent/messages/stream", limits.LongLived(s.handleMessageStream))
	api.HandleFunc("POST /agent/messages/{id}/ack", s.handleAckMessage)
	api.HandleFunc("POST /agent/tickets", s.handleIssueTicket)
	api.HandleFunc("POST /agent/tickets/verify", s.handleVerifyTicket)

	// Automations.
	api.HandleFunc("GET /automations", s.handleListAutomations)
	api.HandleFunc("GET /automations/catalog", s.handleAutomationCatalog)
	api.HandleFunc("GET /automations/routing-schema", s.handleAutomationRoutingSchema)
	api.HandleFunc("POST /automations", s.handleCreateAutomation)
	api.HandleFunc("POST /automations/schedule-preview", s.handlePreviewSchedule)
	api.HandleFunc("POST /automations/routing-warnings", s.handleAnalyzeAutomationRouting)
	api.HandleFunc("GET /automations/{id}", s.handleGetAutomation)
	api.HandleFunc("PUT /automations/{id}", s.handleUpdateAutomation)
	api.HandleFunc("DELETE /automations/{id}", s.handleDeleteAutomation)
	api.HandleFunc("GET /automations/{id}/runs", s.handleListAutomationRuns)
	api.HandleFunc("GET /automations/{id}/runs/{runId}", s.handleGetAutomationRun)
	api.HandleFunc("POST /automations/{id}/runs/{runId}/retry", s.handleRetryAutomationRun)
	api.HandleFunc("POST /automations/{id}/runs/{runId}/replay", s.handleReplayAutomationRun)
	api.HandleFunc("POST /automations/{id}/dry-run", s.handleDryRunAutomation)
	api.HandleFunc("GET /automations/{id}/alert-state", s.handleGetAutomationAlertState)
	api.HandleFunc("GET /automations/{id}/alerts", s.handleListAutomationAlerts)
	api.HandleFunc("GET /automations/{id}/routing-audit", s.handleListRoutingAudit)
	api.HandleFunc("GET /automations/{id}/routing-audit/export", s.handleExportRoutingAudit)
	api.HandleFunc("POST /automations/{id}/alert-mute", s.handleMuteAutomationAlerts)
	api.HandleFunc("DELETE /automations/{id}/alert-mute", s.handleUnmuteAutomationAlerts)
	api.HandleFunc("POST /automations/{id}/test-alert", s.handleTestAutomationAlert)
	api.HandleFunc("POST /automations/{id}/simulate-routing", s.handleSimulateAutomationRouting)

	// Notifications.
	api.HandleFunc("GET /notifications", s.handleListNotifications)
	api.HandleFunc("POST /notifications/{id}/read", s.handleMarkNotificationRead)
	api.HandleFunc("GET /notification-rules", s.handleListNotificationRules)
	api.HandleFunc("POST /notification-rules", s.handleUpsertNotificationRule)

	// Agent inbox (KOS-IMP-03): recipient-scoped, filterable notification
	// inbox with mark-read, mark-all-read and unread counts.
	api.HandleFunc("GET /inbox", s.handleGetInbox)
	api.HandleFunc("GET /inbox/counts", s.handleInboxCounts)
	api.HandleFunc("POST /inbox/{id}/read", s.handleMarkInboxRead)
	api.HandleFunc("POST /inbox/read-all", s.handleMarkAllInboxRead)

	// --- Webhook delivery (KOS-IMP-19) ---
	// Outgoing webhooks: endpoint CRUD + enable/disable, a queued test
	// delivery, and the delivery record log. HTTP delivery itself runs in
	// the worker, never in a handler.
	api.HandleFunc("GET /failed-steps", s.handleListFailedSteps)
	api.HandleFunc("POST /failed-steps/retry", s.handleRetryFailedSteps)
	api.HandleFunc("POST /failed-steps/dismiss", s.handleDismissFailedSteps)
	api.HandleFunc("GET /webhooks", s.handleListWebhooks)
	api.HandleFunc("POST /webhooks", s.handleCreateWebhook)
	api.HandleFunc("GET /webhooks/{id}", s.handleGetWebhook)
	api.HandleFunc("PATCH /webhooks/{id}", s.handleUpdateWebhook)
	api.HandleFunc("DELETE /webhooks/{id}", s.handleDeleteWebhook)
	api.HandleFunc("POST /webhooks/{id}/test", s.handleTestWebhook)
	api.HandleFunc("GET /webhooks/deliveries", s.handleListWebhookDeliveries)
	api.HandleFunc("GET /webhooks/deliveries/{id}", s.handleGetWebhookDelivery)

	// --- Email delivery (KOS-IMP-35) ---
	// Recipient-scoped audit of queued and attempted emails. The worker sends
	// them; handlers only read the records.
	api.HandleFunc("GET /email/deliveries", s.handleListEmailDeliveries)
	api.HandleFunc("GET /email/deliveries/{id}", s.handleGetEmailDelivery)

	// Inbox follow-up (KOS-NEXT-6): grouping by task/thread, live SSE
	// stream, per-identity preferences and mute/snooze.
	api.HandleFunc("GET /inbox/groups", s.handleInboxGroups)
	api.HandleFunc("POST /inbox/groups/{resourceType}/{resourceId}/read", s.handleMarkInboxGroupRead)
	api.HandleFunc("GET /inbox/stream", limits.LongLived(s.handleInboxStream))
	api.HandleFunc("GET /notification-preferences", s.handleListNotificationPreferences)
	api.HandleFunc("PUT /notification-preferences", s.handleUpdateNotificationPreferences)
	api.HandleFunc("DELETE /notification-preferences/{eventType}/{channel}", s.handleDeleteNotificationPreference)
	api.HandleFunc("GET /notification-mutes", s.handleListNotificationMutes)
	api.HandleFunc("POST /notification-mutes", s.handleCreateNotificationMute)
	api.HandleFunc("DELETE /notification-mutes/{id}", s.handleDeleteNotificationMute)

	// Audit / activity.
	api.HandleFunc("GET /activity", s.handleListActivity)
	api.HandleFunc("GET /roles", s.handleListRoles)
	api.HandleFunc("GET /policies/rules", s.handleListPolicyRules)

	// Search.
	api.HandleFunc("GET /search", s.handleSearch)

	// WebSocket endpoint (token via query param, see hub).
	if s.hub != nil {
		mux.HandleFunc("GET /api/v1/ws", s.hub.HandleWS)
	}

	mux.Handle("/api/v1/", http.StripPrefix("/api/v1", s.requireAuth(api)))

	// Wrap: request id -> gzip -> recover -> log -> cors -> auth. gzip sits
	// outside recover so a panic's error response is written through the
	// compressor rather than after a partially written stream.
	handler := requestIDMiddleware(gzipMiddleware(recoverMiddleware(s.logger, loggingMiddleware(s.logger,
		limits.Unavailable(busyBody, noStoreMiddleware(corsMiddleware(s.authMiddleware(mux))))))))
	// Observability wraps the whole chain: the span covers auth, routing and
	// the handler; the metrics recorder sits just inside it.
	if s.config.Metrics != nil {
		handler = s.config.Metrics.Middleware(handler)
	}
	if s.config.Tracer != nil {
		handler = s.config.Tracer.Middleware(handler)
	}
	return handler
}

// handleHealth reports service and database status. It answers 200 in any case:
// a server with a problem mostly works and must not be restarted for it.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := contextWithTimeout(r)
	defer cancel()
	status := "ok"
	if missing, err := s.store.MissingSchema(ctx); err != nil || len(missing) > 0 || s.store.Ping(ctx) != nil {
		status = "degraded"
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": status, "version": "1.5.0"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	memberships, err := s.identities.ListMemberships(r.Context(), idn.TenantID, idn.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	identity, err := s.identities.GetIdentity(r.Context(), idn.TenantID, idn.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"identity": identity, "memberships": memberships})
}

func jsonMarshal(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

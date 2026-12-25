# Domain Model

The single most important distinction in KanbanOS is between
**configuration records** and **operational records** (PRD 2.2). Mixing them
is the root disease of conventional task tools; this codebase keeps them in
separate tables, packages, and API surfaces.

## Configuration vs operational records

| Aspect | Configuration records | Operational records |
|--------|----------------------|---------------------|
| What | hierarchies schemas, workflows, task types, entity types, board types, automations, policies, naming, templates, views | tasks, entities, hierarchy nodes, agent executions, notifications, audit events |
| Where | `configuration_definitions` + `configuration_versions` (document JSONB), materialized into engine tables on publish | dedicated per-engine tables |
| Mutability | immutable published versions; drafts editable; republish creates a new version | mutable with optimistic concurrency (`version`), audit trail |
| Identity | definition id + domain + key + version | row id + tenant + workspace |
| Lives under | `internal/domain/configuration` + engine packages | engine domain packages (`domain/task`, ...) |

Runtime tables materialized on publication: `hierarchy_node_types`,
`hierarchy_relationship_rules`, `workflow_definitions` (published snapshot),
`task_type_definitions`, `board_definitions`/`board_types`. The source of
truth stays in `configuration_versions`; engine tables are the fast,
queryable projection (see
[configuration engine](configuration-engine.md)).

## Per-engine model summary

### Configuration (`domain/configuration`)
`Definition{ID, TenantID, WorkspaceID, Domain, Key, ParentID, ParentVersion,
ScopeType, ScopeID, LatestVersion, Status}` and
`Version{ID, DefinitionID, Version, Status(draft|published), Document
(json.RawMessage), ChangeSummary, CreatedBy, PublishedBy, PublishedAt}`.
Invariants: versions are append-only; publish requires validation to pass;
inheritance chains must be acyclic.

### Hierarchy (`domain/hierarchy`)
`Node{TenantID, WorkspaceID, SchemaID, NodeTypeKey, ParentID, Name, Metadata,
Path, Depth, Position, ArchivedAt}`; `NodeType{Key, LabelSingular,
LabelPlural, IsContainer, IsBoard, MetadataSchema, ...}`; relationship rules
(`parent_key, child_key, required, ordered`). Invariants: `Path` is
`/id1/id2/.../idN/` ending with the node's own id; depth == path segment
count - 1; a node's type must appear as a legal child of its parent's type;
cycles impossible by construction (path-prefix check on move).

### Workflow (`domain/workflow`)
`DefinitionDocument{Name, InitialState, States[], Transitions[]}`,
`State{Key, Label, Category(open|active|done|cancelled), IsInitial,
IsTerminal}`, `Transition{Key, From, To, RequiredPermissions, Rules,
RequiredFields, Guards[], AssignOnEnter, NotifyOnEnter, AutomaticActions,
AuditNote}`, `Guard{Type, Field, Config}` with 9 `GuardType` constants;
`Instance{TaskID, WorkflowKey, WorkflowVersion, CurrentState, EnteredAt}`;
immutable `History` rows. Invariants: guard evaluation is interpreted only
(`EvaluateGuard` switch, no user code); every task state change goes through
a transition; history is append-only. See
[workflow engine](workflow-engine.md).

### Task (`domain/task`)
`Task{Number, TypeKey, Title, WorkflowKey, WorkflowVersion, StateKey,
Priority, AssigneeIDs[], ReporterID, CreatorID, BoardID, NodeID, ParentID,
Start/DueDate, Estimate/ActualMinutes, Attributes(jsonb), Tags[], Version,
ArchivedAt}`. Invariants: `version` increments on every write; transitions
validated against the workflow; per-workspace `number` from
`workspace_sequences`; claims are atomic conditional updates.
`Comment{Body, Internal, Mentions[], ParentCommentID, ResolvedAt,
ResolvedBy, ResolutionNote}` threads under a parent (flat comments stay
valid); `ReviewRequest{RequestedBy, ReviewerID, Status, Verdict, Summary}`
and `Handoff{FromIdentityID, FromRole, ToIdentityID, ToRole, Summary,
Decisions[], ArtifactLinks[], OpenQuestions[], TaskState}` are operational
records attached to a task.

### Board (`domain/board`)
`BoardDefinition{Key, TypeKey, WorkflowKey, TaskTypes[], OwnerNodeID,
Columns[{Key, Label, StateKeys[], Position, WipLimit, ...}], Swimlanes{Mode,
FieldKey}, Filters, Wip{BoardLevel, Behavior, Notify}, DefaultView,
AllowedViews[], CardFields[]}`. Invariants: columns reference workflow state
keys but the board is not coupled to a specific workflow version; snapshot
computes `wip_usage` and `over_limit` per column; the board activity feed
merges task events, comments, transitions and presence entries.

### Entity (`domain/entity`)
`EntityType{Key, IsHierarchyBound, BoundNodeTypes[], Attributes[AttributeDef]}`;
`Entity{TypeKey, HierarchyNodeID, Title, Status, Attributes(jsonb)}`;
`AttributeType` vocabulary of 23 types (text ... formula, rating, currency).
Invariants: attribute values validate against the type schema; `formula`
attributes are interpreted by the safe evaluator (typed AST, whitelisted
functions, no code execution), depend on other attributes with cycle
rejection, and are recomputed on write and read (COVERAGE 11).

### Policy (`domain/policy`)
`Role{Key, Permissions[], IsSystem}`, `Rule{Effect(allow|deny), Actions[],
ResourceType, Condition, Priority, Enabled}` with 7 condition types,
`Subject`, `Resource`, `Decision{Allowed, Reason, MatchedRules}`,
`InheritanceMode(inherit|extend|restrict|override)`. Invariants: decisions
always carry a reason; deny rules win by priority; permission strings come
from the fixed action vocabulary.

### Agent (`domain/agent`)
`AgentProfile{Provider, Model, Runtime, Capabilities[], SupportedTools[],
Endpoint, Status, MaxConcurrentTasks, MaxConcurrentExecutions,
MaxActiveDelegations, ActiveTasks}`; `Execution{TaskID, ParentID, Status,
InputRefs[], OutputRefs[], Error, TokenUsage, CostInfo, Logs[], StartedAt,
FinishedAt}`; `Presence{Status, ActiveTaskCount, TaskIDs, LastSeenAt}`
heartbeats (self-only) that also feed the board activity feed; delegation
records with audit. Invariants: an agent claims at most `MaxConcurrentTasks`;
claims are atomic; executions are immutable once completed/failed except for
progress logs.

### Event / Audit (`domain/event`, `domain/audit`)
`Event{Type, TenantID, AggregateType, AggregateID, Seq, ActorType, ActorID,
Payload, CreatedAt}` -- vocabulary is a fixed constant list in
`domain/event/models.go` (task.*, board.*, hierarchy.node.*, entity.*,
comment.created/resolved/unresolved, approval.requested,
task.review.requested/verdict, task.handoff.created, agent.presence,
agent.execution.*, attachment.created, configuration.published,
automation.executed, notification.created). `AuditEvent{ActorType(human|
agent|service_account|system), Action, ResourceType, ResourceID, Before,
After, CorrelationID, Source(rest|mcp|websocket|worker), IP}`.

## Cross-cutting invariants

1. Every record carries `tenant_id`; repos filter on it unconditionally.
2. Soft delete is `archived_at` (hierarchy nodes, tasks, entities, boards)
   with explicit restore; credentials instead have `status` + revocation.
3. JSONB columns (`attributes`, `metadata`, `document`, `payload`) follow the
   rules in [docs/development/database.md](../development/database.md).
4. Money-free, timezone-free logic: timestamps are UTC instants; tenant
   timezone lives in tenant config for presentation.

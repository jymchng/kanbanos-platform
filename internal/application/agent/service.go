// Package agent implements the AI agent engine (PRD 18): agent profiles,
// capability-matched work discovery, atomic claims with concurrency limits,
// execution records, and delegation.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	appidentity "github.com/kanbanos/platform/internal/application/identity"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	devent "github.com/kanbanos/platform/internal/domain/event"
	didentity "github.com/kanbanos/platform/internal/domain/identity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Repository abstracts agent persistence.
type Repository interface {
	UpsertProfile(ctx context.Context, p *dagent.Profile) error
	GetProfile(ctx context.Context, tenantID, agentID string) (*dagent.Profile, error)
	ListProfiles(ctx context.Context, tenantID string, status *dagent.Status, page pagination.PageRequest) ([]dagent.Profile, int64, error)
	// IncrementActiveTasks atomically checks the concurrency limit and
	// increments the counter; returns false when the agent is at its limit
	// (PRD 18.7).
	IncrementActiveTasks(ctx context.Context, tenantID, agentID string) (bool, error)
	// RecountActiveTasks sets the counter to the number of cards that the agent
	// has an open execution for.
	RecountActiveTasks(ctx context.Context, tenantID, agentID string) error
	// LockAgent makes other claims, releases and execution results of the agent
	// wait until the transaction ends. An identity without a profile is no error.
	LockAgent(ctx context.Context, tenantID, agentID string) error
	CountRunningExecutions(ctx context.Context, tenantID, agentID string) (int, error)

	UpsertCapability(ctx context.Context, tenantID string, c *dagent.Capability) error
	ListCapabilities(ctx context.Context, tenantID string) ([]dagent.Capability, error)

	// Presence is the heartbeat surface: last-seen, status and active work
	// per agent identity, plus an append-only history for activity feeds.
	UpsertPresence(ctx context.Context, p *dagent.Presence) error
	BoardIDsForTasks(ctx context.Context, tenantID string, taskIDs []string) ([]string, error)
	InsertPresenceEvent(ctx context.Context, e *dagent.PresenceEvent) error
	ListPresence(ctx context.Context, tenantID string, activeSince time.Time, status *dagent.Status, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dagent.Presence, int64, error)

	CreateExecution(ctx context.Context, e *dagent.Execution) error
	GetExecution(ctx context.Context, tenantID, executionID string) (*dagent.Execution, error)
	UpdateExecution(ctx context.Context, e *dagent.Execution) error
	// OpenExecution returns the agent's newest open execution for a card, or nil.
	OpenExecution(ctx context.Context, tenantID, agentID, taskID string) (*dagent.Execution, error)
	CancelOpenExecutions(ctx context.Context, tenantID, agentID, taskID string) error
	ListExecutions(ctx context.Context, tenantID string, f ExecutionFilter, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dagent.Execution, int64, error)

	CreateDelegation(ctx context.Context, d *dagent.Delegation) error
	GetDelegation(ctx context.Context, tenantID, delegationID string) (*dagent.Delegation, error)
	ListDelegations(ctx context.Context, tenantID string, coordinatorID *string, page pagination.PageRequest) ([]dagent.Delegation, int64, error)

	// Structured handoff notes between roles/identities (KOS-IMP-05).
	CreateHandoff(ctx context.Context, h *dagent.Handoff) error
	ListHandoffs(ctx context.Context, tenantID, taskID string) ([]dagent.Handoff, error)

	// Agent-filed card provenance (KOS-IMP-30).
	CreateFiledCard(ctx context.Context, c *dagent.FiledCard) error
	ListFiledCards(ctx context.Context, tenantID, agentID string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]FiledCardView, int64, error)
}

// TaskClaimer is the task-engine surface used for atomic claims.
type TaskClaimer interface {
	Get(ctx context.Context, tenantID, taskID string) (*dtask.Task, error)
	ClaimForAgent(ctx context.Context, tenantID, taskID, agentID string, expectedVersion int) (*dtask.Task, error)
	ReleaseForAgent(ctx context.Context, tenantID, taskID, agentID string, expectedVersion int) (*dtask.Task, error)
	CompleteTask(ctx context.Context, tenantID, taskID string, in apptask.CompleteInput) (*dtask.Task, error)
	List(ctx context.Context, tenantID string, f dtask.Filter, page pagination.PageRequest) (pagination.Page[dtask.Task], error)
}

// TaskTypeReader resolves task types for capability matching.
type TaskTypeReader interface {
	Get(ctx context.Context, tenantID, key string) (*dtask.TaskType, error)
}

// TaskFiler is the task-engine surface used to file a card. It is implemented
// by application/task.Service: Create runs the normal create rules (policy,
// workflow instance, task.created event) and LinkAsOrigin writes the
// provenance relationship.
type TaskFiler interface {
	Create(ctx context.Context, in apptask.CreateInput) (*dtask.Task, error)
	LinkAsOrigin(ctx context.Context, tenantID, fromTaskID, originTaskID, typeKey string) (*dtask.TaskRelationship, error)
}

// BoardReader resolves board definitions for board visibility checks.
// Implemented by application/board.Service.
type BoardReader interface {
	Get(ctx context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error)
}

// IdentityWriter creates agent identities and memberships. Implemented by
// application/identity.Service.
type IdentityWriter interface {
	CreateAgentIdentity(ctx context.Context, tenantID string, in appidentity.RegisterUserInput) (*didentity.Identity, error)
	GrantMembership(ctx context.Context, tenantID string, in appidentity.GrantMembershipInput) (*didentity.Membership, error)
}

// Enforcer is the authorization boundary.
type Enforcer interface {
	Authorize(ctx context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision
	ReadScope(ctx context.Context, tenantID string) (dpolicy.ReadScope, error)
}

// Events publishes domain events.
type Events interface {
	Publish(ctx context.Context, evt devent.Event) error
}

// TxRunner runs fn in a database transaction.
type TxRunner interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Service implements agent use cases.
type Service struct {
	repo       Repository
	tasks      TaskClaimer
	types      TaskTypeReader
	identities IdentityWriter
	enforcer   Enforcer
	events     Events
	tx         TxRunner
	filer      TaskFiler
	boards     BoardReader
}

// Option customizes a Service at construction time without widening every
// existing call site.
type Option func(*Service)

// WithTaskFiler enables filing cards from the agent API.
func WithTaskFiler(f TaskFiler) Option {
	return func(s *Service) { s.filer = f }
}

// WithBoardReader enables board visibility checks for filed cards.
func WithBoardReader(b BoardReader) Option {
	return func(s *Service) { s.boards = b }
}

func NewService(repo Repository, tasks TaskClaimer, types TaskTypeReader, identities IdentityWriter, enforcer Enforcer, events Events, tx TxRunner, opts ...Option) *Service {
	s := &Service{repo: repo, tasks: tasks, types: types, identities: identities, enforcer: enforcer, events: events, tx: tx}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// RegisterInput creates an agent: identity + profile + credentials are
// handled by the identity engine; this registers the profile.
type RegisterInput struct {
	Username                string          `json:"username"`
	DisplayName             string          `json:"display_name"`
	Description             string          `json:"description"`
	Provider                string          `json:"provider"`
	Model                   string          `json:"model"`
	Runtime                 string          `json:"runtime"`
	Capabilities            []string        `json:"capabilities"`
	SupportedTools          []string        `json:"supported_tools"`
	Endpoint                string          `json:"endpoint"`
	MaxConcurrentTasks      int             `json:"max_concurrent_tasks"`
	MaxConcurrentExecutions int             `json:"max_concurrent_executions"`
	MaxActiveDelegations    int             `json:"max_active_delegations"`
	Metadata                json.RawMessage `json:"metadata"`
}

// RegisterResult returns the profile and the one-time agent token.
type RegisterResult struct {
	Profile dagent.Profile `json:"profile"`
	Token   string         `json:"token"` // plaintext agent token, shown once
}

// RegisterAgent creates an agent identity, profile, and agent token
// credential. Besides configure on agents, the caller needs
// manage_permissions: the identity service checks it when it creates the
// identity and the credential. The token is returned exactly once and only its hash is
// stored (PRD 29.2). Memberships are granted separately so an agent can be
// scoped to a single project without organization-wide access (PRD 16.2).
func (s *Service) RegisterAgent(ctx context.Context, tenantID string, in RegisterInput, tokenIssuer func(ctx context.Context, identityID string) (string, error)) (*RegisterResult, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if dec := s.enforcer.Authorize(ctx, dpolicy.ActionConfigure, "agent", dpolicy.Resource{Type: "agent", TenantID: tenantID}); !dec.Allowed {
		return nil, apperrors.Forbidden("forbidden: %s", dec.Reason)
	}
	if len(in.Capabilities) == 0 {
		return nil, apperrors.Validation("an agent must declare at least one capability").OnField("capabilities")
	}
	if in.MaxConcurrentTasks <= 0 {
		in.MaxConcurrentTasks = 1
	}
	if in.MaxConcurrentExecutions <= 0 {
		in.MaxConcurrentExecutions = 1
	}
	if in.MaxActiveDelegations <= 0 {
		in.MaxActiveDelegations = 1
	}
	now := clock.Now()
	p := &dagent.Profile{
		TenantID:                tenantID,
		Provider:                in.Provider,
		Model:                   in.Model,
		Runtime:                 in.Runtime,
		Capabilities:            in.Capabilities,
		SupportedTools:          in.SupportedTools,
		Endpoint:                in.Endpoint,
		Status:                  dagent.StatusAvailable,
		MaxConcurrentTasks:      in.MaxConcurrentTasks,
		MaxConcurrentExecutions: in.MaxConcurrentExecutions,
		MaxActiveDelegations:    in.MaxActiveDelegations,
		Metadata:                in.Metadata,
		CreatedAt:               now,
		UpdatedAt:               now,
	}
	token := ""
	err := s.tx.InTx(ctx, func(ctx context.Context) error {
		identity, err := s.identities.CreateAgentIdentity(ctx, tenantID, appidentity.RegisterUserInput{
			Username: in.Username, DisplayName: in.DisplayName, Description: in.Description,
		})
		if err != nil {
			return err
		}
		p.ID = identity.ID
		if err := s.repo.UpsertProfile(ctx, p); err != nil {
			return err
		}
		if tokenIssuer != nil {
			token, err = tokenIssuer(ctx, identity.ID)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	_ = idn
	return &RegisterResult{Profile: *p, Token: token}, nil
}

// GrantMembership scopes an agent (or human) to a resource. The identity
// service authorizes it, including the rule against granting above yourself.
func (s *Service) GrantMembership(ctx context.Context, tenantID string, in appidentity.GrantMembershipInput) (*didentity.Membership, error) {
	return s.identities.GrantMembership(ctx, tenantID, in)
}

func (s *Service) GetProfile(ctx context.Context, tenantID, agentID string) (*dagent.Profile, error) {
	return s.repo.GetProfile(ctx, tenantID, agentID)
}

func (s *Service) ListProfiles(ctx context.Context, tenantID string, status *dagent.Status, page pagination.PageRequest) (pagination.Page[dagent.Profile], error) {
	items, total, err := s.repo.ListProfiles(ctx, tenantID, status, page.Normalize())
	if err != nil {
		return pagination.Page[dagent.Profile]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// UpdateProfile edits an agent profile. An agent may change its own status and
// endpoint unless it was disabled. Everything else needs configure, also on
// its own profile: capabilities feed has_capability policy rules, and limits
// are quotas.
func (s *Service) UpdateProfile(ctx context.Context, tenantID, agentID string, in UpdateProfileInput) (*dagent.Profile, error) {
	p, err := s.repo.GetProfile(ctx, tenantID, agentID)
	if err != nil {
		return nil, err
	}
	idn, _ := appctx.IdentityFrom(ctx)
	selfService := idn.ID == agentID && idn.TenantID == tenantID && p.Status != dagent.StatusDisabled &&
		in.Provider == nil && in.Model == nil && in.Capabilities == nil && in.MaxConcurrentTasks == nil
	if !selfService {
		if err := apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "agent", tenantID); err != nil {
			return nil, err
		}
	}
	if in.Provider != nil {
		p.Provider = *in.Provider
	}
	if in.Model != nil {
		p.Model = *in.Model
	}
	if in.Capabilities != nil {
		p.Capabilities = *in.Capabilities
	}
	if in.Endpoint != nil {
		p.Endpoint = *in.Endpoint
	}
	if in.Status != nil {
		p.Status = *in.Status
	}
	if in.MaxConcurrentTasks != nil && *in.MaxConcurrentTasks > 0 {
		p.MaxConcurrentTasks = *in.MaxConcurrentTasks
	}
	p.UpdatedAt = clock.Now()
	if err := s.repo.UpsertProfile(ctx, p); err != nil {
		return nil, err
	}
	return p, nil
}

type UpdateProfileInput struct {
	Provider           *string        `json:"provider"`
	Model              *string        `json:"model"`
	Capabilities       *[]string      `json:"capabilities"`
	Endpoint           *string        `json:"endpoint"`
	Status             *dagent.Status `json:"status"`
	MaxConcurrentTasks *int           `json:"max_concurrent_tasks"`
}

// RegisterCapability registers a capability in the tenant catalogue.
func (s *Service) RegisterCapability(ctx context.Context, tenantID, key, name, description string) (*dagent.Capability, error) {
	if key == "" || name == "" {
		return nil, apperrors.Validation("capability key and name are required")
	}
	c := &dagent.Capability{Key: key, Name: name, Description: description}
	if err := s.repo.UpsertCapability(ctx, tenantID, c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Service) ListCapabilities(ctx context.Context, tenantID string) ([]dagent.Capability, error) {
	return s.repo.ListCapabilities(ctx, tenantID)
}

// HeartbeatInput is an agent presence report. Every field is optional: the
// profile status and active-task counter are used when omitted.
type HeartbeatInput struct {
	Status          *dagent.Status  `json:"status"`
	ActiveTaskCount *int            `json:"active_task_count"`
	TaskIDs         []string        `json:"task_ids"`
	Metadata        json.RawMessage `json:"metadata"`
}

// Heartbeat records that an agent is alive: it upserts the presence row,
// appends a presence event for the activity feed, and publishes an
// agent.presence domain event. Agents may only heartbeat themselves.
func (s *Service) Heartbeat(ctx context.Context, tenantID string, in HeartbeatInput) (*dagent.Presence, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	// The identity must have an agent profile: presence is an agent feature.
	profile, err := s.repo.GetProfile(ctx, tenantID, idn.ID)
	if err != nil {
		return nil, err
	}
	status := profile.Status
	if in.Status != nil {
		if !in.Status.Valid() {
			return nil, apperrors.Validation("invalid agent status %q", string(*in.Status))
		}
		status = *in.Status
	}
	if status == "" {
		status = dagent.StatusAvailable
	}
	active := profile.ActiveTasks
	if in.ActiveTaskCount != nil {
		if *in.ActiveTaskCount < 0 {
			return nil, apperrors.Validation("active_task_count cannot be negative")
		}
		active = *in.ActiveTaskCount
	}
	taskIDs := in.TaskIDs
	if taskIDs == nil {
		taskIDs = []string{}
	}
	now := clock.Now()
	p := &dagent.Presence{
		AgentID: idn.ID, TenantID: tenantID, Status: status,
		ActiveTaskCount: active, TaskIDs: taskIDs, Metadata: in.Metadata,
		LastSeenAt: now, UpdatedAt: now,
	}
	err = s.tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.repo.UpsertPresence(ctx, p); err != nil {
			return err
		}
		boardIDs, err := s.repo.BoardIDsForTasks(ctx, tenantID, taskIDs)
		if err != nil {
			return err
		}
		if err := s.repo.InsertPresenceEvent(ctx, &dagent.PresenceEvent{
			ID: id.NewID(), TenantID: tenantID, AgentID: idn.ID, Status: status,
			ActiveTaskCount: active, TaskIDs: taskIDs, BoardIDs: boardIDs, At: now,
		}); err != nil {
			return err
		}
		return s.events.Publish(ctx, devent.New(tenantID, devent.TypeAgentPresence, "agent", idn.ID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{
				"status": status, "active_task_count": active, "task_ids": taskIDs,
			})))
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// ListActivePresence lists agents seen within activeWithin (default five
// minutes), most recently seen first, with the ids of the cards the caller may
// read.
func (s *Service) ListActivePresence(ctx context.Context, tenantID string, activeWithin time.Duration, status *dagent.Status, page pagination.PageRequest) (pagination.Page[dagent.Presence], error) {
	if activeWithin <= 0 {
		activeWithin = 5 * time.Minute
	}
	req := page.Normalize()
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return pagination.Page[dagent.Presence]{}, err
	}
	items, total, err := s.repo.ListPresence(ctx, tenantID, clock.Now().Add(-activeWithin), status, scope, req)
	if err != nil {
		return pagination.Page[dagent.Presence]{}, err
	}
	return pagination.NewPage(items, total, req), nil
}

// DiscoverWork returns tasks matching the agent's capabilities and
// authorization scope (PRD 18.1, 18.2). Only authorized work is returned.
func (s *Service) DiscoverWork(ctx context.Context, tenantID, agentID string, q dagent.DiscoveryQuery) (pagination.Page[dtask.Task], error) {
	p, err := s.repo.GetProfile(ctx, tenantID, agentID)
	if err != nil {
		return pagination.Page[dtask.Task]{}, err
	}
	if q.Capabilities != nil {
		p.Capabilities = q.Capabilities
	}
	f := dtask.Filter{
		WorkspaceID: q.WorkspaceID,
		BoardID:     q.BoardID,
		NodeID:      q.NodeID,
		Unassigned:  !q.IncludeAssigned,
	}
	if len(p.Capabilities) > 0 {
		// Include all task types; capability matching is applied post-query
		// against the type's required capabilities.
		f.TypeKeys = nil
	}
	page, err := s.tasks.List(ctx, tenantID, f, pagination.PageRequest{Limit: orLimit(q.Limit)})
	if err != nil {
		return pagination.Page[dtask.Task]{}, err
	}
	matched := make([]dtask.Task, 0, len(page.Items))
	for _, t := range page.Items {
		ok, err := capabilityMatch(ctx, s.types, tenantID, t.TypeKey, p.Capabilities)
		if err != nil {
			return pagination.Page[dtask.Task]{}, err
		}
		if ok {
			matched = append(matched, t)
		}
	}
	return pagination.NewPage(matched, int64(len(matched)), pagination.PageRequest{Limit: orLimit(q.Limit)}), nil
}

func capabilityMatch(ctx context.Context, types TaskTypeReader, tenantID, typeKey string, capabilities []string) (bool, error) {
	tt, err := types.Get(ctx, tenantID, typeKey)
	if err != nil {
		return false, err
	}
	if len(tt.RequiredCapabilities) == 0 {
		return true, nil
	}
	set := map[string]bool{}
	for _, c := range capabilities {
		set[c] = true
	}
	for _, req := range tt.RequiredCapabilities {
		if !set[req] {
			return false, nil
		}
	}
	return true, nil
}

// ClaimResult reports a claim outcome.
type ClaimResult struct {
	Task      dtask.Task       `json:"task"`
	Execution dagent.Execution `json:"execution"`
}

// ClaimTask claims a task for the calling agent: capability check,
// concurrency limit (atomic), and an atomic non-conflicting claim with an
// execution record (PRD 18.3, 18.7). A card that the agent already works on is
// returned with its open execution, and nothing changes.
func (s *Service) ClaimTask(ctx context.Context, tenantID, taskID, agentID string, expectedVersion int) (*ClaimResult, error) {
	p, err := s.repo.GetProfile(ctx, tenantID, agentID)
	if err != nil {
		return nil, err
	}
	t, err := s.tasks.Get(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if ok, err := capabilityMatch(ctx, s.types, tenantID, t.TypeKey, p.Capabilities); err != nil {
		return nil, err
	} else if !ok {
		return nil, apperrors.Forbidden("agent %s lacks required capabilities for task type %q", agentID, t.TypeKey)
	}
	var claimed *dtask.Task
	var exec *dagent.Execution
	err = s.tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.repo.LockAgent(ctx, tenantID, agentID); err != nil {
			return err
		}
		var err error
		if exec, err = s.repo.OpenExecution(ctx, tenantID, agentID, taskID); err != nil {
			return err
		}
		if exec != nil {
			claimed, err = s.tasks.ClaimForAgent(ctx, tenantID, taskID, agentID, expectedVersion)
			return err
		}
		if ok, err := s.repo.IncrementActiveTasks(ctx, tenantID, agentID); err != nil {
			return err
		} else if !ok {
			return apperrors.Conflict("agent %s is at its concurrent task limit (%d)", agentID, p.MaxConcurrentTasks)
		}
		if claimed, err = s.tasks.ClaimForAgent(ctx, tenantID, taskID, agentID, expectedVersion); err != nil {
			return err
		}
		if exec, err = s.startExecutionRecord(ctx, tenantID, agentID, taskID, nil); err != nil {
			return err
		}
		return s.events.Publish(ctx, devent.New(tenantID, devent.TypeAgentExecStarted, "agent_execution", exec.ID,
			"agent", agentID, mustJSON(map[string]any{"task_id": taskID, "agent_id": agentID})))
	})
	if err != nil {
		return nil, err
	}
	return &ClaimResult{Task: *claimed, Execution: *exec}, nil
}

// ReleaseTask returns a claimed task and cancels its open execution.
func (s *Service) ReleaseTask(ctx context.Context, tenantID, taskID, agentID string, expectedVersion int) (*dtask.Task, error) {
	var t *dtask.Task
	err := s.tx.InTx(ctx, func(ctx context.Context) (err error) {
		if err = s.repo.LockAgent(ctx, tenantID, agentID); err != nil {
			return err
		}
		if t, err = s.tasks.ReleaseForAgent(ctx, tenantID, taskID, agentID, expectedVersion); err != nil {
			return err
		}
		if err = s.repo.CancelOpenExecutions(ctx, tenantID, agentID, taskID); err != nil {
			return err
		}
		return s.repo.RecountActiveTasks(ctx, tenantID, agentID)
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Service) startExecutionRecord(ctx context.Context, tenantID, agentID, taskID string, parentID *string) (*dagent.Execution, error) {
	// Running-execution concurrency check.
	running, err := s.repo.CountRunningExecutions(ctx, tenantID, agentID)
	if err != nil {
		return nil, err
	}
	p, err := s.repo.GetProfile(ctx, tenantID, agentID)
	if err != nil {
		return nil, err
	}
	if running >= p.MaxConcurrentExecutions {
		return nil, apperrors.Conflict("agent %s is at its concurrent execution limit (%d)", agentID, p.MaxConcurrentExecutions)
	}
	now := clock.Now()
	e := &dagent.Execution{
		ID:         id.NewID(),
		TenantID:   tenantID,
		AgentID:    agentID,
		TaskID:     taskID,
		ParentID:   parentID,
		Status:     dagent.ExecRunning,
		StartedAt:  &now,
		CreatedAt:  now,
		UpdatedAt:  now,
		InputRefs:  []string{},
		OutputRefs: []string{},
		Logs:       []string{},
	}
	if err := s.repo.CreateExecution(ctx, e); err != nil {
		return nil, err
	}
	return e, nil
}

// changeExecution applies change to an open execution and publishes the event
// it returns. A finished execution is a conflict.
func (s *Service) changeExecution(ctx context.Context, tenantID, executionID string, change func(e *dagent.Execution) devent.Event) (*dagent.Execution, error) {
	var e *dagent.Execution
	err := s.tx.InTx(ctx, func(ctx context.Context) (err error) {
		if e, err = s.repo.GetExecution(ctx, tenantID, executionID); err != nil {
			return err
		}
		if err = s.repo.LockAgent(ctx, tenantID, e.AgentID); err != nil {
			return err
		}
		// Another request may have finished it before the lock was ours.
		if e, err = s.repo.GetExecution(ctx, tenantID, executionID); err != nil {
			return err
		}
		if e.Status != dagent.ExecRunning && e.Status != dagent.ExecQueued {
			return apperrors.Conflict("execution %s is already finished (%s)", executionID, e.Status)
		}
		event := change(e)
		e.UpdatedAt = clock.Now()
		if err = s.repo.UpdateExecution(ctx, e); err != nil {
			return err
		}
		if err = s.repo.RecountActiveTasks(ctx, tenantID, e.AgentID); err != nil {
			return err
		}
		return s.events.Publish(ctx, event)
	})
	if err != nil {
		return nil, err
	}
	return e, nil
}

// ProgressInput appends progress to an execution (PRD 18.5).
type ProgressInput struct {
	ExecutionID string `json:"execution_id"`
	Log         string `json:"log"`
}

func (s *Service) AddProgress(ctx context.Context, tenantID string, in ProgressInput) (*dagent.Execution, error) {
	return s.changeExecution(ctx, tenantID, in.ExecutionID, func(e *dagent.Execution) devent.Event {
		e.Logs = append(e.Logs, fmt.Sprintf("[%s] %s", clock.Now().UTC().Format("2006-01-02T15:04:05Z"), in.Log))
		return devent.New(tenantID, devent.TypeAgentExecProgress, "agent_execution", e.ID,
			"agent", e.AgentID, mustJSON(map[string]any{"log": in.Log}))
	})
}

// CompleteExecutionInput closes an execution successfully.
type CompleteExecutionInput struct {
	ExecutionID string          `json:"execution_id"`
	OutputRefs  []string        `json:"output_refs"`
	TokenUsage  json.RawMessage `json:"token_usage"`
	CostInfo    json.RawMessage `json:"cost_info"`
}

func (s *Service) CompleteExecution(ctx context.Context, tenantID string, in CompleteExecutionInput) (*dagent.Execution, error) {
	return s.changeExecution(ctx, tenantID, in.ExecutionID, func(e *dagent.Execution) devent.Event {
		now := clock.Now()
		e.Status = dagent.ExecCompleted
		e.FinishedAt = &now
		e.OutputRefs = in.OutputRefs
		e.TokenUsage = in.TokenUsage
		e.CostInfo = in.CostInfo
		return devent.New(tenantID, devent.TypeAgentExecCompleted, "agent_execution", e.ID,
			"agent", e.AgentID, mustJSON(map[string]any{"task_id": e.TaskID}))
	})
}

// FailExecutionInput closes an execution with an error.
type FailExecutionInput struct {
	ExecutionID string `json:"execution_id"`
	Error       string `json:"error"`
}

func (s *Service) FailExecution(ctx context.Context, tenantID string, in FailExecutionInput) (*dagent.Execution, error) {
	return s.changeExecution(ctx, tenantID, in.ExecutionID, func(e *dagent.Execution) devent.Event {
		now := clock.Now()
		e.Status = dagent.ExecFailed
		e.FinishedAt = &now
		e.Error = in.Error
		return devent.New(tenantID, devent.TypeAgentExecFailed, "agent_execution", e.ID,
			"agent", e.AgentID, mustJSON(map[string]any{"error": in.Error, "task_id": e.TaskID}))
	})
}

// DelegationInput delegates a task from a coordinator agent to another
// agent (PRD 18.6). The optional handoff fields populate the structured
// handoff note created alongside the delegation; all are backward compatible.
type DelegationInput struct {
	TaskID          string `json:"task_id"`
	CoordinatorID   string `json:"coordinator_agent_id"`
	DelegateAgentID string `json:"delegate_agent_id"`
	Note            string `json:"note"`

	FromRole      string   `json:"from_role"`
	ToRole        string   `json:"to_role"`
	Summary       string   `json:"summary"`
	Decisions     []string `json:"decisions"`
	ArtifactLinks []string `json:"artifact_links"`
	OpenQuestions []string `json:"open_questions"`
}

func (s *Service) Delegate(ctx context.Context, tenantID string, in DelegationInput) (*dagent.Delegation, error) {
	if dec := s.enforcer.Authorize(ctx, dpolicy.ActionDelegate, "task", dpolicy.Resource{Type: "task", ID: in.TaskID, TenantID: tenantID, AnyMembership: true}); !dec.Allowed {
		return nil, apperrors.Forbidden("forbidden: %s", dec.Reason)
	}
	delegate, err := s.repo.GetProfile(ctx, tenantID, in.DelegateAgentID)
	if err != nil {
		return nil, err
	}
	if delegate.Status == dagent.StatusDisabled {
		return nil, apperrors.Conflict("delegate agent %s is disabled", in.DelegateAgentID)
	}
	t, err := s.tasks.Get(ctx, tenantID, in.TaskID)
	if err != nil {
		return nil, err
	}
	if ok, err := capabilityMatch(ctx, s.types, tenantID, t.TypeKey, delegate.Capabilities); err != nil {
		return nil, err
	} else if !ok {
		return nil, apperrors.Forbidden("delegate agent lacks required capabilities for task type %q", t.TypeKey)
	}
	now := clock.Now()
	d := &dagent.Delegation{
		ID:                 id.NewID(),
		TenantID:           tenantID,
		CoordinatorAgentID: in.CoordinatorID,
		DelegateAgentID:    in.DelegateAgentID,
		TaskID:             in.TaskID,
		Status:             dagent.ExecQueued,
		Note:               in.Note,
		CreatedAt:          now,
	}
	h := &dagent.Handoff{
		ID:             id.NewID(),
		TenantID:       tenantID,
		TaskID:         in.TaskID,
		FromIdentityID: in.CoordinatorID,
		FromRole:       orDefault(in.FromRole, "coordinator"),
		ToIdentityID:   in.DelegateAgentID,
		ToRole:         orDefault(in.ToRole, "delegate"),
		Summary:        orDefault(in.Summary, orDefault(in.Note, "Delegated task to agent "+in.DelegateAgentID)),
		Decisions:      compactStrings(in.Decisions),
		ArtifactLinks:  compactStrings(in.ArtifactLinks),
		OpenQuestions:  compactStrings(in.OpenQuestions),
		TaskState:      t.StateKey,
		Source:         dagent.HandoffSourceDelegation,
		CreatedBy:      in.CoordinatorID,
		CreatedAt:      now,
	}
	// Delegation and its handoff note commit together so a retry cannot
	// duplicate one without the other.
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.repo.CreateDelegation(tx, d); err != nil {
			return err
		}
		return s.recordHandoff(tx, h)
	})
	if err != nil {
		return nil, err
	}
	return d, nil
}

// HandoffInput is the API input for a manual handoff note (aliased from the
// domain type in the transport layer).
type HandoffInput = dagent.HandoffInput

// CreateHandoff writes a structured handoff note on a task manually. The
// task's current state is captured on the record.
func (s *Service) CreateHandoff(ctx context.Context, tenantID, taskID string, in HandoffInput) (*dagent.Handoff, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.tasks.Get(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if dec := s.enforcer.Authorize(ctx, dpolicy.ActionComment, "task", dpolicy.Resource{Type: "task", ID: taskID, TenantID: tenantID, AnyMembership: true}); !dec.Allowed {
		return nil, apperrors.Forbidden("forbidden: %s", dec.Reason)
	}
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		return nil, apperrors.Validation("summary is required")
	}
	if len(summary) > 5000 {
		return nil, apperrors.Validation("summary must be at most 5000 characters")
	}
	fromID := in.FromIdentityID
	if fromID == "" {
		fromID = idn.ID
	}
	h := &dagent.Handoff{
		ID:             id.NewID(),
		TenantID:       tenantID,
		TaskID:         taskID,
		FromIdentityID: fromID,
		FromRole:       strings.TrimSpace(in.FromRole),
		ToIdentityID:   strings.TrimSpace(in.ToIdentityID),
		ToRole:         strings.TrimSpace(in.ToRole),
		Summary:        summary,
		Decisions:      compactStrings(in.Decisions),
		ArtifactLinks:  compactStrings(in.ArtifactLinks),
		OpenQuestions:  compactStrings(in.OpenQuestions),
		TaskState:      t.StateKey,
		Source:         dagent.HandoffSourceManual,
		CreatedBy:      idn.ID,
		CreatedAt:      clock.Now(),
	}
	err = s.tx.InTx(ctx, func(ctx context.Context) error { return s.recordHandoff(ctx, h) })
	if err != nil {
		return nil, err
	}
	return h, nil
}

// ListHandoffs returns the handoff notes on a task, newest last.
func (s *Service) ListHandoffs(ctx context.Context, tenantID, taskID string) ([]dagent.Handoff, error) {
	return s.repo.ListHandoffs(ctx, tenantID, taskID)
}

// recordHandoff persists a handoff and publishes its event. It must run
// inside the caller's transaction.
func (s *Service) recordHandoff(ctx context.Context, h *dagent.Handoff) error {
	if err := s.repo.CreateHandoff(ctx, h); err != nil {
		return err
	}
	actorType := "system"
	if idn, ok := appctx.IdentityFrom(ctx); ok {
		actorType = string(idn.Type)
	}
	return s.events.Publish(ctx, devent.New(h.TenantID, devent.TypeHandoffCreated, "task", h.TaskID,
		actorType, h.CreatedBy, mustJSON(map[string]any{
			"handoff_id": h.ID, "from_role": h.FromRole, "to_role": h.ToRole, "source": h.Source,
		})))
}

// compactStrings trims entries and drops empties so stored JSONB arrays stay
// clean.
func compactStrings(in []string) []string {
	out := make([]string, 0, len(in))
	for _, v := range in {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func (s *Service) ListExecutions(ctx context.Context, tenantID string, f ExecutionFilter, page pagination.PageRequest) (pagination.Page[dagent.Execution], error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return pagination.Page[dagent.Execution]{}, err
	}
	items, total, err := s.repo.ListExecutions(ctx, tenantID, f, scope, page.Normalize())
	if err != nil {
		return pagination.Page[dagent.Execution]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// ExecutionFilter narrows execution listings.
type ExecutionFilter struct {
	AgentID string                 `json:"agent_id"`
	TaskID  string                 `json:"task_id"`
	Status  dagent.ExecutionStatus `json:"status"`
}

func (s *Service) ListDelegations(ctx context.Context, tenantID string, coordinatorID *string, page pagination.PageRequest) (pagination.Page[dagent.Delegation], error) {
	items, total, err := s.repo.ListDelegations(ctx, tenantID, coordinatorID, page.Normalize())
	if err != nil {
		return pagination.Page[dagent.Delegation]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func orLimit(n int) int {
	if n <= 0 || n > 200 {
		return 50
	}
	return n
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

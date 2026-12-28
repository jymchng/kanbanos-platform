// Package task implements the task engine (PRD 13): configurable task
// types, optimistic-concurrency updates, atomic claims, workflow-guarded
// transitions, comments, relationships, and attachments.
package task

import (
	"context"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	dentity "github.com/kanbanos/platform/internal/domain/entity"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// Repository abstracts task persistence.
type Repository interface {
	Create(ctx context.Context, t *dtask.Task) error
	Get(ctx context.Context, tenantID, taskID string) (*dtask.Task, error)
	Update(ctx context.Context, t *dtask.Task, expectedVersion int) error
	Archive(ctx context.Context, tenantID, taskID string, at time.Time) error
	Restore(ctx context.Context, tenantID, taskID string) error
	List(ctx context.Context, tenantID string, f dtask.Filter, page pagination.PageRequest) ([]dtask.Task, int64, error)
	// Engagement reads one identity's watch/vote state plus the card counts.
	Engagement(ctx context.Context, tenantID, taskID, identityID string) (dtask.Engagement, error)
	Watch(ctx context.Context, tenantID, taskID, identityID string) error
	Unwatch(ctx context.Context, tenantID, taskID, identityID string) error
	Vote(ctx context.Context, tenantID, taskID, identityID string) error
	Unvote(ctx context.Context, tenantID, taskID, identityID string) error
	// Worklogs: per-card time entries and the board/parent rollup.
	ListWorklogs(ctx context.Context, tenantID, taskID string, filter dtask.WorklogFilter) ([]dtask.Worklog, error)
	GetWorklog(ctx context.Context, tenantID, taskID, worklogID string) (*dtask.Worklog, error)
	CreateWorklog(ctx context.Context, entry *dtask.Worklog) error
	UpdateWorklog(ctx context.Context, entry *dtask.Worklog) error
	DeleteWorklog(ctx context.Context, tenantID, taskID, worklogID string) error
	WorklogRollup(ctx context.Context, tenantID, workspaceID, boardID string, from, to *time.Time) (dtask.WorklogRollup, error)
	// Components/versions catalogue and a card's classification links.
	ListComponents(ctx context.Context, tenantID, workspaceID string) ([]dtask.Component, error)
	GetComponent(ctx context.Context, tenantID, componentID string) (*dtask.Component, error)
	CreateComponent(ctx context.Context, component *dtask.Component) error
	UpdateComponent(ctx context.Context, component *dtask.Component) error
	DeleteComponent(ctx context.Context, tenantID, componentID string) error
	ListReleaseVersions(ctx context.Context, tenantID, workspaceID string) ([]dtask.Version, error)
	GetReleaseVersion(ctx context.Context, tenantID, versionID string) (*dtask.Version, error)
	CreateReleaseVersion(ctx context.Context, version *dtask.Version) error
	UpdateReleaseVersion(ctx context.Context, version *dtask.Version) error
	DeleteReleaseVersion(ctx context.Context, tenantID, versionID string) error
	SetClassification(ctx context.Context, tenantID, taskID string, classification dtask.Classification) error
	// ListCursor returns a keyset page in the filter's requested order. The
	// cursor is opaque and optional (nil starts at the first page); the total
	// is still returned so the HTTP envelope keeps its shape.
	ListCursor(ctx context.Context, tenantID string, f dtask.Filter, req pagination.NumberCursorRequest) (pagination.CursorPage[dtask.Task], int64, error)
	// ListForBoard returns up to limit tasks, newest first, and ignores the
	// public page limit; the caller owns the bound.
	ListForBoard(ctx context.Context, tenantID string, f dtask.Filter, limit int) ([]dtask.Task, error)
	CountPerState(ctx context.Context, tenantID string, f dtask.Filter) (map[string]dtask.StateCount, error)
	// Count returns the exact number of tasks matching f.
	Count(ctx context.Context, tenantID string, f dtask.Filter) (int64, error)
	CountByStates(ctx context.Context, tenantID, boardID string, stateKeys []string) (int, error)
	SubtaskStates(ctx context.Context, tenantID, parentID string) (map[string]int, error)
	// StateEnteredAt reports when each task entered its current workflow
	// state, for board aging badges.
	StateEnteredAt(ctx context.Context, tenantID string, taskIDs []string) (map[string]time.Time, error)

	// Milestones / releases (card #165).
	CreateMilestone(ctx context.Context, m *dtask.Milestone) error
	GetMilestone(ctx context.Context, tenantID, milestoneID string) (*dtask.Milestone, error)
	ListMilestones(ctx context.Context, tenantID, workspaceID string) ([]dtask.Milestone, error)
	UpdateMilestone(ctx context.Context, m *dtask.Milestone) error
	DeleteMilestone(ctx context.Context, tenantID, milestoneID string) error
	AssignMilestone(ctx context.Context, tenantID, milestoneID, taskID string) error
	UnassignMilestone(ctx context.Context, tenantID, milestoneID, taskID string) error
	MilestoneTasks(ctx context.Context, tenantID, milestoneID string) ([]dtask.Task, error)
	MilestoneClosedTaskIDs(ctx context.Context, tenantID, milestoneID string) ([]string, error)

	CreateRelationship(ctx context.Context, r *dtask.TaskRelationship) error
	ListRelationships(ctx context.Context, tenantID, taskID string) ([]dtask.TaskRelationship, error)
	GetRelationship(ctx context.Context, tenantID, relID string) (*dtask.TaskRelationship, error)
	DeleteRelationship(ctx context.Context, tenantID, relID string) error
	ListBoardDependencies(ctx context.Context, tenantID, boardID string, shown []string) ([]dtask.TaskRelationship, error)
	// LockTaskTree serializes parent changes within a tenant until the
	// ambient transaction ends.
	LockTaskTree(ctx context.Context, tenantID string) error

	AddComment(ctx context.Context, c *dtask.Comment) error
	GetComment(ctx context.Context, tenantID, taskID, commentID string) (*dtask.Comment, error)
	ListComments(ctx context.Context, tenantID, taskID string) ([]dtask.Comment, error)
	ListCommentPage(ctx context.Context, tenantID, taskID string, req pagination.CursorRequest) (pagination.CursorPage[dtask.Comment], error)
	UpdateCommentResolution(ctx context.Context, c *dtask.Comment) error
	CountComments(ctx context.Context, tenantID, taskID string) (dtask.CommentStats, error)

	AddAttachment(ctx context.Context, a *dtask.Attachment) error
	ListAttachments(ctx context.Context, tenantID, taskID string) ([]dtask.Attachment, error)

	// ClaimAtomic atomically claims an unclaimed task for the given
	// assignees using an optimistic version check; returns
	// ErrConcurrencyConflict when the claim races with another actor.
	ClaimAtomic(ctx context.Context, tenantID, taskID string, assigneeIDs []string, expectedVersion int) (*dtask.Task, error)

	// Review workflow (KOS-IMP-04). SaveReview upserts the single row per
	// (task, reviewer); the event stream carries the verdict history.
	SaveReview(ctx context.Context, rr *dtask.ReviewRequest) error
	GetPendingReview(ctx context.Context, tenantID, taskID, reviewerID string) (*dtask.ReviewRequest, error)
	ListReviews(ctx context.Context, tenantID, taskID string) ([]dtask.ReviewRequest, error)
	ReviewQueue(ctx context.Context, tenantID, reviewerID string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dtask.ReviewQueueItem, int64, error)
	// ReadableTasks returns those of the ids that name a card in the scope.
	ReadableTasks(ctx context.Context, tenantID string, scope dpolicy.ReadScope, ids []string) ([]string, error)
}

// engagementRepository is the optional reactions/timeline half of the
// repository. Keeping it separate means existing test doubles and alternate
// stores stay valid; the PostgreSQL TaskRepo implements it.
type engagementRepository interface {
	ToggleReaction(ctx context.Context, reaction *dtask.Reaction) (bool, error)
	ListReactions(ctx context.Context, tenantID, taskID string) ([]dtask.Reaction, error)
	Timeline(ctx context.Context, tenantID, taskID string, filter dtask.TimelineFilter,
		page pagination.PageRequest) ([]dtask.TimelineEntry, int64, error)
}

// WorkflowCoordinator is the subset of the workflow engine the task engine
// needs (implemented by application/workflow.Service).
type WorkflowCoordinator interface {
	GetPublished(ctx context.Context, tenantID, key string) (*dworkflow.Definition, error)
	ValidateTransition(def *dworkflow.Definition, currentState, transitionKey string, gc dworkflow.GuardContext) (*dworkflow.Transition, error)
	RecordTransition(ctx context.Context, tenantID, taskID string, def *dworkflow.Definition, from, to, transitionKey, actorType, actorID, note string) error
	CreateInstance(ctx context.Context, tenantID string, def *dworkflow.Definition, taskID string) error
	ListHistory(ctx context.Context, tenantID, taskID string) ([]dworkflow.History, error)
}

// TaskTypeReader resolves task types (implemented by application/task
// TaskTypeService).
type TaskTypeReader interface {
	Get(ctx context.Context, tenantID, key string) (*dtask.TaskType, error)
}

// Enforcer is the authorization boundary.
type Enforcer interface {
	Authorize(ctx context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision
	ReadScope(ctx context.Context, tenantID string) (dpolicy.ReadScope, error)
}

// Events publishes domain events (transactional outbox).
type Events interface {
	Publish(ctx context.Context, evt devent.Event) error
}

// Notifier writes in-app notifications for post-transition notify actions
// (implemented by application/notification.Service).
type Notifier interface {
	NotifyTask(ctx context.Context, tenantID string, recipientIDs []string,
		title, body, resourceType, resourceID string) error
}

// TxRunner runs fn in a database transaction.
type TxRunner interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// MentionResolver resolves @usernames against the tenant identity
// directory (implemented by application/identity.Service). Unknown names
// are skipped by the implementation; the task engine only needs IDs.
type MentionResolver interface {
	ResolveUsernames(ctx context.Context, tenantID string, usernames []string) ([]string, error)
}

// BlobStore stores attachment bytes and returns a content-addressed key
// (implemented by infrastructure/storage.Local).
type BlobStore interface {
	Put(ctx context.Context, data []byte) (key string, err error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

// AttachmentStore is the byte-backed half of attachment persistence
// (implemented by infrastructure/postgres.TaskRepo). It is injected
// separately so the core task Repository interface stays small.
type AttachmentStore interface {
	GetAttachment(ctx context.Context, tenantID, attachmentID string) (*dtask.Attachment, error)
	DeleteAttachment(ctx context.Context, tenantID, attachmentID string) (storageKey string, err error)
	StorageKeyReferenced(ctx context.Context, storageKey string) (bool, error)
	// LockStorageKey holds the key until the caller's transaction ends.
	LockStorageKey(ctx context.Context, storageKey string) error
	StorageUsage(ctx context.Context, tenantID string) (bytes int64, count int, err error)
	TaskAttachmentCount(ctx context.Context, tenantID, taskID string) (int, error)
}

// AttachmentLimits bounds attachment storage per tenant and per task. A zero
// value disables the corresponding limit.
type AttachmentLimits struct {
	TenantQuotaBytes int64
	MaxPerTask       int
}

// VersionStore reads a task's version timeline from the transactional domain
// events (implemented by infrastructure/postgres.TaskVersionRepo).
type VersionStore interface {
	LatestVersion(ctx context.Context, tenantID, taskID string) (*dtask.VersionEntry, error)
	ListVersions(ctx context.Context, tenantID, taskID string, page pagination.PageRequest) ([]dtask.VersionEntry, int64, error)
}

// Option customizes a Service at construction time without widening every
// existing call site.
type Option func(*Service)

// WithBlobStore enables byte-backed attachment upload, download and delete.
func WithBlobStore(blobs BlobStore) Option {
	return func(s *Service) { s.blobs = blobs }
}

// WithAttachmentStore supplies attachment lookups and deletes.
func WithAttachmentStore(store AttachmentStore) Option {
	return func(s *Service) { s.attachments = store }
}

// WithVersionStore supplies the version timeline used by conflict responses
// and the versions endpoint.
func WithVersionStore(store VersionStore) Option {
	return func(s *Service) { s.versions = store }
}

// WithAttachmentLimits enforces tenant byte quotas and per-task caps before
// bytes are stored.
func WithAttachmentLimits(limits AttachmentLimits) Option {
	return func(s *Service) { s.attachmentLimits = limits }
}

// Service implements task use cases.
type Service struct {
	repo             Repository
	workflows        WorkflowCoordinator
	types            TaskTypeReader
	enforcer         Enforcer
	events           Events
	notifier         Notifier
	tx               TxRunner
	mentions         MentionResolver
	blobs            BlobStore
	attachments      AttachmentStore
	attachmentLimits AttachmentLimits
	versions         VersionStore
}

func NewService(repo Repository, workflows WorkflowCoordinator, types TaskTypeReader, enforcer Enforcer, events Events, tx TxRunner, mentions MentionResolver, opts ...Option) *Service {
	s := &Service{repo: repo, workflows: workflows, types: types, enforcer: enforcer, events: events, tx: tx, mentions: mentions}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// SetNotifier wires the notification sink after both services are built (the
// composition root constructs the task service first).
func (s *Service) SetNotifier(n Notifier) { s.notifier = n }

// require converts an authorization decision into an application error.
// The enforcer returns explainable decisions (PRD 17.4); a denial becomes
// a Forbidden error carrying its reason.
func (s *Service) require(ctx context.Context, action string, res dpolicy.Resource) error {
	dec := s.enforcer.Authorize(ctx, action, "task", res)
	if dec.Allowed {
		return nil
	}
	return apperrors.Forbidden("forbidden: %s", dec.Reason)
}

// CreateInput is the validated input for task creation.
type CreateInput struct {
	// ID is set only by callers that may repeat the creation; see
	// CreateAutomatedCard.
	ID          string          `json:"-"`
	WorkspaceID string          `json:"workspace_id"`
	TemplateID  string          `json:"template_id"`
	TypeKey     string          `json:"type_key"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Priority    dtask.Priority  `json:"priority"`
	AssigneeIDs []string        `json:"assignee_ids"`
	ReporterID  string          `json:"reporter_id"`
	BoardID     *string         `json:"board_id"`
	NodeID      *string         `json:"node_id"`
	ParentID    *string         `json:"parent_id"`
	StartDate   *time.Time      `json:"start_date"`
	DueDate     *time.Time      `json:"due_date"`
	Attributes  json.RawMessage `json:"attributes"`
	Tags        []string        `json:"tags"`
}

var titlePattern = regexp.MustCompile(`^\S[\s\S]{1,298}\S$|^\S$`)

// Create creates a task and initializes its workflow instance atomically
// (transaction requirement, PRD 27.6).
func (s *Service) Create(ctx context.Context, in CreateInput) (*dtask.Task, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	tt, wf, err := s.checkCreate(ctx, idn, &in)
	if err != nil {
		return nil, err
	}

	actorID := idn.ID
	now := clock.Now()
	t := &dtask.Task{
		ID:              orDefault(in.ID, id.NewID()),
		TenantID:        idn.TenantID,
		WorkspaceID:     in.WorkspaceID,
		TypeKey:         in.TypeKey,
		Title:           in.Title,
		Description:     in.Description,
		WorkflowKey:     tt.WorkflowKey,
		WorkflowVersion: wf.Version,
		StateKey:        wf.Document.InitialState,
		Priority:        in.Priority,
		AssigneeIDs:     in.AssigneeIDs,
		ReporterID:      orDefault(in.ReporterID, actorID),
		CreatorID:       actorID,
		BoardID:         in.BoardID,
		NodeID:          in.NodeID,
		ParentID:        in.ParentID,
		StartDate:       in.StartDate,
		DueDate:         in.DueDate,
		Attributes:      in.Attributes,
		Tags:            in.Tags,
		Version:         1,
		CreatedAt:       now,
		UpdatedAt:       now,
		TriageState:     dtask.TriagePending,
	}
	if t.Tags == nil {
		t.Tags = []string{}
	}
	if t.AssigneeIDs == nil {
		t.AssigneeIDs = []string{}
	}

	var created *dtask.Task
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.repo.Create(tx, t); err != nil {
			return err
		}
		if err := s.workflows.CreateInstance(tx, idn.TenantID, wf, t.ID); err != nil {
			return err
		}
		if err := s.events.Publish(tx, devent.New(idn.TenantID, devent.TypeTaskCreated, "task", t.ID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"title": t.Title, "type_key": t.TypeKey, "state_key": t.StateKey, "triage_state": t.TriageState}))); err != nil {
			return err
		}
		if len(t.AssigneeIDs) > 0 {
			// Rules see every assignee; whoever created the card needs no message.
			others := slices.DeleteFunc(uniqueStrings(t.AssigneeIDs), func(who string) bool { return who == idn.ID })
			if err := s.events.Publish(tx, devent.New(idn.TenantID, devent.TypeTaskAssigned, "task", t.ID,
				string(idn.Type), idn.ID, mustJSON(map[string]any{"assignee_ids": t.AssigneeIDs, "recipient_ids": others, "title": t.Title}))); err != nil {
				return err
			}
		}
		created = t
		return nil
	})
	if err != nil {
		return nil, err
	}
	s.noteWithoutAccess(ctx, created)
	return created, nil
}

// checkCreate applies the template to in and checks everything that creating
// the card needs, including the caller's permission.
func (s *Service) checkCreate(ctx context.Context, idn appctx.IdentityContext, in *CreateInput) (*dtask.TaskType, *dworkflow.Definition, error) {
	if in.TemplateID != "" {
		if err := s.applyCardTemplate(ctx, idn.TenantID, in); err != nil {
			return nil, nil, err
		}
	}
	if err := s.validatePlacement(ctx, idn.TenantID, in.WorkspaceID, in.NodeID, in.BoardID); err != nil {
		return nil, nil, err
	}
	if err := validateTitle(in.Title); err != nil {
		return nil, nil, err
	}
	if !in.Priority.Valid() {
		return nil, nil, apperrors.Validation("invalid priority %q", string(in.Priority))
	}
	tt, err := s.types.Get(ctx, idn.TenantID, in.TypeKey)
	if err != nil {
		return nil, nil, err
	}
	if !tt.Active {
		return nil, nil, apperrors.ConfigurationInvalid("task type %q is not active", in.TypeKey)
	}
	if dec := s.enforcer.Authorize(ctx, dpolicy.ActionCreate, "task", dpolicy.Resource{
		Type: "task", ID: "", TenantID: idn.TenantID, NodeID: in.NodeID, BoardID: in.BoardID,
		Attributes:    map[string]any{"workspace_id": in.WorkspaceID},
		AnyMembership: true,
	}); !dec.Allowed {
		return nil, nil, apperrors.Forbidden("forbidden: %s", dec.Reason)
	}
	// That check passes with a role at one of the two places.
	if named(in.NodeID) && named(in.BoardID) {
		if err := s.requireDestination(ctx, dpolicy.Resource{
			Type: "task", TenantID: idn.TenantID,
			Attributes:    map[string]any{"workspace_id": in.WorkspaceID},
			AnyMembership: true,
		}, in.NodeID, in.BoardID); err != nil {
			return nil, nil, err
		}
	}

	if in.ParentID != nil && !tt.AllowChildren {
		return nil, nil, apperrors.ConfigurationInvalid("task type %q does not allow nesting", in.TypeKey)
	}
	if in.ParentID != nil {
		if _, err := s.requireParent(ctx, idn.TenantID, *in.ParentID); err != nil {
			return nil, nil, err
		}
	}
	if err := validateAttributes(tt.AttributeSchema, in.Attributes); err != nil {
		return nil, nil, err
	}

	wf, err := s.workflows.GetPublished(ctx, idn.TenantID, tt.WorkflowKey)
	if err != nil {
		return nil, nil, apperrors.ConfigurationInvalid("task type %q references unpublished workflow %q", in.TypeKey, tt.WorkflowKey)
	}
	return tt, wf, nil
}

func nilDenied(err error) bool {
	return err == nil
}

// Get returns one task.
func (s *Service) Get(ctx context.Context, tenantID, taskID string) (*dtask.Task, error) {
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	// The task payload carries the discussion summary so clients can show
	// unresolved counts without a second request.
	stats, err := s.repo.CountComments(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	t.CommentStats = &stats
	s.noteWithoutAccess(ctx, t)
	return t, nil
}

// RequireView checks that the caller may view the task.
func (s *Service) RequireView(ctx context.Context, tenantID, taskID string) error {
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return err
	}
	return s.require(ctx, dpolicy.ActionView, taskResource(t))
}

// GetEngagement returns the caller's watch/vote state, the watcher ids and
// the vote count. Viewing the card is the permission for all of it.
func (s *Service) GetEngagement(ctx context.Context, tenantID, taskID string) (*dtask.Engagement, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := s.RequireView(ctx, tenantID, taskID); err != nil {
		return nil, err
	}
	engagement, err := s.repo.Engagement(ctx, tenantID, taskID, idn.ID)
	if err != nil {
		return nil, err
	}
	return &engagement, nil
}

// Watch subscribes the caller to the card's notifications.
func (s *Service) Watch(ctx context.Context, tenantID, taskID string) (*dtask.Engagement, error) {
	return s.setEngagement(ctx, tenantID, taskID, s.repo.Watch)
}

// Unwatch removes the caller's subscription.
func (s *Service) Unwatch(ctx context.Context, tenantID, taskID string) (*dtask.Engagement, error) {
	return s.setEngagement(ctx, tenantID, taskID, s.repo.Unwatch)
}

// Vote adds the caller's vote to the card.
func (s *Service) Vote(ctx context.Context, tenantID, taskID string) (*dtask.Engagement, error) {
	return s.setEngagement(ctx, tenantID, taskID, s.repo.Vote)
}

// Unvote removes the caller's vote.
func (s *Service) Unvote(ctx context.Context, tenantID, taskID string) (*dtask.Engagement, error) {
	return s.setEngagement(ctx, tenantID, taskID, s.repo.Unvote)
}

func (s *Service) setEngagement(
	ctx context.Context,
	tenantID, taskID string,
	write func(context.Context, string, string, string) error,
) (*dtask.Engagement, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := s.RequireView(ctx, tenantID, taskID); err != nil {
		return nil, err
	}
	if err := write(ctx, tenantID, taskID, idn.ID); err != nil {
		return nil, err
	}
	engagement, err := s.repo.Engagement(ctx, tenantID, taskID, idn.ID)
	if err != nil {
		return nil, err
	}
	return &engagement, nil
}

// ListVersions returns one page of a task's version timeline. It is
// authorized like a read of the task itself and uses the transactional event
// log as the source of truth, so every entry carries the actor and the fields
// that changed.
func (s *Service) ListVersions(ctx context.Context, tenantID, taskID string, page pagination.PageRequest) (pagination.Page[dtask.VersionEntry], error) {
	if _, ok := appctx.IdentityFrom(ctx); !ok {
		return pagination.Page[dtask.VersionEntry]{}, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return pagination.Page[dtask.VersionEntry]{}, err
	}
	if err := s.require(ctx, dpolicy.ActionView, taskResource(t)); err != nil {
		return pagination.Page[dtask.VersionEntry]{}, err
	}
	if s.versions == nil {
		return pagination.Page[dtask.VersionEntry]{}, apperrors.Internal("version history is not configured")
	}
	items, total, err := s.versions.ListVersions(ctx, tenantID, taskID, page.Normalize())
	if err != nil {
		return pagination.Page[dtask.VersionEntry]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// List returns a filtered page of tasks.
func (s *Service) List(ctx context.Context, tenantID string, f dtask.Filter, page pagination.PageRequest) (pagination.Page[dtask.Task], error) {
	f, err := s.limited(ctx, tenantID, f)
	if err != nil {
		return pagination.Page[dtask.Task]{}, err
	}
	items, total, err := s.repo.List(ctx, tenantID, f, page.Normalize())
	if err != nil {
		return pagination.Page[dtask.Task]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// ListCursor returns one keyset page of tasks in the filter's sort order.
// Omitting the cursor starts at the first page; limiting the scan to a page
// keeps deep pages as cheap as the first one.
func (s *Service) ListCursor(ctx context.Context, tenantID string, f dtask.Filter, req pagination.NumberCursorRequest) (pagination.CursorPage[dtask.Task], int64, error) {
	f, err := s.limited(ctx, tenantID, f)
	if err != nil {
		return pagination.CursorPage[dtask.Task]{}, 0, err
	}
	return s.repo.ListCursor(ctx, tenantID, f, req.Normalize())
}

// ListForBoard returns up to limit board cards, newest first. It is internal
// to the board snapshot: public lists go through List and its page limit.
func (s *Service) ListForBoard(ctx context.Context, tenantID string, f dtask.Filter, limit int) ([]dtask.Task, error) {
	f, err := s.limited(ctx, tenantID, f)
	if err != nil {
		return nil, err
	}
	return s.repo.ListForBoard(ctx, tenantID, f, limit)
}

// CountPerState counts the matching cards by workflow state.
func (s *Service) CountPerState(ctx context.Context, tenantID string, f dtask.Filter) (map[string]dtask.StateCount, error) {
	f, err := s.limited(ctx, tenantID, f)
	if err != nil {
		return nil, err
	}
	return s.repo.CountPerState(ctx, tenantID, f)
}

// StateEnteredAt reports when each task entered its current workflow state.
func (s *Service) StateEnteredAt(ctx context.Context, tenantID string, taskIDs []string) (map[string]time.Time, error) {
	return s.repo.StateEnteredAt(ctx, tenantID, taskIDs)
}

// WorklogInput is one time entry write.
type WorklogInput struct {
	WorkDate string `json:"work_date"` // YYYY-MM-DD
	Minutes  int    `json:"minutes"`
	Note     string `json:"note"`
}

func (in WorklogInput) validate() (time.Time, error) {
	date, err := time.Parse("2006-01-02", in.WorkDate)
	if err != nil {
		return time.Time{}, apperrors.Validation("work_date must be YYYY-MM-DD")
	}
	if in.Minutes <= 0 || in.Minutes > 24*60 {
		return time.Time{}, apperrors.Validation("minutes must be between 1 and 1440")
	}
	if len(in.Note) > 2000 {
		return time.Time{}, apperrors.Validation("note must be at most 2000 characters")
	}
	return date, nil
}

// ListWorklogs returns a card's entries plus estimate/spent totals and the
// per-day breakdown.
func (s *Service) ListWorklogs(ctx context.Context, tenantID, taskID string, filter dtask.WorklogFilter) (*dtask.WorklogPage, error) {
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionView, taskResource(t)); err != nil {
		return nil, err
	}
	entries, err := s.repo.ListWorklogs(ctx, tenantID, taskID, filter)
	if err != nil {
		return nil, err
	}
	summary := dtask.WorklogSummary{ByDay: []dtask.WorklogDay{}}
	if t.EstimateMinutes != nil {
		summary.EstimateMinutes = *t.EstimateMinutes
	}
	byDay := map[string]int{}
	for _, entry := range entries {
		summary.SpentMinutes += entry.Minutes
		byDay[entry.WorkDate] += entry.Minutes
	}
	days := make([]string, 0, len(byDay))
	for day := range byDay {
		days = append(days, day)
	}
	sort.Strings(days)
	for _, day := range days {
		summary.ByDay = append(summary.ByDay, dtask.WorklogDay{Date: day, Minutes: byDay[day]})
	}
	summary.RemainingMinutes = summary.EstimateMinutes - summary.SpentMinutes
	return &dtask.WorklogPage{Items: entries, Summary: summary}, nil
}

// CreateWorklog logs time for the caller on a card they can view.
func (s *Service) CreateWorklog(ctx context.Context, tenantID, taskID string, in WorklogInput) (*dtask.Worklog, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionView, taskResource(t)); err != nil {
		return nil, err
	}
	date, err := in.validate()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	entry := &dtask.Worklog{
		ID: id.NewID(), TenantID: tenantID, TaskID: taskID, AuthorID: idn.ID,
		WorkDate: date.Format("2006-01-02"), Minutes: in.Minutes, Note: in.Note,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.CreateWorklog(ctx, entry); err != nil {
		return nil, err
	}
	return entry, nil
}

// UpdateWorklog edits an entry. Authors edit their own; others need update
// permission on the card.
func (s *Service) UpdateWorklog(ctx context.Context, tenantID, taskID, worklogID string, in WorklogInput) (*dtask.Worklog, error) {
	idn, entry, err := s.editableWorklog(ctx, tenantID, taskID, worklogID)
	if err != nil {
		return nil, err
	}
	_ = idn
	date, err := in.validate()
	if err != nil {
		return nil, err
	}
	entry.WorkDate = date.Format("2006-01-02")
	entry.Minutes = in.Minutes
	entry.Note = in.Note
	entry.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateWorklog(ctx, entry); err != nil {
		return nil, err
	}
	return entry, nil
}

// DeleteWorklog removes an entry with the same rules as UpdateWorklog.
func (s *Service) DeleteWorklog(ctx context.Context, tenantID, taskID, worklogID string) error {
	_, _, err := s.editableWorklog(ctx, tenantID, taskID, worklogID)
	if err != nil {
		return err
	}
	return s.repo.DeleteWorklog(ctx, tenantID, taskID, worklogID)
}

func (s *Service) editableWorklog(ctx context.Context, tenantID, taskID, worklogID string) (appctx.IdentityContext, *dtask.Worklog, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return idn, nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return idn, nil, err
	}
	if err := s.require(ctx, dpolicy.ActionView, taskResource(t)); err != nil {
		return idn, nil, err
	}
	entry, err := s.repo.GetWorklog(ctx, tenantID, taskID, worklogID)
	if err != nil {
		return idn, nil, err
	}
	if entry.AuthorID != idn.ID {
		if err := s.require(ctx, dpolicy.ActionEdit, taskResource(t)); err != nil {
			return idn, nil, apperrors.Forbidden("only the author can edit this worklog")
		}
	}
	return idn, entry, nil
}

// RollupWorklogs aggregates spent time for a workspace/board and its parent
// cards. It is tenant-scoped and needs view on the tenant.
func (s *Service) RollupWorklogs(ctx context.Context, tenantID, workspaceID, boardID string, from, to *time.Time) (*dtask.WorklogRollup, error) {
	decision := s.enforcer.Authorize(ctx, dpolicy.ActionView, "tenant", dpolicy.Resource{Type: "tenant", TenantID: tenantID})
	if !decision.Allowed {
		return nil, apperrors.Forbidden("forbidden: %s", decision.Reason)
	}
	rollup, err := s.repo.WorklogRollup(ctx, tenantID, workspaceID, boardID, from, to)
	if err != nil {
		return nil, err
	}
	return &rollup, nil
}

func (s *Service) authorizeTenant(ctx context.Context, tenantID, action string) error {
	decision := s.enforcer.Authorize(ctx, action, "tenant", dpolicy.Resource{Type: "tenant", TenantID: tenantID})
	if !decision.Allowed {
		return apperrors.Forbidden("forbidden: %s", decision.Reason)
	}
	return nil
}

// ListComponents returns the workspace's component catalogue.
func (s *Service) ListComponents(ctx context.Context, tenantID, workspaceID string) ([]dtask.Component, error) {
	if err := s.authorizeTenant(ctx, tenantID, dpolicy.ActionView); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("workspace_id", workspaceID, 64); err != nil {
		return nil, err
	}
	return s.repo.ListComponents(ctx, tenantID, workspaceID)
}

// CreateComponent adds a module with an optional owner.
func (s *Service) CreateComponent(ctx context.Context, tenantID, workspaceID string, in dtask.Component) (*dtask.Component, error) {
	if err := s.authorizeTenant(ctx, tenantID, dpolicy.ActionConfigure); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("workspace_id", workspaceID, 64); err != nil {
		return nil, err
	}
	if err := validate.StableKey("key", in.Key); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if in.OwnerID != "" && !id.IsValid(in.OwnerID) {
		return nil, apperrors.Validation("owner_id must be a UUID")
	}
	now := time.Now().UTC()
	component := &dtask.Component{
		ID: id.NewID(), TenantID: tenantID, WorkspaceID: workspaceID,
		Key: in.Key, Name: in.Name, OwnerID: in.OwnerID, CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.CreateComponent(ctx, component); err != nil {
		return nil, err
	}
	return component, nil
}

// UpdateComponent edits the name/owner of an existing module.
func (s *Service) UpdateComponent(ctx context.Context, tenantID, componentID string, in dtask.Component) (*dtask.Component, error) {
	if err := s.authorizeTenant(ctx, tenantID, dpolicy.ActionConfigure); err != nil {
		return nil, err
	}
	component, err := s.repo.GetComponent(ctx, tenantID, componentID)
	if err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if in.OwnerID != "" && !id.IsValid(in.OwnerID) {
		return nil, apperrors.Validation("owner_id must be a UUID")
	}
	component.Name = in.Name
	component.OwnerID = in.OwnerID
	component.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateComponent(ctx, component); err != nil {
		return nil, err
	}
	return component, nil
}

// DeleteComponent archives the catalogue row and its card links.
func (s *Service) DeleteComponent(ctx context.Context, tenantID, componentID string) error {
	if err := s.authorizeTenant(ctx, tenantID, dpolicy.ActionConfigure); err != nil {
		return err
	}
	return s.repo.DeleteComponent(ctx, tenantID, componentID)
}

// ListReleaseVersions returns the workspace's version catalogue.
func (s *Service) ListReleaseVersions(ctx context.Context, tenantID, workspaceID string) ([]dtask.Version, error) {
	if err := s.authorizeTenant(ctx, tenantID, dpolicy.ActionView); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("workspace_id", workspaceID, 64); err != nil {
		return nil, err
	}
	return s.repo.ListReleaseVersions(ctx, tenantID, workspaceID)
}

// CreateReleaseVersion adds a release train.
func (s *Service) CreateReleaseVersion(ctx context.Context, tenantID, workspaceID string, in dtask.Version) (*dtask.Version, error) {
	if err := s.authorizeTenant(ctx, tenantID, dpolicy.ActionConfigure); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("workspace_id", workspaceID, 64); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 80); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	version := &dtask.Version{
		ID: id.NewID(), TenantID: tenantID, WorkspaceID: workspaceID,
		Name: in.Name, Released: in.Released, ReleaseDate: in.ReleaseDate,
		CreatedAt: now, UpdatedAt: now,
	}
	if err := s.repo.CreateReleaseVersion(ctx, version); err != nil {
		return nil, err
	}
	return version, nil
}

// UpdateReleaseVersion edits a release train.
func (s *Service) UpdateReleaseVersion(ctx context.Context, tenantID, versionID string, in dtask.Version) (*dtask.Version, error) {
	if err := s.authorizeTenant(ctx, tenantID, dpolicy.ActionConfigure); err != nil {
		return nil, err
	}
	version, err := s.repo.GetReleaseVersion(ctx, tenantID, versionID)
	if err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 80); err != nil {
		return nil, err
	}
	version.Name = in.Name
	version.Released = in.Released
	version.ReleaseDate = in.ReleaseDate
	version.UpdatedAt = time.Now().UTC()
	if err := s.repo.UpdateReleaseVersion(ctx, version); err != nil {
		return nil, err
	}
	return version, nil
}

// DeleteReleaseVersion removes a release train and its card links.
func (s *Service) DeleteReleaseVersion(ctx context.Context, tenantID, versionID string) error {
	if err := s.authorizeTenant(ctx, tenantID, dpolicy.ActionConfigure); err != nil {
		return err
	}
	return s.repo.DeleteReleaseVersion(ctx, tenantID, versionID)
}

// SetClassification replaces a card's components/affects/fix versions after
// checking every id belongs to the tenant.
func (s *Service) SetClassification(ctx context.Context, tenantID, taskID string, in dtask.Classification) (*dtask.Task, error) {
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionEdit, taskResource(t)); err != nil {
		return nil, err
	}
	for _, componentID := range in.ComponentIDs {
		if _, err := s.repo.GetComponent(ctx, tenantID, componentID); err != nil {
			return nil, err
		}
	}
	for _, versionID := range append(append([]string{}, in.AffectsVersionIDs...), in.FixVersionIDs...) {
		if _, err := s.repo.GetReleaseVersion(ctx, tenantID, versionID); err != nil {
			return nil, err
		}
	}
	if err := s.repo.SetClassification(ctx, tenantID, taskID, in); err != nil {
		return nil, err
	}
	return s.repo.Get(ctx, tenantID, taskID)
}

// Update applies an optimistic-concurrency update (PRD 20.4). The write and
// its events share one transaction, and the returned task carries the new
// version.
func (s *Service) Update(ctx context.Context, tenantID, taskID string, in dtask.UpdateInput) (*dtask.Task, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionEdit, taskResource(t)); err != nil {
		return nil, err
	}
	// The fields below are merged into the row just read, so that row must be
	// the one the caller saw; the repository repeats the check atomically.
	if t.Version != in.ExpectedVersion {
		return nil, s.versionConflict(ctx, t, in)
	}
	before := *t
	tt, err := s.types.Get(ctx, tenantID, t.TypeKey)
	if err != nil {
		return nil, err
	}
	if in.Attributes != nil {
		if err := validateAttributes(tt.AttributeSchema, in.Attributes); err != nil {
			return nil, err
		}
	}
	if in.Title != nil {
		if err := validateTitle(*in.Title); err != nil {
			return nil, err
		}
		t.Title = *in.Title
	}
	if in.Description != nil {
		t.Description = *in.Description
	}
	if in.Priority != nil {
		if !in.Priority.Valid() {
			return nil, apperrors.Validation("invalid priority %q", string(*in.Priority))
		}
		t.Priority = *in.Priority
	}
	if in.AssigneeIDs != nil {
		t.AssigneeIDs = *in.AssigneeIDs
	}
	if in.DueDate != nil {
		t.DueDate = in.DueDate
	}
	if in.ClearDueDate {
		t.DueDate = nil
	}
	if in.StartDate != nil {
		t.StartDate = in.StartDate
	}
	if in.ClearStartDate {
		t.StartDate = nil
	}
	if in.EstimateMinutes != nil {
		t.EstimateMinutes = in.EstimateMinutes
	}
	if in.ActualMinutes != nil {
		t.ActualMinutes = in.ActualMinutes
	}
	if in.Attributes != nil {
		t.Attributes = in.Attributes
	}
	if in.BoardID != nil && (t.BoardID == nil || *t.BoardID != *in.BoardID) {
		// A move: edit where the card is was checked above, create where it goes.
		if err := s.validatePlacement(ctx, tenantID, t.WorkspaceID, nil, in.BoardID); err != nil {
			return nil, err
		}
		if err := s.requireDestination(ctx, taskResource(&before), nil, in.BoardID); err != nil {
			return nil, err
		}
		t.BoardID = in.BoardID
	}
	if in.Tags != nil {
		t.Tags = *in.Tags
	}
	t.Version++
	t.UpdatedAt = clock.Now()

	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if in.ParentID != nil {
			if err := s.setParent(tx, t, tt, *in.ParentID); err != nil {
				return err
			}
		}
		if err := s.repo.Update(tx, t, in.ExpectedVersion); err != nil {
			return err
		}
		if err := s.publishEdited(tx, idn, &before, t); err != nil {
			return err
		}
		return s.publishAssigned(tx, idn, &before, t)
	})
	if err != nil {
		// The row can also move between our read and the conditional write.
		// Re-read it so the caller still gets a diff instead of a bare 409.
		if apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
			if current, getErr := s.repo.Get(ctx, tenantID, taskID); getErr == nil {
				return nil, s.versionConflict(ctx, current, in)
			}
		}
		return nil, err
	}
	s.noteWithoutAccess(ctx, t)
	return t, nil
}

// publishAssigned announces the assignees that t has and before had not. The
// others heard of it when they were assigned.
func (s *Service) publishAssigned(ctx context.Context, idn appctx.IdentityContext, before, t *dtask.Task) error {
	added := slices.DeleteFunc(uniqueStrings(t.AssigneeIDs), func(who string) bool { return slices.Contains(before.AssigneeIDs, who) })
	if len(added) == 0 {
		return nil
	}
	return s.events.Publish(ctx, devent.New(t.TenantID, devent.TypeTaskAssigned, "task", t.ID,
		string(idn.Type), idn.ID, mustJSON(map[string]any{"assignee_ids": added})))
}

// versionConflict builds the structured 409 body: the version the caller sent,
// the version now stored, who wrote it and when, and a per-field diff of the
// caller's submitted values against the stored row.
func (s *Service) versionConflict(ctx context.Context, current *dtask.Task, in dtask.UpdateInput) error {
	details := map[string]any{
		"expected_version": in.ExpectedVersion,
		"current_version":  current.Version,
		"timestamp":        current.UpdatedAt,
		"field_diff":       fieldDiff(current, in),
	}
	if s.versions != nil {
		if entry, err := s.versions.LatestVersion(ctx, current.TenantID, current.ID); err == nil && entry != nil {
			if entry.ActorID != "" || entry.ActorType != "" {
				details["actor"] = map[string]any{"id": entry.ActorID, "type": entry.ActorType}
			}
			if !entry.OccurredAt.IsZero() {
				details["timestamp"] = entry.OccurredAt
			}
			details["winning_event"] = entry.EventType
			if len(entry.ChangedFields) > 0 {
				details["winning_fields"] = entry.ChangedFields
			}
		}
	}
	return apperrors.ConcurrencyConflict(
		"task was modified concurrently (expected version %d, current version %d)",
		in.ExpectedVersion, current.Version,
	).WithDetails(details)
}

// publishEdited also says which board a moved card was on, null for none, so
// that a listener who may not see the new board can drop the card.
func (s *Service) publishEdited(ctx context.Context, idn appctx.IdentityContext, before, t *dtask.Task) error {
	payload := map[string]any{"version": t.Version, "changed_fields": changedFields(before, t)}
	if !sameValue(before.BoardID, t.BoardID) {
		payload["old_board_id"] = before.BoardID
	}
	return s.events.Publish(ctx, devent.New(t.TenantID, devent.TypeTaskUpdated, "task", t.ID,
		string(idn.Type), idn.ID, mustJSON(payload)))
}

func (s *Service) publishUpdated(ctx context.Context, idn appctx.IdentityContext, t *dtask.Task, fields []string) error {
	return s.events.Publish(ctx, devent.New(t.TenantID, devent.TypeTaskUpdated, "task", t.ID,
		string(idn.Type), idn.ID, mustJSON(map[string]any{"version": t.Version, "changed_fields": fields})))
}

// fieldDiff reports the submitted fields whose value differs from the stored
// row, so a conflicted client can show exactly what would have been
// overwritten instead of just "someone else changed this".
func fieldDiff(current *dtask.Task, in dtask.UpdateInput) map[string]dtask.FieldConflict {
	diff := map[string]dtask.FieldConflict{}
	add := func(name string, submitted, stored any) {
		if !sameValue(submitted, stored) {
			diff[name] = dtask.FieldConflict{Submitted: submitted, Current: stored}
		}
	}
	if in.Title != nil {
		add("title", *in.Title, current.Title)
	}
	if in.Description != nil {
		add("description", *in.Description, current.Description)
	}
	if in.Priority != nil {
		add("priority", string(*in.Priority), string(current.Priority))
	}
	if in.AssigneeIDs != nil {
		add("assignee_ids", *in.AssigneeIDs, current.AssigneeIDs)
	}
	if in.ClearDueDate {
		add("due_date", nil, current.DueDate)
	} else if in.DueDate != nil {
		add("due_date", *in.DueDate, current.DueDate)
	}
	if in.ClearStartDate {
		add("start_date", nil, current.StartDate)
	} else if in.StartDate != nil {
		add("start_date", *in.StartDate, current.StartDate)
	}
	if in.EstimateMinutes != nil {
		add("estimate_minutes", *in.EstimateMinutes, current.EstimateMinutes)
	}
	if in.ActualMinutes != nil {
		add("actual_minutes", *in.ActualMinutes, current.ActualMinutes)
	}
	if in.Attributes != nil {
		add("attributes", jsonValue(in.Attributes), jsonValue(current.Attributes))
	}
	if in.BoardID != nil {
		add("board_id", *in.BoardID, current.BoardID)
	}
	if in.ParentID != nil {
		add("parent_id", *in.ParentID, current.ParentID)
	}
	if in.Tags != nil {
		add("tags", *in.Tags, current.Tags)
	}
	return diff
}

// changedFields names the fields an update actually changed, for the version
// timeline. It compares JSON representations so slices, pointers and raw JSON
// all compare by value.
func changedFields(before, after *dtask.Task) []string {
	fields := []string{}
	for _, f := range []struct {
		name          string
		before, after any
	}{
		{"title", before.Title, after.Title},
		{"description", before.Description, after.Description},
		{"priority", string(before.Priority), string(after.Priority)},
		{"assignee_ids", before.AssigneeIDs, after.AssigneeIDs},
		{"board_id", before.BoardID, after.BoardID},
		{"parent_id", before.ParentID, after.ParentID},
		{"start_date", before.StartDate, after.StartDate},
		{"due_date", before.DueDate, after.DueDate},
		{"estimate_minutes", before.EstimateMinutes, after.EstimateMinutes},
		{"actual_minutes", before.ActualMinutes, after.ActualMinutes},
		{"attributes", jsonValue(before.Attributes), jsonValue(after.Attributes)},
		{"tags", before.Tags, after.Tags},
		{"state_key", before.StateKey, after.StateKey},
	} {
		if !sameValue(f.before, f.after) {
			fields = append(fields, f.name)
		}
	}
	return fields
}

func jsonValue(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	return v
}

func sameValue(a, b any) bool {
	ja, ea := json.Marshal(a)
	jb, eb := json.Marshal(b)
	if ea != nil || eb != nil {
		return false
	}
	return string(ja) == string(jb)
}

// setParent points t at a new parent, or clears it when parentID is empty.
// The parent must pass requireParent and must not be t or one of its
// descendants, and t's type must allow nesting. It must run in the
// transaction that writes t: the tree lock keeps two concurrent moves from
// each passing the check and closing a cycle together.
func (s *Service) setParent(ctx context.Context, t *dtask.Task, tt *dtask.TaskType, parentID string) error {
	if parentID == "" {
		t.ParentID = nil
		return nil
	}
	if t.ParentID != nil && *t.ParentID == parentID {
		return nil
	}
	if !tt.AllowChildren {
		return apperrors.ConfigurationInvalid("task type %q does not allow nesting", t.TypeKey)
	}
	if err := s.repo.LockTaskTree(ctx, t.TenantID); err != nil {
		return err
	}
	parent, err := s.requireParent(ctx, t.TenantID, parentID)
	if err != nil {
		return err
	}
	if parent.ID == t.ID {
		return apperrors.Validation("a task cannot be its own parent")
	}
	seen := map[string]bool{parent.ID: true}
	for ancestor := parent; ancestor.ParentID != nil; {
		next := *ancestor.ParentID
		// seen catches a cycle stored before this check existed.
		if next == t.ID || seen[next] {
			return apperrors.Validation("parent task %q would create a cycle", parentID)
		}
		seen[next] = true
		if ancestor, err = s.repo.Get(ctx, t.TenantID, next); err != nil {
			return err
		}
	}
	t.ParentID = &parent.ID
	return nil
}

// TransitionInput requests a workflow transition.
type TransitionInput struct {
	TransitionKey string `json:"transition_key"`
	Note          string `json:"note"`
	// Resolution closes a terminal transition: completed, duplicate, wont_do
	// or cancelled. DuplicateOfTaskID links a duplicate to its original.
	Resolution        string         `json:"resolution"`
	DuplicateOfTaskID string         `json:"duplicate_of_task_id"`
	Attributes        map[string]any `json:"attributes,omitempty"`
	// Actions run in order after the state change, in the same transaction
	// as the transition. Workflow-configured automatic_actions run first.
	Actions []dworkflow.PostTransitionAction `json:"actions,omitempty"`
}

// Transition executes a guarded workflow transition atomically: guard
// evaluation, task state update, instance update, history, and event all
// share one transaction (PRD 27.6).
func (s *Service) Transition(ctx context.Context, tenantID, taskID string, in TransitionInput) (*dtask.Task, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionTransition, taskResource(t)); err != nil {
		return nil, err
	}
	wf, err := s.workflows.GetPublished(ctx, tenantID, t.WorkflowKey)
	if err != nil {
		return nil, err
	}
	// Leaving a cancelled card is a reopen, not an ordinary transition: it
	// requires a note and keeps the cancellation record in history.
	if IsCancelledTask(wf, t) {
		return s.Reopen(ctx, tenantID, taskID, ReopenInput{Note: in.Note, TransitionKey: in.TransitionKey})
	}
	// Who may execute it is decided before guards and fields, so a denied
	// caller learns nothing about them.
	if selected := dworkflow.SelectTransition(wf, t.StateKey, in.TransitionKey); selected != nil {
		gate := s.transitionGate(ctx, t)
		if err := transitionDenied(selected.Key, gate.check(selected)); err != nil {
			return nil, err
		}
		// A transition screen may collect attributes the workflow requires.
		// They change only the in-memory task here and are stored with the
		// state change, if the transition succeeds.
		if t.Attributes, err = gate.mergeAttributes(selected, in.Attributes); err != nil {
			return nil, err
		}
	}
	gc, err := s.buildGuardContext(ctx, tenantID, t)
	if err != nil {
		return nil, err
	}
	tr, err := s.workflows.ValidateTransition(wf, t.StateKey, in.TransitionKey, gc)
	if err != nil {
		return nil, err
	}
	// Workflow-configured actions run first, then the caller's ordered list.
	actions, err := dworkflow.ParsePostTransitionActions(tr.AutomaticActions)
	if err != nil {
		return nil, apperrors.ConfigurationInvalid("%v", err)
	}
	for i, action := range in.Actions {
		if err := action.Validate(); err != nil {
			return nil, apperrors.Validation("actions[%d]: %v", i, err)
		}
	}
	if err := s.checkCallerActions(ctx, t, actions, in.Actions); err != nil {
		return nil, err
	}
	actions = append(actions, in.Actions...)
	// A blocked card may not start active work. Terminal moves (done,
	// cancelled) and moves back to an open state stay available.
	if t.Blocked {
		if target := findWorkflowState(wf, tr.ToKey); target != nil && target.Category == dworkflow.CategoryActive {
			return nil, apperrors.Conflict("task is blocked by an unfinished dependency")
		}
	}

	targetState := findWorkflowState(wf, tr.ToKey)
	terminal := targetState != nil && targetState.IsTerminal
	resolution := strings.TrimSpace(in.Resolution)
	duplicateOf := strings.TrimSpace(in.DuplicateOfTaskID)
	if terminal {
		if resolution == "" {
			if tr.RequireResolution {
				return nil, apperrors.Validation("a resolution is required for transition %q", tr.Key)
			}
			if targetState != nil {
				resolution = string(dtask.DefaultResolutionFor(string(targetState.Category)))
			}
		}
		if resolution != "" && !dtask.ValidResolution(resolution) {
			return nil, apperrors.Validation("unknown resolution %q", resolution)
		}
		if (resolution == string(dtask.ResolutionDuplicate) || tr.RequireDuplicateOf) && duplicateOf == "" {
			return nil, apperrors.Validation("duplicate_of_task_id is required for transition %q", tr.Key)
		}
		if duplicateOf != "" {
			if duplicateOf == taskID {
				return nil, apperrors.Validation("a task cannot be a duplicate of itself")
			}
			if _, err := s.card(ctx, tenantID, duplicateOf); err != nil {
				return nil, apperrors.Validation("duplicate_of_task_id does not reference a task in this tenant")
			}
		}
	} else if resolution != "" || duplicateOf != "" {
		return nil, apperrors.Validation("resolution is only recorded on terminal transitions")
	}

	err = s.tx.InTx(ctx, func(tx context.Context) error {
		t.StateKey = tr.ToKey
		t.Version++
		t.UpdatedAt = clock.Now()
		t.ClearResolution()
		if terminal {
			t.Resolve(dtask.Resolution(resolution), duplicateOf, t.UpdatedAt)
		}
		if err := s.repo.Update(tx, t, t.Version-1); err != nil {
			return err
		}
		if err := s.workflows.RecordTransition(tx, tenantID, taskID, wf, tr.FromKey, tr.ToKey, tr.Key, string(idn.Type), idn.ID, in.Note); err != nil {
			return err
		}
		payload := map[string]any{"from_state": tr.FromKey, "to_state": tr.ToKey, "transition_key": tr.Key}
		if terminal {
			payload["resolution"] = resolution
			if duplicateOf != "" {
				payload["duplicate_of_task_id"] = duplicateOf
			}
		}
		if err := s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskTransitioned, "task", t.ID,
			string(idn.Type), idn.ID, mustJSON(payload))); err != nil {
			return err
		}
		if err := s.runPostTransitionActions(tx, tenantID, t, idn, actions); err != nil {
			return err
		}
		terminal := isTerminal(wf, tr.ToKey)
		// Entering a state whose exits need approval turns into a review
		// request for the current assignees (delivered by the notification
		// engine as approval.requested -> inbox review_requested).
		if !terminal && len(t.AssigneeIDs) > 0 &&
			dworkflow.RequiresApproval(wf, tr.ToKey, dpolicy.ActionApprove) {
			if err := s.events.Publish(tx, devent.New(tenantID, devent.TypeApprovalRequested, "task", t.ID,
				string(idn.Type), idn.ID, mustJSON(map[string]any{"approvers": t.AssigneeIDs, "title": t.Title}))); err != nil {
				return err
			}
		}
		if terminal {
			return s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskCompleted, "task", t.ID,
				string(idn.Type), idn.ID, mustJSON(map[string]any{"state_key": tr.ToKey})))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// RevertInput asks to undo one history entry's state change.
type RevertInput struct {
	HistoryID       string `json:"history_id"`
	ExpectedVersion int    `json:"expected_version"`
	Reason          string `json:"reason"`
}

// ReactionInput toggles one emoji on a task or comment.
type ReactionInput struct {
	TargetType string `json:"target_type"`
	TargetID   string `json:"target_id"`
	Emoji      string `json:"emoji"`
}

// ToggleReaction adds the caller's emoji or removes it again, then returns
// every reaction on the card so the UI can refresh in one round trip.
func (s *Service) ToggleReaction(ctx context.Context, tenantID, taskID string, in ReactionInput) ([]dtask.Reaction, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if in.TargetType != "task" && in.TargetType != "comment" {
		return nil, apperrors.Validation("target_type must be task or comment")
	}
	if utf8.RuneCountInString(in.Emoji) < 1 || utf8.RuneCountInString(in.Emoji) > 8 || strings.ContainsAny(in.Emoji, "\r\n") {
		return nil, apperrors.Validation("emoji must be 1-8 characters on one line")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionComment, taskResource(t)); err != nil {
		return nil, err
	}
	repo, ok := s.repo.(engagementRepository)
	if !ok {
		return nil, apperrors.Internal("reactions are not configured")
	}
	if in.TargetType == "task" {
		if in.TargetID != taskID {
			return nil, apperrors.Validation("a task reaction must target this task")
		}
	} else if _, err := s.repo.GetComment(ctx, tenantID, taskID, in.TargetID); err != nil {
		return nil, err
	}
	reaction := &dtask.Reaction{
		ID: id.NewID(), TenantID: tenantID, TaskID: taskID,
		TargetType: in.TargetType, TargetID: in.TargetID, Emoji: in.Emoji,
		IdentityID: idn.ID, CreatedAt: clock.Now(),
	}
	if _, err := repo.ToggleReaction(ctx, reaction); err != nil {
		return nil, err
	}
	return repo.ListReactions(ctx, tenantID, taskID)
}

func (s *Service) ListReactions(ctx context.Context, tenantID, taskID string) ([]dtask.Reaction, error) {
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionView, taskResource(t)); err != nil {
		return nil, err
	}
	repo, ok := s.repo.(engagementRepository)
	if !ok {
		return nil, apperrors.Internal("reactions are not configured")
	}
	return repo.ListReactions(ctx, tenantID, taskID)
}

// Timeline returns the unified, filterable card timeline.
func (s *Service) Timeline(ctx context.Context, tenantID, taskID string, f dtask.TimelineFilter,
	page pagination.PageRequest) (pagination.Page[dtask.TimelineEntry], error) {
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return pagination.Page[dtask.TimelineEntry]{}, err
	}
	if err := s.require(ctx, dpolicy.ActionView, taskResource(t)); err != nil {
		return pagination.Page[dtask.TimelineEntry]{}, err
	}
	allowed := map[string]bool{}
	for _, k := range dtask.TimelineKinds {
		allowed[k] = true
	}
	for _, k := range f.Kinds {
		if !allowed[k] {
			return pagination.Page[dtask.TimelineEntry]{}, apperrors.Validation("unknown timeline kind %q", k)
		}
	}
	repo, ok := s.repo.(engagementRepository)
	if !ok {
		return pagination.Page[dtask.TimelineEntry]{}, apperrors.Internal("timeline is not configured")
	}
	items, total, err := repo.Timeline(ctx, tenantID, taskID, f, page.Normalize())
	if err != nil {
		return pagination.Page[dtask.TimelineEntry]{}, err
	}
	if err := s.hideTimelineLinks(ctx, tenantID, items); err != nil {
		return pagination.Page[dtask.TimelineEntry]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func isTerminal(wf *dworkflow.Definition, stateKey string) bool {
	for _, st := range wf.Document.States {
		if st.Key == stateKey && st.IsTerminal {
			return true
		}
	}
	return false
}

// allowedTransitions returns transitions available from a state.
func allowedTransitions(wf *dworkflow.Definition, currentState string) []dworkflow.Transition {
	out := []dworkflow.Transition{}
	for _, t := range wf.Document.Transitions {
		if t.FromKey == currentState {
			out = append(out, t)
		}
	}
	return out
}

// buildGuardContext assembles the data declarative guards evaluate.

// RevertState returns a card to the state it had before a recorded
// transition. It is optimistic (expected_version), authorized like a
// transition, requires a reason and writes history plus an event. Normal
// transition guards are intentionally bypassed: this is an explicit repair
// path, not a workflow move. Permission rules are not (see checkRevert).
func (s *Service) RevertState(ctx context.Context, tenantID, taskID string, in RevertInput) (*dtask.Task, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	reason := strings.TrimSpace(in.Reason)
	if utf8.RuneCountInString(reason) < 3 || utf8.RuneCountInString(reason) > 2000 {
		return nil, apperrors.Validation("a revert reason of 3-2000 characters is required")
	}
	if in.HistoryID == "" {
		return nil, apperrors.Validation("history_id is required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionTransition, taskResource(t)); err != nil {
		return nil, err
	}
	if in.ExpectedVersion <= 0 || t.Version != in.ExpectedVersion {
		return nil, apperrors.ConcurrencyConflict(
			"task was modified concurrently (expected version %d, current version %d)", in.ExpectedVersion, t.Version,
		).WithDetails(map[string]any{"expected_version": in.ExpectedVersion, "current_version": t.Version, "timestamp": t.UpdatedAt})
	}
	wf, err := s.workflows.GetPublished(ctx, tenantID, t.WorkflowKey)
	if err != nil {
		return nil, err
	}
	entries, err := s.workflows.ListHistory(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	var source *dworkflow.History
	for i := range entries {
		if entries[i].ID == in.HistoryID {
			source = &entries[i]
			break
		}
	}
	if source == nil {
		return nil, apperrors.NotFound("history entry not found")
	}
	target := source.FromState
	if target == "" {
		return nil, apperrors.InvalidTransition("the first history entry has no previous state")
	}
	if target == t.StateKey {
		return nil, apperrors.Conflict("task is already in state %q", target)
	}
	if findWorkflowState(wf, target) == nil {
		return nil, apperrors.InvalidTransition("state %q is not in workflow %q", target, wf.Key)
	}
	if t.Blocked {
		if st := findWorkflowState(wf, target); st != nil && st.Category == dworkflow.CategoryActive {
			return nil, apperrors.Conflict("task is blocked by an unfinished dependency")
		}
	}
	from := t.StateKey
	if key, dec := s.transitionGate(ctx, t).checkRevert(wf, from, target); !dec.Allowed {
		return nil, transitionDenied(key, dec)
	}
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		t.StateKey = target
		t.Version++
		t.UpdatedAt = clock.Now()
		if t.IsCancelled() {
			t.CancelledAt, t.CancelledBy, t.CancelReason, t.CancelledFromState = nil, "", "", ""
		}
		// History does not record the earlier resolution, so a card put back
		// into a closed state gets that state's default.
		t.ClearResolution()
		if st := findWorkflowState(wf, target); st.IsTerminal {
			t.Resolve(dtask.DefaultResolutionFor(string(st.Category)), "", t.UpdatedAt)
		}
		if err := s.repo.Update(tx, t, in.ExpectedVersion); err != nil {
			return err
		}
		if err := s.workflows.RecordTransition(tx, tenantID, taskID, wf, from, target, "revert",
			string(idn.Type), idn.ID, reason); err != nil {
			return err
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskReverted, "task", t.ID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{
				"from_state": from, "to_state": target, "history_id": in.HistoryID,
				"reason": reason, "version": t.Version,
			})))
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// runPostTransitionActions applies the ordered actions inside the transition
// transaction. Each applied action publishes an audit event; the first error
// aborts the transaction, so the state change, history, events and every
// earlier action roll back together.
func (s *Service) runPostTransitionActions(ctx context.Context, tenantID string,
	t *dtask.Task, idn appctx.IdentityContext, actions []dworkflow.PostTransitionAction) error {
	if len(actions) == 0 {
		return nil
	}
	changed := false
	for i, action := range actions {
		mutated, details, err := s.runPostTransitionAction(ctx, tenantID, t, idn, action)
		if err != nil {
			return apperrors.Validation("post-transition action %d (%s): %v", i+1, action.Type, err)
		}
		changed = changed || mutated
		audit := map[string]any{
			"index": i + 1, "action": string(action.Type),
			"status": "applied", "details": details,
		}
		if err := s.events.Publish(ctx, devent.New(tenantID, devent.TypeTaskPostAction,
			"task", t.ID, string(idn.Type), idn.ID, mustJSON(audit))); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	t.Version++
	t.UpdatedAt = clock.Now()
	if err := s.repo.Update(ctx, t, t.Version-1); err != nil {
		return err
	}
	return s.events.Publish(ctx, devent.New(tenantID, devent.TypeTaskUpdated, "task", t.ID,
		string(idn.Type), idn.ID, mustJSON(map[string]any{"post_actions": len(actions)})))
}

// runPostTransitionAction executes one action. mutated reports whether the
// task itself changed (and therefore needs a second Update).
func (s *Service) runPostTransitionAction(ctx context.Context, tenantID string,
	t *dtask.Task, idn appctx.IdentityContext, action dworkflow.PostTransitionAction) (mutated bool, details map[string]any, err error) {
	switch action.Type {
	case dworkflow.PostActionAssign:
		added := []string{}
		for _, assignee := range action.AssigneeIDs {
			if assignee == "" || containsString(t.AssigneeIDs, assignee) {
				continue
			}
			t.AssigneeIDs = append(t.AssigneeIDs, assignee)
			added = append(added, assignee)
		}
		if len(added) > 0 {
			if err := s.events.Publish(ctx, devent.New(tenantID, devent.TypeTaskAssigned, "task", t.ID,
				string(idn.Type), idn.ID, mustJSON(map[string]any{"assignee_ids": added}))); err != nil {
				return false, nil, err
			}
		}
		return len(added) > 0, map[string]any{"assignee_ids": added}, nil

	case dworkflow.PostActionSetFields:
		attrs := map[string]any{}
		if len(t.Attributes) > 0 {
			_ = json.Unmarshal(t.Attributes, &attrs)
		}
		keys := make([]string, 0, len(action.Fields))
		for key := range action.Fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		changed, attrsChanged := false, false
		for _, key := range keys {
			value := action.Fields[key]
			switch key {
			case "title":
				text, ok := value.(string)
				if !ok || strings.TrimSpace(text) == "" {
					return false, nil, apperrors.Validation("title must be a non-empty string")
				}
				t.Title = text
			case "description":
				text, ok := value.(string)
				if !ok {
					return false, nil, apperrors.Validation("description must be a string")
				}
				t.Description = text
			case "priority":
				text, ok := value.(string)
				if !ok || !dtask.Priority(text).Valid() {
					return false, nil, apperrors.Validation("invalid priority %v", value)
				}
				t.Priority = dtask.Priority(text)
			case "due_date":
				text, ok := value.(string)
				if !ok {
					return false, nil, apperrors.Validation("due_date must be an RFC3339 string or empty")
				}
				if text == "" {
					t.DueDate = nil
				} else {
					at, parseErr := time.Parse(time.RFC3339, text)
					if parseErr != nil {
						return false, nil, apperrors.Validation("due_date: %v", parseErr)
					}
					t.DueDate = &at
				}
			default:
				attrs[key] = value
				attrsChanged = true
			}
			changed = true
		}
		if attrsChanged {
			raw, marshalErr := json.Marshal(attrs)
			if marshalErr != nil {
				return false, nil, marshalErr
			}
			t.Attributes = raw
		}
		return changed, map[string]any{"fields": keys}, nil

	case dworkflow.PostActionAddTags:
		added := []string{}
		for _, tag := range action.Tags {
			if tag == "" || containsString(t.Tags, tag) {
				continue
			}
			t.Tags = append(t.Tags, tag)
			added = append(added, tag)
		}
		return len(added) > 0, map[string]any{"tags_added": added}, nil

	case dworkflow.PostActionRemoveTags:
		removed := []string{}
		kept := t.Tags[:0]
		for _, tag := range t.Tags {
			if containsString(action.Tags, tag) {
				removed = append(removed, tag)
				continue
			}
			kept = append(kept, tag)
		}
		t.Tags = kept
		return len(removed) > 0, map[string]any{"tags_removed": removed}, nil

	case dworkflow.PostActionComment:
		now := clock.Now()
		c := &dtask.Comment{
			ID: id.NewID(), TenantID: tenantID, TaskID: t.ID,
			AuthorID: idn.ID, AuthorType: string(idn.Type),
			Body: action.Body, CreatedAt: now, UpdatedAt: now,
		}
		if usernames := dtask.ParseMentions(action.Body); len(usernames) > 0 && s.mentions != nil {
			ids, resolveErr := s.mentions.ResolveUsernames(ctx, tenantID, usernames)
			if resolveErr != nil {
				return false, nil, resolveErr
			}
			c.Mentions = dtask.MergeMentions(nil, ids, idn.ID)
		}
		if err := s.repo.AddComment(ctx, c); err != nil {
			return false, nil, err
		}
		if err := s.events.Publish(ctx, devent.New(tenantID, devent.TypeCommentCreated, "task", t.ID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{
				"comment_id": c.ID, "mentions": c.Mentions, "body": c.Body,
			}))); err != nil {
			return false, nil, err
		}
		return false, map[string]any{"comment_id": c.ID}, nil

	case dworkflow.PostActionNotify:
		if s.notifier != nil {
			if err := s.notifier.NotifyTask(ctx, tenantID, action.Recipients,
				action.Title, action.Body, "task", t.ID); err != nil {
				return false, nil, err
			}
		}
		if err := s.events.Publish(ctx, devent.New(tenantID, devent.TypeNotificationCreated, "task", t.ID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{
				"recipients": action.Recipients, "title": action.Title, "body": action.Body,
			}))); err != nil {
			return false, nil, err
		}
		return false, map[string]any{"recipients": action.Recipients}, nil

	case dworkflow.PostActionCreateLink:
		if action.ToTaskID == t.ID {
			return false, nil, apperrors.Validation("a task cannot link to itself")
		}
		linkType := action.LinkType
		if linkType == "" {
			linkType = dtask.RelRelated
		}
		rel := &dtask.TaskRelationship{
			ID: id.NewID(), TenantID: tenantID, FromTaskID: t.ID,
			ToTaskID: action.ToTaskID, TypeKey: linkType,
			CreatedBy: idn.ID, CreatedAt: clock.Now(),
		}
		if err := s.repo.CreateRelationship(ctx, rel); err != nil {
			return false, nil, err
		}
		if err := s.events.Publish(ctx, devent.New(tenantID, devent.TypeTaskLinkCreated, "task", t.ID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{
				"relationship_id": rel.ID, "to_task_id": rel.ToTaskID, "type_key": rel.TypeKey,
			}))); err != nil {
			return false, nil, err
		}
		return false, map[string]any{"relationship_id": rel.ID, "to_task_id": rel.ToTaskID}, nil
	}
	return false, nil, apperrors.Validation("unknown action %q", action.Type)

}

// buildGuardContext assembles the data declarative guards evaluate.
func (s *Service) buildGuardContext(ctx context.Context, tenantID string, t *dtask.Task) (dworkflow.GuardContext, error) {
	attrs := map[string]any{}
	if len(t.Attributes) > 0 {
		if err := json.Unmarshal(t.Attributes, &attrs); err != nil {
			attrs = map[string]any{}
		}
	}
	subtasks, _ := s.repo.SubtaskStates(ctx, tenantID, t.ID)
	atts, _ := s.repo.ListAttachments(ctx, tenantID, t.ID)
	artifacts := make([]string, 0, len(atts))
	for _, a := range atts {
		artifacts = append(artifacts, a.FileName)
	}
	idn, _ := appctx.IdentityFrom(ctx)
	isAssignee := false
	for _, a := range t.AssigneeIDs {
		if a == idn.ID {
			isAssignee = true
		}
	}
	// Approval-based guards read recorded review verdicts. A repository
	// failure must fail the transition closed rather than count zero.
	approvals := 0
	if reviews, err := s.repo.ListReviews(ctx, tenantID, t.ID); err != nil {
		return dworkflow.GuardContext{}, err
	} else {
		approvals = dtask.SummarizeReviews(reviews).Approved
	}
	return dworkflow.GuardContext{
		TaskAttributes:  attrs,
		Tags:            t.Tags,
		ActorID:         idn.ID,
		ActorIsAssignee: isAssignee,
		ApprovalsDone:   approvals,
		SubtaskStates:   subtasks,
		Artifacts:       artifacts,
	}, nil
}

// ClaimForAgent atomically claims a task for an agent (PRD 18.3, 18.7).
func (s *Service) ClaimForAgent(ctx context.Context, tenantID, taskID, agentID string, expectedVersion int) (*dtask.Task, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionClaim, taskResource(t)); err != nil {
		return nil, err
	}
	for _, a := range t.AssigneeIDs {
		if a == agentID {
			return t, nil // already claimed by this agent (idempotent)
		}
	}
	var claimed *dtask.Task
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		var err error
		if claimed, err = s.repo.ClaimAtomic(tx, tenantID, taskID, []string{agentID}, expectedVersion); err != nil {
			return err
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskClaimed, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"agent_id": agentID})))
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// ReleaseForAgent returns a claimed task to the pool. A task that the agent does
// not hold is a conflict.
func (s *Service) ReleaseForAgent(ctx context.Context, tenantID, taskID, agentID string, expectedVersion int) (*dtask.Task, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionAssign, taskResource(t)); err != nil {
		return nil, err
	}
	found := false
	remaining := make([]string, 0, len(t.AssigneeIDs))
	for _, a := range t.AssigneeIDs {
		if a == agentID {
			found = true
			continue
		}
		remaining = append(remaining, a)
	}
	if !found {
		return nil, apperrors.Conflict("agent %s does not hold task %s", agentID, taskID)
	}
	if t.Version != expectedVersion {
		return nil, apperrors.ConcurrencyConflict(
			"task was modified concurrently (expected version %d, current version %d)", expectedVersion, t.Version,
		).WithDetails(map[string]any{
			"expected_version": expectedVersion,
			"current_version":  t.Version,
			"timestamp":        t.UpdatedAt,
		})
	}
	t.AssigneeIDs = remaining
	t.Version++
	t.UpdatedAt = clock.Now()
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		// Retry semantics: caller may reload and retry; surface conflict.
		if err := s.repo.Update(tx, t, expectedVersion); err != nil {
			return err
		}
		if err := s.publishUpdated(tx, idn, t, []string{"assignee_ids"}); err != nil {
			return err
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskReleased, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"agent_id": agentID})))
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Cancellation bounds, in characters of the trimmed reason.
const (
	MinCancelReasonLength = 3
	MaxCancelReasonLength = 2000
)

// CancelInput carries the mandatory reason for cancelling a card.
type CancelInput struct {
	Reason string `json:"reason"`
}

// Cancel performs a first-class card cancellation: it validates the
// mandatory reason, authorizes through the policy service, rejects cards
// that are already finished, persists the reason/actor/timestamp, records a
// system comment and a domain event, and (when the workflow defines a
// terminal "cancelled" state) moves the card there. Without such a state the
// card is archived, which keeps older workflows working. Everything after
// authorization runs in one transaction.
func (s *Service) Cancel(ctx context.Context, tenantID, taskID string, in CancelInput) (*dtask.Task, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	reason := strings.TrimSpace(in.Reason)
	if n := utf8.RuneCountInString(reason); n < MinCancelReasonLength || n > MaxCancelReasonLength {
		return nil, apperrors.Validation("reason must be %d-%d characters (got %d)", MinCancelReasonLength, MaxCancelReasonLength, n)
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	// Cancelling removes a card from active work exactly like archiving, so
	// it reuses the archive permission from the existing policy vocabulary.
	if err := s.require(ctx, dpolicy.ActionArchive, taskResource(t)); err != nil {
		return nil, err
	}
	if t.IsCancelled() {
		return nil, apperrors.Conflict("task is already cancelled")
	}
	if t.ArchivedAt != nil {
		return nil, apperrors.Conflict("task is archived; restore it before cancelling")
	}
	wf, err := s.workflows.GetPublished(ctx, tenantID, t.WorkflowKey)
	if err != nil {
		return nil, err
	}
	if st := findWorkflowState(wf, t.StateKey); st != nil {
		if st.Category == dworkflow.CategoryCancelled {
			return nil, apperrors.Conflict("task is already in cancelled state %q", t.StateKey)
		}
		if st.Category == dworkflow.CategoryDone || st.IsTerminal {
			return nil, apperrors.Conflict("task is completed (state %q) and cannot be cancelled", t.StateKey)
		}
	}
	fromState := t.StateKey
	target := terminalCancelledState(wf)
	transitionKey := ""
	if target != nil {
		key, dec := s.transitionGate(ctx, t).checkMove(wf, fromState, target.Key)
		if err := transitionDenied(key, dec); err != nil {
			return nil, err
		}
		t.StateKey = target.Key
		transitionKey = key
		if transitionKey == "" {
			transitionKey = "cancel"
		}
	}
	now := clock.Now()
	t.CancelledAt = &now
	t.CancelledBy = idn.ID
	t.CancelReason = reason
	t.CancelledFromState = fromState
	t.Resolve(dtask.ResolutionCancelled, "", now)
	t.Version++
	t.UpdatedAt = now

	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.repo.Update(tx, t, t.Version-1); err != nil {
			return err
		}
		if target != nil {
			if err := s.workflows.RecordTransition(tx, tenantID, taskID, wf, fromState, target.Key, transitionKey,
				string(idn.Type), idn.ID, "Cancelled: "+reason); err != nil {
				return err
			}
		} else {
			// Backward-compatible fallback: no terminal cancelled state in
			// the workflow, so archive the card and keep the metadata.
			if err := s.repo.Archive(tx, tenantID, taskID, now); err != nil {
				return err
			}
			t.ArchivedAt = &now
		}
		c := &dtask.Comment{
			ID:         id.NewID(),
			TenantID:   tenantID,
			TaskID:     taskID,
			AuthorID:   "system",
			AuthorType: "system",
			Body:       "Card cancelled.\n\nReason: " + reason,
			CreatedAt:  now,
			UpdatedAt:  now,
		}
		if err := s.repo.AddComment(tx, c); err != nil {
			return err
		}
		if err := s.events.Publish(tx, devent.New(tenantID, devent.TypeCommentCreated, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"comment_id": c.ID}))); err != nil {
			return err
		}
		recipients, skipped := notificationRecipients(t)
		payload := map[string]any{
			"reason": reason, "from_state": fromState, "to_state": t.StateKey,
			"archived": target == nil, "title": t.Title,
			"reporter_id": t.ReporterID, "assignee_ids": t.AssigneeIDs,
			"recipient_ids": recipients,
		}
		if skipped != "" {
			payload["notify_skipped_reason"] = skipped
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskCancelled, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(payload)))
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Restore undoes a cancellation (clearing metadata and returning the card to
// the state it was cancelled from when the workflow had a cancelled state),
// or unarchives a plainly archived card. Requires the restore permission.
func (s *Service) Restore(ctx context.Context, tenantID, taskID string) (*dtask.Task, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionRestore, taskResource(t)); err != nil {
		return nil, err
	}
	if !t.IsCancelled() && t.ArchivedAt == nil {
		return nil, apperrors.Conflict("task is not cancelled or archived")
	}
	fromState := t.StateKey
	restoreState := ""
	if t.IsCancelled() {
		restoreState = t.CancelledFromState
	}
	var wf *dworkflow.Definition
	if restoreState != "" && restoreState != fromState {
		wf, err = s.workflows.GetPublished(ctx, tenantID, t.WorkflowKey)
		if err != nil {
			return nil, err
		}
		if key, dec := s.transitionGate(ctx, t).checkMove(wf, fromState, restoreState); !dec.Allowed {
			return nil, transitionDenied(key, dec)
		}
	}
	now := clock.Now()
	// Unarchiving a card that was closed normally keeps its resolution.
	if t.IsCancelled() {
		t.ClearResolution()
	}
	t.CancelledAt = nil
	t.CancelledBy = ""
	t.CancelReason = ""
	t.CancelledFromState = ""
	t.Version++
	t.UpdatedAt = now
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if wf != nil {
			if err := s.workflows.RecordTransition(tx, tenantID, taskID, wf, fromState, restoreState, "restore",
				string(idn.Type), idn.ID, "Cancellation reverted"); err != nil {
				return err
			}
			t.StateKey = restoreState
		}
		if t.ArchivedAt != nil {
			if err := s.repo.Restore(tx, tenantID, taskID); err != nil {
				return err
			}
			t.ArchivedAt = nil
		}
		if err := s.repo.Update(tx, t, t.Version-1); err != nil {
			return err
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskRestored, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"from_state": fromState, "to_state": t.StateKey})))
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Reopen bounds, in characters of the trimmed note.
const (
	MinReopenNoteLength = 3
	MaxReopenNoteLength = 2000
)

// ReopenInput carries the mandatory note for reopening a cancelled card.
type ReopenInput struct {
	Note string `json:"note"`
	// TransitionKey optionally selects a configured transition out of the
	// cancelled state. Empty picks the state the card was cancelled from.
	TransitionKey string `json:"transition_key,omitempty"`
}

// Reopen brings a cancelled card back into active work. It is the workflow
// "reopen" transition: it requires a note, leaves the cancelled terminal
// state (or unarchives the backward-compatible archive fallback), preserves
// the original cancellation reason/actor in workflow history, comments and
// the event stream, and emits a task.reopened domain event. The REST
// transport additionally records an audit event.
func (s *Service) Reopen(ctx context.Context, tenantID, taskID string, in ReopenInput) (*dtask.Task, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	note := strings.TrimSpace(in.Note)
	if n := utf8.RuneCountInString(note); n < MinReopenNoteLength || n > MaxReopenNoteLength {
		return nil, apperrors.Validation("note must be %d-%d characters (got %d)", MinReopenNoteLength, MaxReopenNoteLength, n)
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	// Reopening undoes a cancellation, so it reuses the restore permission.
	if err := s.require(ctx, dpolicy.ActionRestore, taskResource(t)); err != nil {
		return nil, err
	}
	wf, err := s.workflows.GetPublished(ctx, tenantID, t.WorkflowKey)
	if err != nil {
		return nil, err
	}
	if !IsCancelledTask(wf, t) {
		return nil, apperrors.Conflict("task is not cancelled")
	}
	fromState := t.StateKey
	target := reopenDestination(wf, t, in.TransitionKey)
	if target == "" {
		return nil, apperrors.Conflict("no state available to reopen the task into")
	}
	transitionKey, dec := s.transitionGate(ctx, t).checkMove(wf, fromState, target)
	if err := transitionDenied(transitionKey, dec); err != nil {
		return nil, err
	}
	if transitionKey == "" {
		transitionKey = "reopen"
	}

	// Snapshot the cancellation record before clearing it: it is kept in
	// history, the system comment and the event payload.
	cancelReason, cancelledBy, cancelledAt := t.CancelReason, t.CancelledBy, t.CancelledAt
	now := clock.Now()
	t.StateKey = target
	t.ClearResolution()
	t.CancelledAt = nil
	t.CancelledBy = ""
	t.CancelReason = ""
	t.CancelledFromState = ""
	t.Version++
	t.UpdatedAt = now

	historyNote := "Reopened: " + note
	commentBody := "Card reopened.\n\nNote: " + note
	if cancelReason != "" || cancelledBy != "" || cancelledAt != nil {
		historyNote += " (previous cancellation"
		commentBody += "\n\nPrevious cancellation"
		if cancelledBy != "" {
			historyNote += " by " + cancelledBy
			commentBody += " by " + cancelledBy
		}
		if cancelledAt != nil {
			commentBody += " at " + cancelledAt.UTC().Format(time.RFC3339)
		}
		if cancelReason != "" {
			historyNote += ": " + cancelReason
			commentBody += ":\n" + cancelReason
		}
		historyNote += ")"
	}

	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if t.ArchivedAt != nil {
			if err := s.repo.Restore(tx, tenantID, taskID); err != nil {
				return err
			}
			t.ArchivedAt = nil
		}
		if err := s.repo.Update(tx, t, t.Version-1); err != nil {
			return err
		}
		// A plain archive fallback reopens in place; only a real state change
		// needs a workflow history entry.
		if target != fromState {
			if err := s.workflows.RecordTransition(tx, tenantID, taskID, wf, fromState, target, transitionKey,
				string(idn.Type), idn.ID, historyNote); err != nil {
				return err
			}
		}
		c := &dtask.Comment{
			ID:         id.NewID(),
			TenantID:   tenantID,
			TaskID:     taskID,
			AuthorID:   "system",
			AuthorType: "system",
			Body:       commentBody,
			CreatedAt:  now,
			UpdatedAt:  now,
		}
		if err := s.repo.AddComment(tx, c); err != nil {
			return err
		}
		if err := s.events.Publish(tx, devent.New(tenantID, devent.TypeCommentCreated, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"comment_id": c.ID}))); err != nil {
			return err
		}
		payload := map[string]any{
			"note": note, "from_state": fromState, "to_state": target,
			"transition_key": transitionKey, "cancel_reason": cancelReason, "cancelled_by": cancelledBy,
		}
		if cancelledAt != nil {
			payload["cancelled_at"] = cancelledAt.UTC().Format(time.RFC3339)
		}
		recipients, skipped := notificationRecipients(t)
		payload["reporter_id"] = t.ReporterID
		payload["assignee_ids"] = t.AssigneeIDs
		payload["recipient_ids"] = recipients
		if skipped != "" {
			payload["notify_skipped_reason"] = skipped
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskReopened, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(payload)))
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// AvailableTransition is one transition out of a task's current state.
type AvailableTransition struct {
	dworkflow.Transition
	// ToTerminal lets the client ask for a resolution before submitting.
	ToTerminal bool `json:"to_terminal"`
	// Allowed says whether the caller may execute the transition, and
	// DeniedReason why not. TransitionsFor fills both.
	Allowed      bool   `json:"allowed"`
	DeniedReason string `json:"denied_reason,omitempty"`
}

// AvailableTransitions returns the transitions out of the task's current
// state, without judging the caller. A cancelled card additionally gets a
// synthetic "reopen" transition pointing at the state a reopen would return
// it to, so agents and the UI discover the reopen flow the same way as any
// move.
func AvailableTransitions(wf *dworkflow.Definition, t *dtask.Task) []AvailableTransition {
	out := []AvailableTransition{}
	if wf == nil || t == nil {
		return out
	}
	for _, tr := range wf.Document.Transitions {
		if tr.FromKey == t.StateKey {
			target := findWorkflowState(wf, tr.ToKey)
			out = append(out, AvailableTransition{Transition: tr, ToTerminal: target != nil && target.IsTerminal})
		}
	}
	if IsCancelledTask(wf, t) {
		if target := ReopenTarget(wf, t); target != "" {
			has := false
			for _, tr := range out {
				if tr.Key == "reopen" {
					has = true
				}
			}
			if !has {
				out = append(out, AvailableTransition{Transition: dworkflow.Transition{
					Key: "reopen", FromKey: t.StateKey, ToKey: target, Label: "Reopen",
					Description: "Return the cancelled card to active work; a note is required.",
				}})
			}
		}
	}
	return out
}

// IsCancelledTask reports whether a task is cancelled, either through
// cancellation metadata or by sitting in a state whose category is
// cancelled.
func IsCancelledTask(wf *dworkflow.Definition, t *dtask.Task) bool {
	if t == nil {
		return false
	}
	if t.IsCancelled() {
		return true
	}
	st := findWorkflowState(wf, t.StateKey)
	return st != nil && st.Category == dworkflow.CategoryCancelled
}

// ReopenTarget returns the state a reopen should return to: the state the
// card was cancelled from while it still exists and accepts work, else the
// workflow's initial state. Empty when neither is usable.
func ReopenTarget(wf *dworkflow.Definition, t *dtask.Task) string {
	if wf == nil || t == nil {
		return ""
	}
	if s := t.CancelledFromState; s != "" && reopenableState(wf, s) {
		return s
	}
	if s := wf.Document.InitialState; reopenableState(wf, s) {
		return s
	}
	return ""
}

// reopenDestination is where a reopen leads: the target of the configured
// transition transitionKey names, when it can receive the card, else
// ReopenTarget.
func reopenDestination(wf *dworkflow.Definition, t *dtask.Task, transitionKey string) string {
	if transitionKey != "" {
		for _, tr := range wf.Document.Transitions {
			if tr.FromKey == t.StateKey && tr.Key == transitionKey && reopenableState(wf, tr.ToKey) {
				return tr.ToKey
			}
		}
	}
	return ReopenTarget(wf, t)
}

// reopenableState reports whether a state can receive a reopened card: it
// must exist, not be cancelled and not be terminal.
func reopenableState(wf *dworkflow.Definition, key string) bool {
	st := findWorkflowState(wf, key)
	return st != nil && st.Category != dworkflow.CategoryCancelled && !st.IsTerminal
}

// notificationRecipients returns the deduplicated reporter + assignees for a
// cancellation/reopen event, plus a reason when nobody can be notified.
func notificationRecipients(t *dtask.Task) ([]string, string) {
	ids := make([]string, 0, len(t.AssigneeIDs)+1)
	seen := map[string]bool{}
	add := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	add(t.ReporterID)
	for _, a := range t.AssigneeIDs {
		add(a)
	}
	if len(ids) == 0 {
		return ids, "card has no reporter or assignee to notify"
	}
	return ids, ""
}

// findWorkflowState returns the state with the given key, or nil.
func findWorkflowState(wf *dworkflow.Definition, key string) *dworkflow.State {
	for i := range wf.Document.States {
		if wf.Document.States[i].Key == key {
			return &wf.Document.States[i]
		}
	}
	return nil
}

// terminalCancelledState returns the first terminal state whose category is
// "cancelled", or nil when the workflow has no such state.
func terminalCancelledState(wf *dworkflow.Definition) *dworkflow.State {
	for i := range wf.Document.States {
		st := &wf.Document.States[i]
		if st.Category == dworkflow.CategoryCancelled && st.IsTerminal {
			return st
		}
	}
	return nil
}

// Comments, relationships, attachments.

// AssignUser adds identityID to the card's assignees and keeps the others. It
// needs the assign permission and does nothing if the person is assigned.
func (s *Service) AssignUser(ctx context.Context, tenantID, taskID, identityID string) error {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return err
	}
	if err := s.require(ctx, dpolicy.ActionAssign, taskResource(t)); err != nil {
		return err
	}
	if containsString(t.AssigneeIDs, identityID) {
		return nil
	}
	expectedVersion := t.Version
	t.AssigneeIDs = append(t.AssigneeIDs, identityID)
	t.Version++
	t.UpdatedAt = clock.Now()
	return s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.repo.Update(tx, t, expectedVersion); err != nil {
			return err
		}
		if err := s.publishUpdated(tx, idn, t, []string{"assignee_ids"}); err != nil {
			return err
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskAssigned, "task", t.ID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"assignee_ids": []string{identityID}})))
	})
}

// AddSystemComment writes an automation's comment on a card, authored by the
// system. It needs the comment permission of whoever the automation runs as.
// marker starts the comment and identifies it: a card that already has a
// comment starting with marker is left alone. Like the automation comments
// before it, it publishes no event, so it cannot trigger notifications.
func (s *Service) AddSystemComment(ctx context.Context, tenantID, taskID, marker, body string) error {
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return err
	}
	if err := s.require(ctx, dpolicy.ActionComment, taskResource(t)); err != nil {
		return err
	}
	comments, err := s.repo.ListComments(ctx, tenantID, taskID)
	if err != nil {
		return err
	}
	for _, c := range comments {
		if strings.HasPrefix(c.Body, marker) {
			return nil
		}
	}
	now := clock.Now()
	return s.repo.AddComment(ctx, &dtask.Comment{
		ID: id.NewID(), TenantID: tenantID, TaskID: taskID, AuthorID: "system", AuthorType: "system",
		Body: marker + " " + body, CreatedAt: now, UpdatedAt: now,
	})
}

// CommentInput creates a comment or a reply. ParentCommentID is optional:
// empty keeps the flat (pre-threading) shape.
type CommentInput struct {
	Body            string   `json:"body"`
	Internal        bool     `json:"internal"`
	Mentions        []string `json:"mentions"`
	ParentCommentID string   `json:"parent_comment_id"`
}

// AddComment appends a comment or reply and resolves @username mentions in
// its body to tenant identities. Explicit mention IDs are merged with the
// resolved names; duplicates and self-mentions are dropped. The resulting
// mention list is persisted on the comment and carried by the
// comment.created event so the notification engine can deliver one
// notification per mentioned identity.
func (s *Service) AddComment(ctx context.Context, tenantID, taskID string, in CommentInput) (*dtask.Comment, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionComment, taskResource(t)); err != nil {
		return nil, err
	}
	if len(in.Body) == 0 || len(in.Body) > 10000 {
		return nil, apperrors.Validation("comment body must be 1-10000 characters")
	}
	resolved := []string(nil)
	if usernames := dtask.ParseMentions(in.Body); len(usernames) > 0 && s.mentions != nil {
		ids, err := s.mentions.ResolveUsernames(ctx, tenantID, usernames)
		if err != nil {
			return nil, err
		}
		resolved = ids
	}
	in.Mentions = dtask.MergeMentions(in.Mentions, resolved, idn.ID)
	var parentID *string
	if in.ParentCommentID != "" {
		// Replies must point at a comment on the same task.
		if _, err := s.repo.GetComment(ctx, tenantID, taskID, in.ParentCommentID); err != nil {
			return nil, err
		}
		pid := in.ParentCommentID
		parentID = &pid
	}
	now := clock.Now()
	c := &dtask.Comment{
		ID:         id.NewID(),
		TenantID:   tenantID,
		TaskID:     taskID,
		ParentID:   parentID,
		AuthorID:   idn.ID,
		AuthorType: string(idn.Type),
		Body:       in.Body,
		Internal:   in.Internal,
		Mentions:   in.Mentions,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.repo.AddComment(tx, c); err != nil {
			return err
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeCommentCreated, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{
				"comment_id": c.ID, "parent_comment_id": in.ParentCommentID,
				"mentions": c.Mentions, "body": c.Body,
			})))
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ResolveComment marks a comment resolved, recording who and when. It is
// idempotent: resolving an already-resolved comment refreshes the note.
func (s *Service) ResolveComment(ctx context.Context, tenantID, taskID, commentID, note string) (*dtask.Comment, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionComment, taskResource(t)); err != nil {
		return nil, err
	}
	c, err := s.repo.GetComment(ctx, tenantID, taskID, commentID)
	if err != nil {
		return nil, err
	}
	now := clock.Now()
	c.ResolvedAt = &now
	c.ResolvedBy = idn.ID
	c.ResolutionNote = note
	c.UpdatedAt = now
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.repo.UpdateCommentResolution(tx, c); err != nil {
			return err
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeCommentResolved, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"comment_id": c.ID, "note": note})))
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// UnresolveComment reopens a resolved comment.
func (s *Service) UnresolveComment(ctx context.Context, tenantID, taskID, commentID string) (*dtask.Comment, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionComment, taskResource(t)); err != nil {
		return nil, err
	}
	c, err := s.repo.GetComment(ctx, tenantID, taskID, commentID)
	if err != nil {
		return nil, err
	}
	c.ResolvedAt = nil
	c.ResolvedBy = ""
	c.ResolutionNote = ""
	c.UpdatedAt = clock.Now()
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.repo.UpdateCommentResolution(tx, c); err != nil {
			return err
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeCommentUnresolved, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"comment_id": c.ID})))
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ListComments returns the discussion as threads: top-level comments in
// chronological order with replies nested under their parents. Comments
// without a parent are unchanged from the flat listing.
func (s *Service) ListComments(ctx context.Context, tenantID, taskID string) ([]dtask.Comment, error) {
	if err := s.RequireReadable(ctx, tenantID, taskID); err != nil {
		return nil, err
	}
	flat, err := s.repo.ListComments(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	return ThreadComments(flat), nil
}

// ListCommentsPage returns one keyset page of the discussion as a flat,
// chronological list (roots and replies together). Clients thread it locally,
// which keeps incremental loading trivial; the cursor always points at the
// last top-level comment so a page never splits a reply subtree.
func (s *Service) ListCommentsPage(ctx context.Context, tenantID, taskID string, req pagination.CursorRequest) (pagination.CursorPage[dtask.Comment], error) {
	if err := s.RequireReadable(ctx, tenantID, taskID); err != nil {
		return pagination.CursorPage[dtask.Comment]{}, err
	}
	return s.repo.ListCommentPage(ctx, tenantID, taskID, req)
}

// ThreadComments nests replies under their parents, preserving chronological
// order at every level. Orphaned replies (parent missing) are promoted to
// top-level entries so no content is lost. It is pure and safe for any depth.
func ThreadComments(flat []dtask.Comment) []dtask.Comment {
	byID := make(map[string]dtask.Comment, len(flat))
	children := make(map[string][]string, len(flat))
	for _, c := range flat {
		c.Replies = nil
		c.ReplyCount = 0
		byID[c.ID] = c
	}
	var roots []string
	for _, c := range flat {
		if c.ParentID != nil {
			if _, ok := byID[*c.ParentID]; ok {
				children[*c.ParentID] = append(children[*c.ParentID], c.ID)
				continue
			}
		}
		roots = append(roots, c.ID)
	}
	var build func(string) dtask.Comment
	build = func(id string) dtask.Comment {
		c := byID[id]
		kids := children[id]
		c.ReplyCount = len(kids)
		for _, kid := range kids {
			c.Replies = append(c.Replies, build(kid))
		}
		return c
	}
	out := make([]dtask.Comment, 0, len(roots))
	for _, id := range roots {
		out = append(out, build(id))
	}
	return out
}

type CreateRelationshipInput struct {
	FromTaskID string `json:"from_task_id"`
	ToTaskID   string `json:"to_task_id"`
	TypeKey    string `json:"type_key"`
}

var knownRelTypes = map[string]bool{
	dtask.RelParentChild: true, dtask.RelBlocks: true, dtask.RelDependsOn: true,
	dtask.RelRelated: true, dtask.RelDuplicates: true, dtask.RelClones: true,
	dtask.RelCausedBy: true, dtask.RelImplements: true,
	dtask.RelTests: true, dtask.RelReferences: true,
}

// relationshipEdge normalizes a cycle-relevant relationship to its directed
// edge. depends_on is the same edge stated from the other side: A depends on B
// means B blocks A. duplicates/clones/caused_by point from the subject to the
// target.
func relationshipEdge(rel dtask.TaskRelationship) (from, to string, ok bool) {
	switch rel.TypeKey {
	case dtask.RelBlocks:
		return rel.FromTaskID, rel.ToTaskID, true
	case dtask.RelDependsOn:
		return rel.ToTaskID, rel.FromTaskID, true
	default:
		if dtask.RelationshipRejectsCycle(rel.TypeKey) {
			return rel.FromTaskID, rel.ToTaskID, true
		}
		return "", "", false
	}
}

// dependencyWouldCycle reports whether adding the requested edge closes a
// cycle in the existing graph for a cycle-rejecting relationship type. pending
// adds edges that are not stored yet.
func (s *Service) dependencyWouldCycle(ctx context.Context, tenantID, fromTaskID, toTaskID, typeKey string, pending ...dtask.TaskRelationship) (bool, error) {
	var edgeFrom, edgeTo string
	switch typeKey {
	case dtask.RelBlocks:
		edgeFrom, edgeTo = fromTaskID, toTaskID
	case dtask.RelDependsOn:
		edgeFrom, edgeTo = toTaskID, fromTaskID
	default:
		if !dtask.RelationshipRejectsCycle(typeKey) {
			return false, nil
		}
		edgeFrom, edgeTo = fromTaskID, toTaskID
	}
	queue := []string{edgeTo}
	seen := map[string]bool{edgeTo: true}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current == edgeFrom {
			return true, nil
		}
		rels, err := s.repo.ListRelationships(ctx, tenantID, current)
		if err != nil {
			return false, err
		}
		for _, rel := range append(rels, pending...) {
			from, to, ok := relationshipEdge(rel)
			if !ok || from != current || seen[to] {
				continue
			}
			seen[to] = true
			queue = append(queue, to)
		}
	}
	return false, nil
}

func (s *Service) CreateRelationship(ctx context.Context, tenantID string, in CreateRelationshipInput) (*dtask.TaskRelationship, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := validateRelationshipType(in.FromTaskID, in.ToTaskID, in.TypeKey); err != nil {
		return nil, err
	}
	from, err := s.card(ctx, tenantID, in.FromTaskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionEdit, taskResource(from)); err != nil {
		return nil, err
	}
	if err := s.validateRelationshipTarget(ctx, tenantID, in.FromTaskID, in.ToTaskID, in.TypeKey); err != nil {
		return nil, err
	}
	rel := &dtask.TaskRelationship{
		ID:         id.NewID(),
		TenantID:   tenantID,
		FromTaskID: in.FromTaskID,
		ToTaskID:   in.ToTaskID,
		TypeKey:    in.TypeKey,
		CreatedBy:  idn.ID,
		CreatedAt:  clock.Now(),
	}
	if in.TypeKey != dtask.RelParentChild {
		if err := s.repo.CreateRelationship(ctx, rel); err != nil {
			return nil, err
		}
		return rel, nil
	}
	// parent_child also moves the source task under the target.
	tt, err := s.types.Get(ctx, tenantID, from.TypeKey)
	if err != nil {
		return nil, err
	}
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.setParent(tx, from, tt, in.ToTaskID); err != nil {
			return err
		}
		from.Version++
		from.UpdatedAt = clock.Now()
		if err := s.repo.Update(tx, from, from.Version-1); err != nil {
			return err
		}
		if err := s.repo.CreateRelationship(tx, rel); err != nil {
			return err
		}
		return s.publishUpdated(tx, idn, from, []string{"parent_id"})
	})
	if err != nil {
		return nil, err
	}
	return rel, nil
}

func (s *Service) ListRelationships(ctx context.Context, tenantID, taskID string) ([]dtask.TaskRelationship, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if scope.All {
		return s.repo.ListRelationships(ctx, tenantID, taskID)
	}
	if _, err := s.card(ctx, tenantID, taskID); err != nil {
		return nil, err
	}
	rels, err := s.repo.ListRelationships(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	return s.hideLinkedCards(ctx, tenantID, scope, taskID, rels)
}

// ListBoardDependencies returns the blocks/depends_on edges with both ends on
// one board, for the read-only dependency graph.
func (s *Service) ListBoardDependencies(ctx context.Context, tenantID, boardID string, shown []string) ([]dtask.TaskRelationship, error) {
	return s.repo.ListBoardDependencies(ctx, tenantID, boardID, shown)
}

// LinkAsOrigin records a typed relationship from a newly filed card to the
// task it came from. It is the internal link used by agent card filing: the
// caller has already created fromTaskID, and both tasks are checked to belong
// to the tenant. It runs inside the caller's transaction.
func (s *Service) LinkAsOrigin(ctx context.Context, tenantID, fromTaskID, originTaskID, typeKey string) (*dtask.TaskRelationship, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if fromTaskID == originTaskID {
		return nil, apperrors.Validation("a task cannot relate to itself")
	}
	if !knownRelTypes[typeKey] {
		return nil, apperrors.Validation("unknown relationship type %q", typeKey)
	}
	if _, err := s.repo.Get(ctx, tenantID, fromTaskID); err != nil {
		return nil, err
	}
	if _, err := s.card(ctx, tenantID, originTaskID); err != nil {
		return nil, err
	}
	rel := &dtask.TaskRelationship{
		ID:         id.NewID(),
		TenantID:   tenantID,
		FromTaskID: fromTaskID,
		ToTaskID:   originTaskID,
		TypeKey:    typeKey,
		CreatedBy:  idn.ID,
		CreatedAt:  clock.Now(),
	}
	if err := s.repo.CreateRelationship(ctx, rel); err != nil {
		return nil, err
	}
	return rel, nil
}

// DeleteRelationship removes a relationship; like creating one, it requires
// edit on the source task.
func (s *Service) DeleteRelationship(ctx context.Context, tenantID, relID string) error {
	if _, ok := appctx.IdentityFrom(ctx); !ok {
		return apperrors.Unauthorized("authentication required")
	}
	rel, err := s.repo.GetRelationship(ctx, tenantID, relID)
	if err != nil {
		return err
	}
	from, err := s.card(ctx, tenantID, rel.FromTaskID)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return apperrors.NotFound("task relationship not found") // like a missing one
	}
	if err != nil {
		return err
	}
	if err := s.require(ctx, dpolicy.ActionEdit, taskResource(from)); err != nil {
		return err
	}
	return s.repo.DeleteRelationship(ctx, tenantID, relID)
}

func (s *Service) ListAttachments(ctx context.Context, tenantID, taskID string) ([]dtask.Attachment, error) {
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionView, taskResource(t)); err != nil {
		return nil, err
	}
	return s.repo.ListAttachments(ctx, tenantID, taskID)
}

// Review workflow (KOS-IMP-04).

// RequestReviewInput asks one or more identities to review a task.
type RequestReviewInput struct {
	ReviewerIDs []string `json:"reviewer_ids"`
	Note        string   `json:"note"`
}

// RequestReview opens (or reopens) a review request per reviewer. Re-asking
// the same reviewer starts a new round on the same row.
func (s *Service) RequestReview(ctx context.Context, tenantID, taskID string, in RequestReviewInput) ([]dtask.ReviewRequest, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionEdit, taskResource(t)); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	normalized := []string{}
	for _, reviewerID := range in.ReviewerIDs {
		reviewerID = strings.TrimSpace(reviewerID)
		if reviewerID != "" && !seen[reviewerID] {
			seen[reviewerID] = true
			normalized = append(normalized, reviewerID)
		}
	}
	if len(normalized) == 0 {
		return nil, apperrors.Validation("reviewer_ids must contain at least one identity id")
	}
	now := clock.Now()
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		for _, reviewerID := range normalized {
			if err := s.repo.SaveReview(tx, &dtask.ReviewRequest{
				ID:          id.NewID(),
				TenantID:    tenantID,
				TaskID:      taskID,
				RequestedBy: idn.ID,
				ReviewerID:  reviewerID,
				Status:      dtask.ReviewPending,
				Note:        in.Note,
				RequestedAt: now,
			}); err != nil {
				return err
			}
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeReviewRequested, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"reviewer_ids": normalized})))
	})
	if err != nil {
		return nil, err
	}
	return s.repo.ListReviews(ctx, tenantID, taskID)
}

// RecordVerdictInput is one reviewer's structured outcome.
type RecordVerdictInput struct {
	Verdict dtask.ReviewVerdict `json:"verdict"`
	Summary string              `json:"summary"`
}

// RecordReviewVerdict records approve / request_changes for the calling
// identity, deciding their pending request when one exists. A summary is
// mandatory when requesting changes and capped for storage sanity.
func (s *Service) RecordReviewVerdict(ctx context.Context, tenantID, taskID string, in RecordVerdictInput) (*dtask.ReviewRequest, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionComment, taskResource(t)); err != nil {
		return nil, err
	}
	if !in.Verdict.Valid() {
		return nil, apperrors.Validation("verdict must be %q or %q", dtask.VerdictApprove, dtask.VerdictRequestChanges)
	}
	summary := strings.TrimSpace(in.Summary)
	if len(summary) > 5000 {
		return nil, apperrors.Validation("summary must be at most 5000 characters")
	}
	if in.Verdict == dtask.VerdictRequestChanges && summary == "" {
		return nil, apperrors.Validation("summary is required when requesting changes")
	}
	now := clock.Now()
	rr, err := s.repo.GetPendingReview(ctx, tenantID, taskID, idn.ID)
	if err != nil && !apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, err
	}
	if rr == nil {
		// A verdict without a prior request is still a valid review record.
		rr = &dtask.ReviewRequest{
			ID:          id.NewID(),
			TenantID:    tenantID,
			TaskID:      taskID,
			RequestedBy: idn.ID,
			ReviewerID:  idn.ID,
			RequestedAt: now,
		}
	}
	rr.ReviewerType = string(idn.Type)
	rr.Verdict = in.Verdict
	rr.Summary = summary
	rr.DecidedAt = &now
	if in.Verdict == dtask.VerdictApprove {
		rr.Status = dtask.ReviewApproved
	} else {
		rr.Status = dtask.ReviewChangesRequested
	}
	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.repo.SaveReview(tx, rr); err != nil {
			return err
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeReviewVerdict, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{
				"review_id": rr.ID, "reviewer_id": rr.ReviewerID, "verdict": rr.Verdict,
			})))
	})
	if err != nil {
		return nil, err
	}
	return rr, nil
}

// ListReviews returns every review request on a task.
func (s *Service) ListReviews(ctx context.Context, tenantID, taskID string) ([]dtask.ReviewRequest, error) {
	if err := s.RequireReadable(ctx, tenantID, taskID); err != nil {
		return nil, err
	}
	return s.repo.ListReviews(ctx, tenantID, taskID)
}

// ReviewSummary aggregates review verdict counts for a task.
func (s *Service) ReviewSummary(ctx context.Context, tenantID, taskID string) (dtask.ReviewSummary, error) {
	reviews, err := s.ListReviews(ctx, tenantID, taskID)
	if err != nil {
		return dtask.ReviewSummary{}, err
	}
	return dtask.SummarizeReviews(reviews), nil
}

// ReviewQueue returns pending review requests addressed to one identity.
func (s *Service) ReviewQueue(ctx context.Context, tenantID, reviewerID string, page pagination.PageRequest) (pagination.Page[dtask.ReviewQueueItem], error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return pagination.Page[dtask.ReviewQueueItem]{}, err
	}
	items, total, err := s.repo.ReviewQueue(ctx, tenantID, reviewerID, scope, page.Normalize())
	if err != nil {
		return pagination.Page[dtask.ReviewQueueItem]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// Board snapshot support.

func (s *Service) CountByStates(ctx context.Context, tenantID, boardID string, stateKeys []string) (int, error) {
	return s.repo.CountByStates(ctx, tenantID, boardID, stateKeys)
}

// Archive takes a card off the boards; Restore brings it back. It requires the
// archive permission on the card, like Cancel. The write and its event share
// one transaction. Archiving an archived card changes nothing.
func (s *Service) Archive(ctx context.Context, tenantID, taskID string) error {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return apperrors.Unauthorized("authentication required")
	}
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return err
	}
	if err := s.require(ctx, dpolicy.ActionArchive, taskResource(t)); err != nil {
		return err
	}
	if t.ArchivedAt != nil {
		return nil
	}
	return s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.repo.Archive(tx, tenantID, taskID, clock.Now()); err != nil {
			return err
		}
		return s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskArchived, "task", taskID,
			string(idn.Type), idn.ID, mustJSON(map[string]any{"title": t.Title, "state_key": t.StateKey})))
	})
}

// ResourceOf describes a card to the policy engine.
func ResourceOf(t *dtask.Task) dpolicy.Resource { return taskResource(t) }

func taskResource(t *dtask.Task) dpolicy.Resource {
	return dpolicy.Resource{
		Type:     "task",
		ID:       t.ID,
		TenantID: t.TenantID,
		NodeID:   t.NodeID,
		BoardID:  t.BoardID,
		Attributes: map[string]any{
			"assignee_ids": toAnySlice(t.AssigneeIDs),
			"creator_id":   t.CreatorID,
			"state_key":    t.StateKey,
			"type_key":     t.TypeKey,
			"workspace_id": t.WorkspaceID,
		},
		AnyMembership: true, // a task outside any board or node belongs to its workspace
	}
}

// validateAttributes checks a task/entity attributes object against its
// declared schema (required, types, select options, patterns).
func validateAttributes(schema []dentity.AttributeDefinition, attributes json.RawMessage) error {
	attrs := map[string]any{}
	if len(attributes) > 0 {
		if err := json.Unmarshal(attributes, &attrs); err != nil {
			return apperrors.Validation("attributes must be a JSON object")
		}
	}
	allowed := map[string]dentity.AttributeDefinition{}
	for _, a := range schema {
		allowed[a.Key] = a
		if a.Required {
			v, ok := attrs[a.Key]
			if !ok || v == nil || v == "" {
				return apperrors.Validation("attributes.%s is required", a.Key)
			}
		}
	}
	for k, v := range attrs {
		a, ok := allowed[k]
		if !ok {
			return apperrors.Validation("attributes.%s is not defined in the type schema", k)
		}
		if err := checkAttributeType(a, v); err != nil {
			return err
		}
	}
	return nil
}

func checkAttributeType(a dentity.AttributeDefinition, v any) error {
	ok := false
	switch a.Type {
	case dentity.TypeText, dentity.TypeLongText, dentity.TypeRichText, dentity.TypeURL,
		dentity.TypeEmail, dentity.TypePhone, dentity.TypeDuration:
		_, ok = v.(string)
	case dentity.TypeInteger, dentity.TypeDecimal, dentity.TypeCurrency, dentity.TypeRating:
		_, ok = v.(float64)
	case dentity.TypeBoolean:
		_, ok = v.(bool)
	case dentity.TypeDate, dentity.TypeDateTime:
		s, isStr := v.(string)
		ok = isStr && len(s) >= 8
	case dentity.TypeSingleSel:
		s, isStr := v.(string)
		if !isStr {
			return apperrors.Validation("attributes.%s must be a string", a.Key)
		}
		for _, opt := range a.Options {
			if opt.Value == s {
				return nil
			}
		}
		return apperrors.Validation("attributes.%s value %q is not one of the allowed options", a.Key, s)
	case dentity.TypeMultiSel, dentity.TypeUserRef, dentity.TypeAgentRef, dentity.TypeEntityRef:
		_, ok = v.([]any)
	case dentity.TypeFile, dentity.TypeJSON, dentity.TypeFormula:
		ok = true
	}
	if !ok {
		return apperrors.Validation("attributes.%s does not match declared type %s", a.Key, string(a.Type))
	}
	return nil
}

func validateTitle(title string) error {
	if !titlePattern.MatchString(title) {
		return apperrors.Validation("title is required (1-300 characters)")
	}
	return nil
}

func validateRequired(path, v string) error {
	if v == "" {
		return apperrors.Validation("%s is required", path)
	}
	return nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func toAnySlice(in []string) []any {
	out := make([]any, 0, len(in))
	for _, s := range in {
		out = append(out, s)
	}
	return out
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

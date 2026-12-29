// Package task implements the task engine (PRD 13). Tasks are the primary
// units of work; their types, fields, and relationships are configuration.
package task

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/kanbanos/platform/internal/domain/entity"
	"github.com/kanbanos/platform/internal/domain/policy"
)

// Builtin relationship type keys (PRD 13.3). Custom types are additive.
const (
	RelParentChild = "parent_child"
	RelBlocks      = "blocks"
	RelDependsOn   = "depends_on"
	RelRelated     = "related_to"
	RelDuplicates  = "duplicates"
	RelClones      = "clones"
	RelCausedBy    = "caused_by"
	RelImplements  = "implements"
	RelTests       = "tests"
	RelReferences  = "references"
)

// Priority is presentation-level ordering metadata, not workflow state.
type Priority string

const (
	PriorityCritical Priority = "critical"
	PriorityHigh     Priority = "high"
	PriorityMedium   Priority = "medium"
	PriorityLow      Priority = "low"
)

func (p Priority) Valid() bool {
	switch p {
	case PriorityCritical, PriorityHigh, PriorityMedium, PriorityLow, "":
		return true
	}
	return false
}

// Rank is the ordering weight of a priority: higher means more urgent. It is
// the value the task list sorts on, and the SQL ORDER BY uses the same CASE.
func (p Priority) Rank() int {
	switch p {
	case PriorityCritical:
		return 4
	case PriorityHigh:
		return 3
	case PriorityMedium:
		return 2
	case PriorityLow:
		return 1
	default:
		return 0
	}
}

// TaskType is a configurable task type definition (PRD 13.1).
type TaskType struct {
	ID                   string                       `json:"id"`
	TenantID             string                       `json:"tenant_id"`
	WorkspaceID          *string                      `json:"workspace_id,omitempty"`
	Key                  string                       `json:"key"`
	Name                 string                       `json:"name"`
	Description          string                       `json:"description,omitempty"`
	Icon                 string                       `json:"icon,omitempty"`
	Color                string                       `json:"color,omitempty"`
	WorkflowKey          string                       `json:"workflow_key"`
	RequiredCapabilities []string                     `json:"required_capabilities,omitempty"`
	AllowChildren        bool                         `json:"allow_children"`
	AttributeSchema      []entity.AttributeDefinition `json:"attribute_schema,omitempty"`
	DefaultPermissions   []string                     `json:"default_permissions,omitempty"`
	SortOrder            int                          `json:"sort_order"`
	Active               bool                         `json:"active"`
}

// Task is an operational task record (PRD 2.2 distinction).
type Task struct {
	ID              string          `json:"id"`
	TenantID        string          `json:"tenant_id"`
	WorkspaceID     string          `json:"workspace_id"`
	Number          int64           `json:"number"`
	TypeKey         string          `json:"type_key"`
	Title           string          `json:"title"`
	Description     string          `json:"description,omitempty"`
	WorkflowKey     string          `json:"workflow_key"`
	WorkflowVersion int             `json:"workflow_version"`
	StateKey        string          `json:"state_key"`
	Priority        Priority        `json:"priority,omitempty"`
	AssigneeIDs     []string        `json:"assignee_ids,omitempty"`
	ReporterID      string          `json:"reporter_id,omitempty"`
	CreatorID       string          `json:"creator_id"`
	BoardID         *string         `json:"board_id,omitempty"`
	NodeID          *string         `json:"node_id,omitempty"`
	ParentID        *string         `json:"parent_id,omitempty"`
	StartDate       *time.Time      `json:"start_date,omitempty"`
	DueDate         *time.Time      `json:"due_date,omitempty"`
	EstimateMinutes *int            `json:"estimate_minutes,omitempty"`
	ActualMinutes   *int            `json:"actual_minutes,omitempty"`
	Attributes      json.RawMessage `json:"attributes,omitempty"`
	Tags            []string        `json:"tags,omitempty"`
	CommentStats    *CommentStats   `json:"comment_stats,omitempty"`
	Version         int             `json:"version"` // optimistic concurrency
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
	ArchivedAt      *time.Time      `json:"archived_at,omitempty"`

	// Cancellation metadata (KOS-IMP-14). A cancelled task carries the
	// mandatory reason, the actor who cancelled it and the timestamp; the
	// state it came from supports an explicit restore.
	CancelledAt        *time.Time `json:"cancelled_at,omitempty"`
	CancelledBy        string     `json:"cancelled_by,omitempty"`
	CancelReason       string     `json:"cancel_reason,omitempty"`
	CancelledFromState string     `json:"cancelled_from_state,omitempty"`

	// Triage metadata (card #47). New cards start pending and are hidden from
	// boards until accepted or assigned; duplicate/declined cards leave the
	// inbox without becoming board work.
	TriageState       TriageState `json:"triage_state"`
	TriagedAt         *time.Time  `json:"triaged_at,omitempty"`
	TriagedBy         string      `json:"triaged_by,omitempty"`
	TriageNote        string      `json:"triage_note,omitempty"`
	DuplicateOfTaskID *string     `json:"duplicate_of_task_id,omitempty"`
	// MilestoneID groups the card into a release (card #165).
	MilestoneID *string `json:"milestone_id,omitempty"`

	// Resolution metadata (card #175). Terminal transitions can record why a
	// card closed and, for duplicates, which card it was folded into.
	Resolution string     `json:"resolution,omitempty"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`

	// Blocked is true when an unfinished blocker task still points at this
	// task (an incoming blocks edge or an outgoing depends_on edge). It is
	// computed by the repository and is not persisted on the task row.
	Blocked bool `json:"blocked,omitempty"`

	// AssigneesWithoutAccess are the assignees who cannot read the card because
	// the tenant limits reading to roles. Set on a single card, never stored.
	AssigneesWithoutAccess []string `json:"assignees_without_access,omitempty"`

	// Classification catalogs (card #166).
	ComponentIDs      []string `json:"component_ids,omitempty"`
	AffectsVersionIDs []string `json:"affects_version_ids,omitempty"`
	FixVersionIDs     []string `json:"fix_version_ids,omitempty"`
}

// Component is a configurable module with an owner.
type Component struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	WorkspaceID string    `json:"workspace_id"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	OwnerID     string    `json:"owner_id,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Version is a release train for affects/fix classification.
type Version struct {
	ID          string     `json:"id"`
	TenantID    string     `json:"tenant_id"`
	WorkspaceID string     `json:"workspace_id"`
	Name        string     `json:"name"`
	Released    bool       `json:"released"`
	ReleaseDate *time.Time `json:"release_date,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// Classification is the multi-select set attached to one card.
type Classification struct {
	ComponentIDs      []string `json:"component_ids"`
	AffectsVersionIDs []string `json:"affects_version_ids"`
	FixVersionIDs     []string `json:"fix_version_ids"`
}

// Engagement is one identity's relationship with a card plus the aggregate
// counts the card shows.
type Engagement struct {
	Watching   bool     `json:"watching"`
	Voted      bool     `json:"voted"`
	WatcherIDs []string `json:"watcher_ids"`
	VoteCount  int      `json:"vote_count"`
}

// Worklog is one time entry on a card.
type Worklog struct {
	ID        string    `json:"id"`
	TenantID  string    `json:"tenant_id"`
	TaskID    string    `json:"task_id"`
	AuthorID  string    `json:"author_id"`
	WorkDate  string    `json:"work_date"` // YYYY-MM-DD
	Minutes   int       `json:"minutes"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// WorklogDay is the per-day spent total.
type WorklogDay struct {
	Date    string `json:"date"`
	Minutes int    `json:"minutes"`
}

// WorklogSummary compares the card estimate with logged time.
type WorklogSummary struct {
	EstimateMinutes  int          `json:"estimate_minutes"`
	SpentMinutes     int          `json:"spent_minutes"`
	RemainingMinutes int          `json:"remaining_minutes"`
	ByDay            []WorklogDay `json:"by_day"`
}

// WorklogPage is one card's entries plus its totals.
type WorklogPage struct {
	Items   []Worklog      `json:"items"`
	Summary WorklogSummary `json:"summary"`
}

// WorklogFilter narrows entries by date range and author.
type WorklogFilter struct {
	From     *time.Time
	To       *time.Time
	AuthorID string
}

// WorklogBucket is one rollup group (board or parent card).
type WorklogBucket struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Minutes int    `json:"minutes"`
}

// WorklogRollup aggregates spent time for a board and its parent cards.
type WorklogRollup struct {
	TotalMinutes int             `json:"total_minutes"`
	ByBoard      []WorklogBucket `json:"by_board"`
	ByParent     []WorklogBucket `json:"by_parent"`
}

// IsCancelled reports whether the task carries cancellation metadata.
func (t *Task) IsCancelled() bool { return t.CancelledAt != nil }

// StateCount is how many cards sit in one workflow state. Active leaves out
// cancelled cards.
type StateCount struct {
	Total  int
	Active int
}

// TaskRelationship is a directed typed link between two tasks.
type TaskRelationship struct {
	ID         string    `json:"id"`
	TenantID   string    `json:"tenant_id"`
	FromTaskID string    `json:"from_task_id"`
	ToTaskID   string    `json:"to_task_id"`
	TypeKey    string    `json:"type_key"`
	CreatedBy  string    `json:"created_by"`
	CreatedAt  time.Time `json:"created_at"`
	// Hidden is set when the caller may not read the other card; its id is empty.
	Hidden bool `json:"hidden,omitempty"`
}

// Comment is a threaded discussion entry on a task (PRD 13.6). ParentID is
// empty for top-level comments, so pre-threading (flat) comments stay valid.
type Comment struct {
	ID             string     `json:"id"`
	TenantID       string     `json:"tenant_id"`
	TaskID         string     `json:"task_id"`
	ParentID       *string    `json:"parent_comment_id,omitempty"`
	AuthorID       string     `json:"author_id"`
	AuthorType     string     `json:"author_type"` // human | agent | system
	Body           string     `json:"body"`
	Internal       bool       `json:"internal"`
	Mentions       []string   `json:"mentions,omitempty"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	ResolvedBy     string     `json:"resolved_by,omitempty"`
	ResolutionNote string     `json:"resolution_note,omitempty"`
	Replies        []Comment  `json:"replies,omitempty"`
	ReplyCount     int        `json:"reply_count"`
	// Automation is set for a comment that an automation rule wrote.
	Automation *CommentAutomation `json:"automation,omitempty"`
	CreatedAt  time.Time          `json:"created_at"`
	UpdatedAt  time.Time          `json:"updated_at"`
}

// CommentAutomation names the rule that wrote a comment.
type CommentAutomation struct {
	RuleKey string `json:"rule_key"`
	// RuleName is what the rule was called then, or "Automation" for an old
	// comment of a deleted rule.
	RuleName string `json:"rule_name"`
	// Action is the original run and the index of the action. A card has one
	// comment for each.
	Action string `json:"-"`
}

// Resolved reports whether the comment thread entry was resolved.
func (c Comment) Resolved() bool { return c.ResolvedAt != nil }

// CommentStats summarizes the discussion on a task. Unresolved counts every
// comment (replies included) that has not been resolved.
type CommentStats struct {
	Total      int `json:"total"`
	Resolved   int `json:"resolved"`
	Unresolved int `json:"unresolved"`
	Replies    int `json:"replies"`
}

// Attachment references stored file content (PRD 29.5). StorageKey is an
// internal content-addressed key and is never serialized; Checksum is its
// sha256 hex digest and is safe to expose (it doubles as an ETag).
type Attachment struct {
	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	TaskID      string    `json:"task_id"`
	FileName    string    `json:"file_name"`
	ContentType string    `json:"content_type"`
	SizeBytes   int64     `json:"size_bytes"`
	StorageKey  string    `json:"-"`
	Checksum    string    `json:"checksum"`
	UploadedBy  string    `json:"uploaded_by"`
	CreatedAt   time.Time `json:"created_at"`
}

// ReviewStatus is the lifecycle of one reviewer's request on a task.
type ReviewStatus string

const (
	ReviewPending          ReviewStatus = "pending"
	ReviewApproved         ReviewStatus = "approved"
	ReviewChangesRequested ReviewStatus = "changes_requested"
	ReviewDismissed        ReviewStatus = "dismissed"
)

// ReviewVerdict is the outcome a reviewer records.
type ReviewVerdict string

const (
	VerdictApprove        ReviewVerdict = "approve"
	VerdictRequestChanges ReviewVerdict = "request_changes"
)

// Valid reports whether the verdict is one the workflow engine understands.
func (v ReviewVerdict) Valid() bool {
	return v == VerdictApprove || v == VerdictRequestChanges
}

// ReviewRequest asks one identity to review a task and stores their verdict.
// There is at most one row per (task, reviewer); a new review round reopens
// the row and the event stream keeps the history.
type ReviewRequest struct {
	ID           string        `json:"id"`
	TenantID     string        `json:"tenant_id"`
	TaskID       string        `json:"task_id"`
	RequestedBy  string        `json:"requested_by,omitempty"`
	ReviewerID   string        `json:"reviewer_id"`
	ReviewerType string        `json:"reviewer_type,omitempty"` // human | agent | service_account
	Status       ReviewStatus  `json:"status"`
	Verdict      ReviewVerdict `json:"verdict,omitempty"`
	Summary      string        `json:"summary,omitempty"`
	Note         string        `json:"note,omitempty"`
	RequestedAt  time.Time     `json:"requested_at"`
	DecidedAt    *time.Time    `json:"decided_at,omitempty"`
}

// ReviewSummary aggregates review state for a task payload and for workflow
// guards (approval_count_met reads Approved).
type ReviewSummary struct {
	Pending          int `json:"pending"`
	Approved         int `json:"approved"`
	ChangesRequested int `json:"changes_requested"`
	Dismissed        int `json:"dismissed"`
	Total            int `json:"total"`
}

// SummarizeReviews counts reviews by status.
func SummarizeReviews(reviews []ReviewRequest) ReviewSummary {
	sum := ReviewSummary{Total: len(reviews)}
	for _, r := range reviews {
		switch r.Status {
		case ReviewPending:
			sum.Pending++
		case ReviewApproved:
			sum.Approved++
		case ReviewChangesRequested:
			sum.ChangesRequested++
		case ReviewDismissed:
			sum.Dismissed++
		}
	}
	return sum
}

// ReviewQueueItem is a pending review with task context for the reviewer
// queue (one row per open request addressed to the identity).
type ReviewQueueItem struct {
	ReviewRequest
	TaskTitle    string   `json:"task_title"`
	TaskTypeKey  string   `json:"task_type_key"`
	TaskStateKey string   `json:"task_state_key"`
	TaskPriority Priority `json:"task_priority,omitempty"`
	BoardID      *string  `json:"board_id,omitempty"`
}

// IsImage reports whether the attachment is a supported screenshot type.
func (a Attachment) IsImage() bool {
	switch a.ContentType {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return true
	default:
		return false
	}
}

// SortField is the primary order of a task listing.
type SortField string

const (
	SortNumber    SortField = "number"
	SortCreatedAt SortField = "created_at"
	SortPriority  SortField = "priority"
	// SortVotes is offset-only: the keyset cursor cannot carry a computed
	// aggregate, so the HTTP layer rejects a cursor with this sort.
	SortVotes SortField = "votes"
)

func (f SortField) Valid() bool {
	switch f {
	case SortNumber, SortCreatedAt, SortPriority, SortVotes:
		return true
	}
	return false
}

// SortOrder is the direction applied to a SortField (and its id tiebreaker).
type SortOrder string

const (
	SortAscending  SortOrder = "asc"
	SortDescending SortOrder = "desc"
)

func (o SortOrder) Valid() bool { return o == SortAscending || o == SortDescending }

// ListSort is the requested task order. The zero value keeps the historical
// newest-number-first order.
type ListSort struct {
	Field SortField `json:"field,omitempty"`
	Order SortOrder `json:"order,omitempty"`
}

// Normalize fills in the defaults: number descending.
func (s ListSort) Normalize() ListSort {
	if s.Field == "" {
		s.Field = SortNumber
	}
	if s.Order == "" {
		s.Order = SortDescending
	}
	return s
}

// SortKey renders the task's value for the primary sort column. It is the
// payload of the keyset cursor, so it must round-trip through the SQL cast.
func (t Task) SortKey(sort ListSort) string {
	switch sort.Normalize().Field {
	case SortCreatedAt:
		return t.CreatedAt.UTC().Format(time.RFC3339Nano)
	case SortPriority:
		return strconv.Itoa(t.Priority.Rank())
	default:
		return strconv.FormatInt(t.Number, 10)
	}
}

// Filter is the query filter for task search/listing (PRD 11.6 subset).
type Filter struct {
	WorkspaceID string   `json:"workspace_id,omitempty"`
	BoardID     *string  `json:"board_id,omitempty"`
	NodeID      *string  `json:"node_id,omitempty"`
	NodeIDs     []string `json:"node_ids,omitempty"` // scope-restricted node set
	TypeKeys    []string `json:"type_keys,omitempty"`
	StateKeys   []string `json:"state_keys,omitempty"`
	Priorities  []string `json:"priorities,omitempty"`
	AssigneeIDs []string `json:"assignee_ids,omitempty"`
	Unassigned  bool     `json:"unassigned,omitempty"`
	CreatorID   string   `json:"creator_id,omitempty"`
	ParentID    *string  `json:"parent_id,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Search      string   `json:"search,omitempty"`
	// VotedBy keeps cards the identity voted on; MinVotes keeps cards with at
	// least that many votes. Both are web-set, not client-serialized.
	VotedBy   string     `json:"-"`
	MinVotes  int        `json:"-"`
	DueBefore *time.Time `json:"due_before,omitempty"`
	DueAfter  *time.Time `json:"due_after,omitempty"`

	// Negated predicates from the query language. They are kept separate so
	// `state = x AND state != y` stays a conjunction instead of collapsing
	// into one ANY list.
	ExcludeTypeKeys    []string   `json:"exclude_type_keys,omitempty"`
	ExcludeStateKeys   []string   `json:"exclude_state_keys,omitempty"`
	ExcludePriorities  []string   `json:"exclude_priorities,omitempty"`
	ExcludeAssigneeIDs []string   `json:"exclude_assignee_ids,omitempty"`
	ExcludeTags        []string   `json:"exclude_tags,omitempty"`
	CreatedBefore      *time.Time `json:"created_before,omitempty"`
	CreatedAfter       *time.Time `json:"created_after,omitempty"`
	UpdatedBefore      *time.Time `json:"updated_before,omitempty"`
	UpdatedAfter       *time.Time `json:"updated_after,omitempty"`
	// Readable limits the cards to what the caller may read. Services set it
	// from policy.Service.ReadScope; nil means no limit.
	Readable *policy.ReadScope `json:"-"`
	// LinkedTaskID matches cards related to this task in either direction.
	LinkedTaskID *string         `json:"linked_task_id,omitempty"`
	Attributes   json.RawMessage `json:"attributes,omitempty"` // JSON filter expr
	TriageStates []string        `json:"triage_states,omitempty"`
	// TriageDefaulted marks TriageStates as the implicit board default rather
	// than a caller's choice; ApplyBoardTriageDefault sets it.
	TriageDefaulted bool     `json:"-"`
	Resolutions     []string `json:"resolutions,omitempty"`
	DuplicateOf     *string  `json:"duplicate_of,omitempty"`

	// Filters of the board view and the task list (cards #338 and #365).
	// OrUnassigned widens AssigneeIDs to cards nobody is assigned to. CardText
	// matches the text a card shows (title, number, type, priority, state,
	// tags, assignee names), unlike Search, which reads descriptions.
	OrUnassigned bool   `json:"-"`
	CardText     string `json:"-"`
	// Find looks cards up for a picker: like CardText, with "#12" for one
	// number, but without a total and with a bounded cost.
	Find              string   `json:"-"`
	ComponentIDs      []string `json:"-"`
	AffectsVersionIDs []string `json:"-"`
	FixVersionIDs     []string `json:"-"`
	MilestoneIDs      []string `json:"-"`

	// Cancelled selects cards by cancellation metadata: true keeps only
	// cancelled cards, false excludes them. Nil means "no constraint".
	Cancelled *bool `json:"cancelled,omitempty"`
	// Blocked selects tasks with (true) or without (false) an unfinished
	// blocker. Nil means "no constraint".
	Blocked *bool `json:"blocked,omitempty"`
	// IncludeCancelledArchived keeps archived cards that carry cancellation
	// metadata in the result set. Board snapshots use it so cancelled cards
	// stay selectable by the board's cancelled filter instead of vanishing.
	IncludeCancelledArchived bool `json:"include_cancelled_archived,omitempty"`

	// ApproximateTotal permits the repository to report an estimated total
	// instead of running an exact COUNT(*) when the filter only scopes a
	// board or workspace. Narrowing filters always keep the exact count, so
	// this is a hint, not a guarantee. It is a query-planning concern and is
	// never serialized as part of the filter itself.
	ApproximateTotal bool `json:"-"`

	// Sort is the requested list order. It does not affect the WHERE clause,
	// only the ORDER BY and the keyset cursor.
	Sort ListSort `json:"-"`
}

// FieldConflict is the submitted value and the currently stored value of one
// field that differed when an update lost an optimistic-concurrency check.
type FieldConflict struct {
	Submitted any `json:"submitted"`
	Current   any `json:"current"`
}

// VersionEntry is one row of a task's version timeline, projected from the
// transactional domain events. Version is 0 when the event payload does not
// carry one (for example a comment event projected onto the task aggregate).
type VersionEntry struct {
	Version       int             `json:"version"`
	EventID       string          `json:"event_id"`
	EventType     string          `json:"event_type"`
	ActorID       string          `json:"actor_id,omitempty"`
	ActorType     string          `json:"actor_type,omitempty"`
	ChangedFields []string        `json:"changed_fields"`
	OccurredAt    time.Time       `json:"occurred_at"`
	Payload       json.RawMessage `json:"payload,omitempty"`
}

// UpdateInput is an optimistic-concurrency task update.
type UpdateInput struct {
	Title           *string         `json:"title,omitempty"`
	Description     *string         `json:"description,omitempty"`
	Priority        *Priority       `json:"priority,omitempty"`
	AssigneeIDs     *[]string       `json:"assignee_ids,omitempty"`
	DueDate         *time.Time      `json:"due_date,omitempty"`
	ClearDueDate    bool            `json:"clear_due_date,omitempty"`
	StartDate       *time.Time      `json:"start_date,omitempty"`
	ClearStartDate  bool            `json:"clear_start_date,omitempty"`
	EstimateMinutes *int            `json:"estimate_minutes,omitempty"`
	ActualMinutes   *int            `json:"actual_minutes,omitempty"`
	Attributes      json.RawMessage `json:"attributes,omitempty"`
	BoardID         *string         `json:"board_id,omitempty"`
	ParentID        *string         `json:"parent_id,omitempty"`
	Tags            *[]string       `json:"tags,omitempty"`
	ExpectedVersion int             `json:"expected_version"`
}

// Reaction is one identity's emoji on a task or one of its comments.
type Reaction struct {
	ID         string    `json:"id"`
	TenantID   string    `json:"tenant_id"`
	TaskID     string    `json:"task_id"`
	TargetType string    `json:"target_type"` // task | comment
	TargetID   string    `json:"target_id"`
	Emoji      string    `json:"emoji"`
	IdentityID string    `json:"identity_id"`
	CreatedAt  time.Time `json:"created_at"`
}

// Unified card timeline kinds.
const (
	TimelineState      = "state"
	TimelineAssignee   = "assignee"
	TimelineComment    = "comment"
	TimelineLink       = "link"
	TimelineAttachment = "attachment"
	TimelineReview     = "review"
	TimelineAutomation = "automation"
)

var TimelineKinds = []string{
	TimelineState, TimelineAssignee, TimelineComment, TimelineLink,
	TimelineAttachment, TimelineReview, TimelineAutomation,
}

// TimelineEntry is one normalized event from any card subsystem.
type TimelineEntry struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	At        time.Time       `json:"at"`
	ActorID   string          `json:"actor_id,omitempty"`
	ActorType string          `json:"actor_type,omitempty"`
	Title     string          `json:"title"`
	Detail    string          `json:"detail,omitempty"`
	Meta      json.RawMessage `json:"meta,omitempty"`
}

// TimelineFilter narrows a card timeline.
type TimelineFilter struct {
	Kinds []string   `json:"kinds,omitempty"`
	Since *time.Time `json:"since,omitempty"`
	Until *time.Time `json:"until,omitempty"`
}

// Package board implements the configurable board engine (PRD 11): board
// definitions, column projections of workflow states, WIP usage, and the
// board snapshot for the kanban UI.
package board

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dboard "github.com/kanbanos/platform/internal/domain/board"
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

// Repository abstracts board persistence.
type Repository interface {
	CreateDefinition(ctx context.Context, b *dboard.BoardDefinition) error
	GetDefinition(ctx context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error)
	GetDefinitionByKey(ctx context.Context, tenantID, workspaceID, key string) (*dboard.BoardDefinition, error)
	ListDefinitions(ctx context.Context, tenantID, workspaceID, query string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dboard.BoardDefinition, int64, error)
	UpdateDefinition(ctx context.Context, b *dboard.BoardDefinition) error
	// UpdateDefinitionIfVersion is UpdateDefinition that fails with a
	// concurrency conflict unless the stored version is expectedVersion; 0
	// saves over any version. Both raise the version and set it on b.
	UpdateDefinitionIfVersion(ctx context.Context, b *dboard.BoardDefinition, expectedVersion int) error
	ArchiveDefinition(ctx context.Context, tenantID, boardID string) error
	// NodeWorkspace returns the workspace of a hierarchy node, or NotFound.
	NodeWorkspace(ctx context.Context, tenantID, nodeID string) (string, error)

	CreateView(ctx context.Context, v *dboard.SavedView) error
	GetView(ctx context.Context, tenantID, viewID string) (*dboard.SavedView, error)
	// ListViews leaves out views of boards outside the scope.
	ListViews(ctx context.Context, tenantID, ownerID string, boardID *string, scope dpolicy.ReadScope) ([]dboard.SavedView, error)
	UpdateView(ctx context.Context, v *dboard.SavedView) error
	DeleteView(ctx context.Context, tenantID, viewID string) error

	// HasCards reports whether any card, archived ones included, is on the board.
	HasCards(ctx context.Context, tenantID, boardID string) (bool, error)
	// InTx runs fn in one transaction that the other methods join through ctx.
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// TaskSource supplies tasks for the board snapshot (implemented by the
// task engine via this narrow interface).
type TaskSource interface {
	// ListForBoard returns up to limit tasks, newest first, without the
	// public page limit.
	ListForBoard(ctx context.Context, tenantID string, f dtask.Filter, limit int) ([]dtask.Task, error)
	CountPerState(ctx context.Context, tenantID string, f dtask.Filter) (map[string]dtask.StateCount, error)
	CountHiddenPending(ctx context.Context, tenantID string, f dtask.Filter) (int64, error)
	StateEnteredAt(ctx context.Context, tenantID string, taskIDs []string) (map[string]time.Time, error)
	ListBoardDependencies(ctx context.Context, tenantID, boardID string, shown []string) ([]dtask.TaskRelationship, error)
}

// WorkflowSource resolves published workflows.
type WorkflowSource interface {
	GetPublished(ctx context.Context, tenantID, key string) (*dworkflow.Definition, error)
}

// Enforcer is the authorization boundary (implemented by the policy
// service). Board definitions are configuration: writes require the
// "configure" action, reads require "view".
type Enforcer = apppolicy.Reader

// Service implements board use cases.
type Service struct {
	repo      Repository
	tasks     TaskSource
	workflows WorkflowSource
	enforcer  Enforcer
}

func NewService(repo Repository, tasks TaskSource, workflows WorkflowSource, enforcer Enforcer) *Service {
	return &Service{repo: repo, tasks: tasks, workflows: workflows, enforcer: enforcer}
}

// require authorizes an action on a board resource. The workspace travels as
// a resource attribute; board definitions are tenant/workspace-scoped, so the
// policy engine resolves membership scope from the caller's memberships.
func (s *Service) require(ctx context.Context, action string, res dpolicy.Resource) error {
	dec := s.enforcer.Authorize(ctx, action, "board", res)
	if !dec.Allowed {
		return apperrors.Forbidden("forbidden: %s", dec.Reason)
	}
	return nil
}

func boardResource(tenantID, boardID, workspaceID string) dpolicy.Resource {
	return dpolicy.Resource{
		Type:       "board",
		ID:         boardID,
		TenantID:   tenantID,
		Attributes: map[string]any{"workspace_id": workspaceID},
		// Boards live in a workspace; they are not tenant administration.
		AnyMembership: true,
	}
}

// requireOwnerNode checks a node before it is made the owner of a board, which
// opens the board to the node's members: it must be in the board's workspace
// and the caller needs configure on it.
func (s *Service) requireOwnerNode(ctx context.Context, tenantID, workspaceID, nodeID string) error {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return err
	}
	nodeWorkspace, err := s.repo.NodeWorkspace(ctx, tenantID, nodeID)
	if apperrors.Is(err, apperrors.CodeNotFound) || err == nil && !scope.Node(nodeWorkspace, nodeID) {
		return apperrors.Validation("owner_node_id does not reference a node in this tenant")
	}
	if err != nil {
		return err
	}
	if nodeWorkspace != workspaceID {
		return apperrors.Validation("owner_node_id belongs to another workspace")
	}
	return apppolicy.Require(ctx, s.enforcer, dpolicy.ActionConfigure, dpolicy.Resource{
		Type: "hierarchy_node", ID: nodeID, TenantID: tenantID, NodeID: &nodeID,
		Attributes: map[string]any{"workspace_id": workspaceID},
	})
}

// CreateInput is the validated input for board creation.
type CreateInput struct {
	WorkspaceID  string                 `json:"workspace_id"`
	Key          string                 `json:"key"`
	Name         string                 `json:"name"`
	Description  string                 `json:"description"`
	Icon         string                 `json:"icon"`
	Color        string                 `json:"color"`
	TypeKey      string                 `json:"type_key"`
	WorkflowKey  string                 `json:"workflow_key"`
	TaskTypes    []string               `json:"task_types"`
	OwnerNodeID  *string                `json:"owner_node_id"`
	Columns      []dboard.Column        `json:"columns"`
	Swimlanes    *dboard.SwimlaneConfig `json:"swimlanes"`
	WIP          *dboard.WIPConfig      `json:"wip"`
	DefaultView  dboard.ViewType        `json:"default_view"`
	AllowedViews []dboard.ViewType      `json:"allowed_views"`
	CardFields   []string               `json:"card_fields"`
}

// Create validates and persists a board definition. Columns must reference
// states of the configured workflow; a column is a projection of states,
// never a state itself (PRD 11.4, anti-pattern 34.4).
func (s *Service) Create(ctx context.Context, in CreateInput) (*dboard.BoardDefinition, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := validate.RequiredString("workspace_id", in.WorkspaceID, 64); err != nil {
		return nil, err
	}
	if err := validate.StableKey("key", in.Key); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionConfigure, boardResource(idn.TenantID, "", in.WorkspaceID)); err != nil {
		return nil, err
	}
	if in.OwnerNodeID != nil {
		if err := s.requireOwnerNode(ctx, idn.TenantID, in.WorkspaceID, *in.OwnerNodeID); err != nil {
			return nil, err
		}
	}
	if in.WorkflowKey == "" {
		return nil, apperrors.Validation("workflow_key is required").OnField("workflow_key")
	}
	wf, err := s.workflows.GetPublished(ctx, idn.TenantID, in.WorkflowKey)
	if err != nil {
		return nil, apperrors.ConfigurationInvalid("workflow %q is not published", in.WorkflowKey).OnField("workflow_key")
	}
	if err := validateColumns(wf, in.Columns); err != nil {
		return nil, err
	}
	if in.DefaultView == "" {
		in.DefaultView = dboard.ViewKanban
	}
	if len(in.AllowedViews) == 0 {
		in.AllowedViews = defaultAllowedViews()
	}
	if err := validateViews(in.DefaultView, in.AllowedViews); err != nil {
		return nil, err
	}
	// Surface the duplicate-key rule as a validation error before the
	// database unique constraint turns it into an opaque conflict.
	if _, err := s.repo.GetDefinitionByKey(ctx, idn.TenantID, in.WorkspaceID, in.Key); err == nil {
		return nil, apperrors.Conflict("board key %q already exists in this workspace", in.Key).OnField("key")
	} else if !apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, err
	}
	now := clock.Now()
	b := &dboard.BoardDefinition{
		ID:           id.NewID(),
		TenantID:     idn.TenantID,
		WorkspaceID:  in.WorkspaceID,
		Key:          in.Key,
		Name:         in.Name,
		Description:  in.Description,
		Icon:         in.Icon,
		Color:        in.Color,
		TypeKey:      orDefaultStr(in.TypeKey, "kanban"),
		WorkflowKey:  in.WorkflowKey,
		TaskTypes:    in.TaskTypes,
		OwnerNodeID:  in.OwnerNodeID,
		Columns:      in.Columns,
		Swimlanes:    orSwimlanes(in.Swimlanes),
		WIP:          orWIP(in.WIP),
		DefaultView:  in.DefaultView,
		AllowedViews: in.AllowedViews,
		CardFields:   in.CardFields,
		Version:      1,
		CreatedBy:    idn.ID,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err := s.repo.CreateDefinition(ctx, b); err != nil {
		return nil, err
	}
	return b, nil
}

func validateColumns(wf *dworkflow.Definition, columns []dboard.Column) error {
	states := map[string]bool{}
	for _, st := range wf.Document.States {
		states[st.Key] = true
	}
	columnKeys := map[string]bool{}
	covered := map[string]bool{}
	for i, c := range columns {
		path := fmt.Sprintf("columns[%d]", i)
		if err := validate.StableKey(path+".key", c.Key); err != nil {
			return err
		}
		if columnKeys[c.Key] {
			return apperrors.Validation("column key %q is duplicated", c.Key).OnField(path + ".key")
		}
		columnKeys[c.Key] = true
		if len(c.StateKeys) == 0 {
			return apperrors.Validation("column %q must reference at least one workflow state", c.Key).OnField(path + ".state_keys")
		}
		for _, sk := range c.StateKeys {
			if !states[sk] {
				return apperrors.ConfigurationInvalid("column %q references unknown workflow state %q", c.Key, sk).OnField(path + ".state_keys")
			}
			if covered[sk] {
				return apperrors.ConfigurationInvalid("workflow state %q is mapped to more than one column", sk).OnField(path + ".state_keys")
			}
			covered[sk] = true
		}
	}
	return nil
}

// validateViews checks the view configuration: every view must be a known
// view type and the default view must be one of the allowed views.
func validateViews(defaultView dboard.ViewType, allowed []dboard.ViewType) error {
	allowedSet := map[dboard.ViewType]bool{}
	for i, v := range allowed {
		if !v.Known() {
			return apperrors.Validation("allowed_views[%d] is not a supported view type (got %q)", i, v).OnField("allowed_views")
		}
		allowedSet[v] = true
	}
	if !defaultView.Known() {
		return apperrors.Validation("default_view is not a supported view type (got %q)", defaultView).OnField("default_view")
	}
	if !allowedSet[defaultView] {
		return apperrors.Validation("default_view %q must be included in allowed_views", defaultView).OnField("default_view")
	}
	return nil
}

// defaultAllowedViews are the views of a board that names none.
func defaultAllowedViews() []dboard.ViewType {
	return []dboard.ViewType{dboard.ViewKanban, dboard.ViewTable, dboard.ViewList}
}

// Get returns a board definition.
func (s *Service) Get(ctx context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if !scope.All { // hidden before forbidden
		if _, err := s.board(ctx, tenantID, boardID); err != nil {
			return nil, err
		}
	}
	if err := s.require(ctx, dpolicy.ActionView, boardResource(tenantID, boardID, "")); err != nil {
		return nil, err
	}
	return s.repo.GetDefinition(ctx, tenantID, boardID)
}

// board loads a board that the caller names. One outside the caller's read
// scope is not found, exactly like one that does not exist, whatever the caller
// wants to do with it. Everything on a readable board is readable too.
func (s *Service) board(ctx context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	b, err := s.repo.GetDefinition(ctx, tenantID, boardID)
	if err != nil {
		return nil, err
	}
	if !scope.Board(b.WorkspaceID, b.ID) {
		return nil, apperrors.NotFound("board definition not found")
	}
	return b, nil
}

// RequireContentAccess authorizes reading what is on a board: its tasks,
// comments and history. On top of the check Get makes, which any membership in
// its workspace can pass, the caller's scope must cover this board or its owner
// node, as it must for a task on the board.
func (s *Service) RequireContentAccess(ctx context.Context, tenantID, boardID string) error {
	b, err := s.Get(ctx, tenantID, boardID)
	if err != nil {
		return err
	}
	res := boardResource(tenantID, b.ID, b.WorkspaceID)
	res.BoardID, res.NodeID = &b.ID, b.OwnerNodeID
	return s.require(ctx, dpolicy.ActionView, res)
}

// List returns the boards whose name contains query; an empty query or
// workspace does not restrict.
func (s *Service) List(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dboard.BoardDefinition], error) {
	if err := s.require(ctx, dpolicy.ActionView, boardResource(tenantID, "", workspaceID)); err != nil {
		return pagination.Page[dboard.BoardDefinition]{}, err
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return pagination.Page[dboard.BoardDefinition]{}, err
	}
	items, total, err := s.repo.ListDefinitions(ctx, tenantID, workspaceID, query, scope, page.Normalize())
	if err != nil {
		return pagination.Page[dboard.BoardDefinition]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// UpdateInput changes a board. A field that is left out (or null) keeps its
// value and one sent empty is cleared; the same goes for each option inside
// swimlanes and wip. Columns are replaced as a whole.
type UpdateInput struct {
	Name         *string           `json:"name"`
	Description  *string           `json:"description"`
	Icon         *string           `json:"icon"`
	Color        *string           `json:"color"`
	WorkflowKey  *string           `json:"workflow_key"`
	TaskTypes    []string          `json:"task_types"`
	Columns      []dboard.Column   `json:"columns"`
	Swimlanes    json.RawMessage   `json:"swimlanes"`
	WIP          json.RawMessage   `json:"wip"`
	DefaultView  *dboard.ViewType  `json:"default_view"`
	AllowedViews []dboard.ViewType `json:"allowed_views"`
	CardFields   []string          `json:"card_fields"`
	// ExpectedVersion is the version the update is based on; 0 (or not sent)
	// updates any version.
	ExpectedVersion int `json:"expected_version"`
}

// applyTo returns b with the sent fields changed.
func (in UpdateInput) applyTo(b dboard.BoardDefinition) (*dboard.BoardDefinition, error) {
	for _, f := range []struct{ sent, field *string }{
		{in.Name, &b.Name}, {in.Description, &b.Description}, {in.Icon, &b.Icon}, {in.Color, &b.Color},
		{in.WorkflowKey, &b.WorkflowKey},
	} {
		if f.sent != nil {
			*f.field = *f.sent
		}
	}
	if in.TaskTypes != nil {
		b.TaskTypes = in.TaskTypes
	}
	if in.Columns != nil {
		b.Columns = in.Columns
	}
	if in.CardFields != nil {
		b.CardFields = in.CardFields
	}
	if in.DefaultView != nil && *in.DefaultView != b.DefaultView {
		b.DefaultView = in.DefaultView.Canonical()
	}
	if in.AllowedViews != nil {
		b.AllowedViews = in.AllowedViews
	}
	if len(in.Swimlanes) > 0 {
		if err := json.Unmarshal(in.Swimlanes, &b.Swimlanes); err != nil {
			return nil, apperrors.Validation("swimlanes is invalid: %v", err)
		}
	}
	if len(in.WIP) > 0 {
		if b.WIP.BoardLevel != nil { // Unmarshal would write through the shared pointer
			level := *b.WIP.BoardLevel
			b.WIP.BoardLevel = &level
		}
		if err := json.Unmarshal(in.WIP, &b.WIP); err != nil {
			return nil, apperrors.Validation("wip is invalid: %v", err)
		}
	}
	return &b, nil
}

// Update modifies a board definition. Only what changes is validated, and an
// update that changes nothing is not written, so the version stays.
func (s *Service) Update(ctx context.Context, tenantID, boardID string, in UpdateInput) (*dboard.BoardDefinition, error) {
	current, err := s.board(ctx, tenantID, boardID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionConfigure, boardResource(tenantID, current.ID, current.WorkspaceID)); err != nil {
		return nil, err
	}
	b, err := in.applyTo(*current)
	if err != nil {
		return nil, err
	}
	diff := boardDiff(b, current)
	if in.ExpectedVersion != 0 && current.Version != in.ExpectedVersion {
		return nil, apperrors.VersionConflict("board", in.ExpectedVersion, current.Version, current.UpdatedAt, diff)
	}
	if len(diff) == 0 {
		return current, nil
	}
	if err := s.validateUpdate(ctx, b, current, diff); err != nil {
		return nil, err
	}
	b.UpdatedAt = clock.Now()
	err = s.repo.UpdateDefinitionIfVersion(ctx, b, in.ExpectedVersion)
	if apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		// Another save came between the read and the write.
		if current, err = s.repo.GetDefinition(ctx, tenantID, boardID); err != nil {
			return nil, err
		}
		if b, err = in.applyTo(*current); err == nil {
			err = apperrors.VersionConflict("board", in.ExpectedVersion, current.Version, current.UpdatedAt, boardDiff(b, current))
		}
	}
	if err != nil {
		return nil, err
	}
	return b, nil
}

func (s *Service) validateUpdate(ctx context.Context, b, current *dboard.BoardDefinition, diff apperrors.FieldDiff) error {
	changed := func(field string) bool { _, ok := diff[field]; return ok }
	if changed("name") {
		if err := validate.RequiredString("name", b.Name, 120); err != nil {
			return err
		}
	}
	if changed("workflow_key") {
		used, err := s.repo.HasCards(ctx, current.TenantID, current.ID)
		if err != nil {
			return err
		}
		if used {
			return apperrors.Conflict("the board has cards, which keep workflow %q, so its workflow cannot change", current.WorkflowKey).OnField("workflow_key")
		}
	}
	if changed("workflow_key") || changed("columns") {
		wf, err := s.workflows.GetPublished(ctx, current.TenantID, b.WorkflowKey)
		if err != nil {
			return apperrors.ConfigurationInvalid("workflow %q is not published", b.WorkflowKey).OnField("workflow_key")
		}
		if err := validateColumns(wf, b.Columns); err != nil {
			return err
		}
	}
	if changed("default_view") || changed("allowed_views") {
		if len(b.AllowedViews) == 0 {
			b.AllowedViews = defaultAllowedViews()
		}
		return validateViews(b.DefaultView, b.AllowedViews)
	}
	return nil
}

// boardDiff compares the fields that Update can change.
func boardDiff(submitted, current *dboard.BoardDefinition) apperrors.FieldDiff {
	diff := apperrors.FieldDiff{}
	diff.Add("name", submitted.Name, current.Name)
	diff.Add("description", submitted.Description, current.Description)
	diff.Add("icon", submitted.Icon, current.Icon)
	diff.Add("color", submitted.Color, current.Color)
	diff.Add("workflow_key", submitted.WorkflowKey, current.WorkflowKey)
	diff.Add("task_types", submitted.TaskTypes, current.TaskTypes)
	diff.Add("columns", submitted.Columns, current.Columns)
	diff.Add("swimlanes", submitted.Swimlanes, current.Swimlanes)
	diff.Add("wip", submitted.WIP, current.WIP)
	diff.Add("default_view", submitted.DefaultView, current.DefaultView)
	diff.Add("allowed_views", submitted.AllowedViews, current.AllowedViews)
	diff.Add("card_fields", submitted.CardFields, current.CardFields)
	return diff
}

func (s *Service) Archive(ctx context.Context, tenantID, boardID string) error {
	b, err := s.board(ctx, tenantID, boardID)
	if err != nil {
		return err
	}
	if err := s.require(ctx, dpolicy.ActionArchive, boardResource(tenantID, b.ID, b.WorkspaceID)); err != nil {
		return err
	}
	return s.repo.ArchiveDefinition(ctx, tenantID, boardID)
}

// Snapshot card limits. They are independent of pagination.MaxLimit, which
// caps public list pages: a board needs all its cards at once.
const (
	DefaultSnapshotLimit = 1000
	MaxSnapshotLimit     = 2000
)

// SnapshotOptions configures the board snapshot query.
type SnapshotOptions struct {
	BoardID    string  `json:"board_id"`
	Limit      int     `json:"limit"`
	SwimlaneBy *string `json:"swimlane_by"`
	// IncludeCancelled keeps cancelled cards in the snapshot even when the
	// cancellation archived them, so the board filter can select them.
	IncludeCancelled bool `json:"include_cancelled"`
	// Filter narrows the cards; nil returns the whole board. Its board,
	// workspace and cancelled-archived scope is set by Snapshot.
	Filter *dtask.Filter `json:"-"`
}

// Snapshot builds the kanban payload: columns with their card projections
// and WIP usage (PRD 11.4, 11.7). A board with more cards than the limit keeps
// its newest ones and is marked truncated; its counts still cover every card.
//
// With a filter, cards, card counts and the total describe the matching cards,
// searched among all cards of the board. WIP usage still covers the whole
// board, because a limit applies to all work in a column. The parts that do not
// depend on the filter (edges and pending triage) are left out.
func (s *Service) Snapshot(ctx context.Context, tenantID string, opts SnapshotOptions) (*dboard.BoardSnapshot, error) {
	b, err := s.board(ctx, tenantID, opts.BoardID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionView, boardResource(tenantID, b.ID, b.WorkspaceID)); err != nil {
		return nil, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultSnapshotLimit
	}
	limit = min(limit, MaxSnapshotLimit)
	scope := dtask.Filter{
		BoardID: &b.ID, WorkspaceID: b.WorkspaceID,
		IncludeCancelledArchived: opts.IncludeCancelled,
	}
	scope.ApplyBoardTriageDefault()
	filter := scope
	hiddenPending := int64(0)
	if opts.Filter != nil {
		filter = *opts.Filter
		filter.BoardID, filter.WorkspaceID = scope.BoardID, scope.WorkspaceID
		filter.IncludeCancelledArchived = scope.IncludeCancelledArchived
		filter.ApplyBoardTriageDefault()
	} else if hiddenPending, err = s.tasks.CountHiddenPending(ctx, tenantID, scope); err != nil {
		return nil, err
	}
	// One card beyond the limit tells whether any were left out, so only a
	// truncated board pays for counting the rest.
	tasks, err := s.tasks.ListForBoard(ctx, tenantID, filter, limit+1)
	if err != nil {
		return nil, err
	}
	truncated := len(tasks) > limit
	counts := map[string]dtask.StateCount{}
	if truncated {
		tasks = tasks[:limit]
		if counts, err = s.tasks.CountPerState(ctx, tenantID, filter); err != nil {
			return nil, err
		}
	} else {
		for _, t := range tasks {
			c := counts[t.StateKey]
			c.Total++
			if t.CancelledAt == nil {
				c.Active++
			}
			counts[t.StateKey] = c
		}
	}
	wipCounts := counts
	if opts.Filter != nil {
		if wipCounts, err = s.tasks.CountPerState(ctx, tenantID, scope); err != nil {
			return nil, err
		}
	}
	enteredAt := map[string]time.Time{}
	ids := make([]string, len(tasks))
	for i, task := range tasks {
		ids[i] = task.ID
	}
	if len(tasks) > 0 {
		enteredAt, err = s.tasks.StateEnteredAt(ctx, tenantID, ids)
		if err != nil {
			return nil, err
		}
	}

	snapshot := &dboard.BoardSnapshot{Definition: *b, Columns: []dboard.ColumnWithCards{},
		Limit: limit, Truncated: truncated, HiddenPendingTriage: hiddenPending}
	for _, c := range counts {
		snapshot.Total += c.Total
	}
	byState := map[string][]dboard.Card{}
	for _, t := range tasks {
		var since *time.Time
		if at, ok := enteredAt[t.ID]; ok {
			since = &at
		}
		card := taskToCard(t, since)
		byState[t.StateKey] = append(byState[t.StateKey], card)
	}
	used := map[string]bool{}
	for _, col := range b.Columns {
		cards := []dboard.Card{}
		cardCount, wipUsage := 0, 0
		for _, sk := range col.StateKeys {
			cards = append(cards, byState[sk]...)
			cardCount += counts[sk].Total
			// Cancelled cards stay visible but do not consume WIP capacity:
			// they are no longer active work.
			wipUsage += wipCounts[sk].Active
			used[sk] = true
		}
		cwc := dboard.ColumnWithCards{
			Column:    col,
			Cards:     cards,
			CardCount: cardCount,
			WIPUsage:  wipUsage,
			WIPLimit:  col.WIPLimit,
		}
		if col.WIPLimit != nil && wipUsage > *col.WIPLimit {
			cwc.OverLimit = true
		}
		snapshot.Columns = append(snapshot.Columns, cwc)
	}
	if opts.Filter != nil {
		return snapshot, nil
	}
	// Edges to cards that were left out lead nowhere, and reading them costs
	// more than all the rest on a board far beyond the limit.
	var shown []string
	if truncated {
		shown = ids
	}
	rels, err := s.tasks.ListBoardDependencies(ctx, tenantID, b.ID, shown)
	if err != nil {
		return nil, err
	}
	for _, rel := range rels {
		link := dboard.TaskDependency{FromTaskID: rel.FromTaskID, ToTaskID: rel.ToTaskID, TypeKey: rel.TypeKey}
		if rel.TypeKey == dtask.RelBlocks || rel.TypeKey == dtask.RelDependsOn {
			snapshot.Dependencies = append(snapshot.Dependencies, link)
		} else {
			snapshot.Links = append(snapshot.Links, link)
		}
	}
	return snapshot, nil
}

func taskToCard(t dtask.Task, stateEnteredAt *time.Time) dboard.Card {
	agentID := ""
	for _, a := range t.AssigneeIDs {
		agentID = a // presentation picks the first assignee; UI resolves identities
		break
	}
	fields := map[string]any{}
	if len(t.Attributes) > 0 {
		_ = json.Unmarshal(t.Attributes, &fields)
	}
	return dboard.Card{
		ID:             t.ID,
		Number:         t.Number,
		Title:          t.Title,
		TypeKey:        t.TypeKey,
		StateKey:       t.StateKey,
		Priority:       string(t.Priority),
		AssigneeIDs:    t.AssigneeIDs,
		AgentID:        agentID,
		Tags:           t.Tags,
		DueDate:        t.DueDate,
		Fields:         mustJSONFields(fields),
		Version:        t.Version,
		StateEnteredAt: stateEnteredAt,
		CancelledAt:    t.CancelledAt,
		CancelReason:   t.CancelReason,
		Blocked:        t.Blocked,
		MilestoneID:    t.MilestoneID,
		ComponentIDs:   t.ComponentIDs,
		FixVersionIDs:  t.FixVersionIDs,
	}
}

func mustJSONFields(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

// Saved views.

type SaveViewInput struct {
	BoardID    *string         `json:"board_id"`
	Name       string          `json:"name"`
	ViewType   dboard.ViewType `json:"view_type"`
	Config     json.RawMessage `json:"config"`
	Sharing    string          `json:"sharing"`
	SharedWith []string        `json:"shared_with"`
}

func (s *Service) SaveView(ctx context.Context, tenantID, ownerID string, in SaveViewInput) (*dboard.SavedView, error) {
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	switch in.Sharing {
	case "", "private", "users", "team", "workspace", "tenant":
	default:
		return nil, apperrors.Validation("sharing must be private|users|team|workspace|tenant")
	}
	viewType, err := savedViewType(in.ViewType)
	if err != nil {
		return nil, err
	}
	if err := validateViewConfig(in.Config); err != nil {
		return nil, err
	}
	if in.BoardID != nil && *in.BoardID != "" {
		scope, err := s.enforcer.ReadScope(ctx, tenantID)
		if err != nil {
			return nil, err
		}
		if !scope.All {
			if _, err := s.board(ctx, tenantID, *in.BoardID); apperrors.Is(err, apperrors.CodeNotFound) {
				return nil, apperrors.Validation("board_id does not reference a board in this tenant")
			} else if err != nil {
				return nil, err
			}
		}
	}
	v := &dboard.SavedView{
		ID:         id.NewID(),
		TenantID:   tenantID,
		BoardID:    in.BoardID,
		OwnerID:    ownerID,
		Name:       in.Name,
		ViewType:   viewType,
		Config:     in.Config,
		Sharing:    orDefaultStr(in.Sharing, "private"),
		SharedWith: in.SharedWith,
		CreatedAt:  clock.Now(),
		UpdatedAt:  clock.Now(),
	}
	if err := s.repo.CreateView(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

func (s *Service) ListViews(ctx context.Context, tenantID, ownerID string, boardID *string) ([]dboard.SavedView, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListViews(ctx, tenantID, ownerID, boardID, scope)
}

// view loads a view that the caller names. A view of a hidden board is hidden.
func (s *Service) view(ctx context.Context, tenantID, viewID string) (*dboard.SavedView, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	v, err := s.repo.GetView(ctx, tenantID, viewID)
	if err != nil || scope.All || v.BoardID == nil {
		return v, err
	}
	if _, err := s.board(ctx, tenantID, *v.BoardID); apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, apperrors.NotFound("saved view not found")
	} else if err != nil {
		return nil, err
	}
	return v, nil
}

func savedViewType(v dboard.ViewType) (dboard.ViewType, error) {
	if v = v.Canonical(); !v.Known() {
		return "", apperrors.Validation("view_type must be kanban, table, list or calendar (got %q)", v)
	}
	return v, nil
}

func validateViewConfig(config json.RawMessage) error {
	var object map[string]any
	if len(config) > 0 && (json.Unmarshal(config, &object) != nil || object == nil) {
		return apperrors.Validation("config must be a JSON object")
	}
	return nil
}

// UpdateViewInput is a partial update: omitted fields keep their stored value.
type UpdateViewInput struct {
	Name       string          `json:"name"`
	ViewType   dboard.ViewType `json:"view_type"`
	Config     json.RawMessage `json:"config"`
	Sharing    string          `json:"sharing"`
	SharedWith []string        `json:"shared_with"`
}

func (s *Service) UpdateView(ctx context.Context, tenantID, ownerID, viewID string, in UpdateViewInput) (*dboard.SavedView, error) {
	v, err := s.view(ctx, tenantID, viewID)
	if err != nil {
		return nil, err
	}
	// Views are owner-scoped: shared views stay read-only for everyone else.
	if v.OwnerID != ownerID {
		return nil, apperrors.NotFound("saved view not found")
	}
	if in.Name != "" {
		if err := validate.RequiredString("name", in.Name, 120); err != nil {
			return nil, err
		}
		v.Name = in.Name
	}
	if in.ViewType != "" {
		if v.ViewType, err = savedViewType(in.ViewType); err != nil {
			return nil, err
		}
	}
	if in.Config != nil {
		if err := validateViewConfig(in.Config); err != nil {
			return nil, err
		}
		v.Config = in.Config
	}
	if in.Sharing != "" {
		switch in.Sharing {
		case "private", "users", "team", "workspace", "tenant":
		default:
			return nil, apperrors.Validation("sharing must be private|users|team|workspace|tenant")
		}
		v.Sharing = in.Sharing
	}
	if in.SharedWith != nil {
		v.SharedWith = in.SharedWith
	}
	v.UpdatedAt = clock.Now()
	if err := s.repo.UpdateView(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

func (s *Service) DeleteView(ctx context.Context, tenantID, ownerID, viewID string) error {
	v, err := s.view(ctx, tenantID, viewID)
	if err != nil {
		return err
	}
	if v.OwnerID != ownerID {
		return apperrors.NotFound("saved view not found")
	}
	return s.repo.DeleteView(ctx, tenantID, viewID)
}

func orDefaultStr(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func orSwimlanes(s *dboard.SwimlaneConfig) dboard.SwimlaneConfig {
	if s == nil {
		return dboard.SwimlaneConfig{Mode: "none"}
	}
	return *s
}

func orWIP(w *dboard.WIPConfig) dboard.WIPConfig {
	if w == nil {
		return dboard.WIPConfig{Behavior: "warn"}
	}
	if w.Behavior == "" {
		w.Behavior = "warn"
	}
	return *w
}

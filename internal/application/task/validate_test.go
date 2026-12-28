package task_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// ---- fakes ----

type fakeTaskRepo struct {
	reactions       []dtask.Reaction
	timeline        []dtask.TimelineEntry
	timelineTot     int64
	engagement      dtask.Engagement
	worklogs        []dtask.Worklog
	created         []*dtask.Task
	reviews         []dtask.ReviewRequest
	comments        []dtask.Comment
	attachments     []dtask.Attachment
	relationships   []dtask.TaskRelationship
	relationshipErr error
	// Milestones (card #165).
	milestones             []*dtask.Milestone
	closedMilestoneTaskIDs []string
	components             []dtask.Component
	versions               []dtask.Version
	templates              []dtask.CardTemplate
	// Board workspace lookup for card-template validation.
	boardWorkspaces map[string]string
	nodeWorkspaces  map[string]string
}

func (f *fakeTaskRepo) Engagement(context.Context, string, string, string) (dtask.Engagement, error) {
	return f.engagement, nil
}
func (f *fakeTaskRepo) Watch(context.Context, string, string, string) error {
	f.engagement.Watching = true
	return nil
}
func (f *fakeTaskRepo) Unwatch(context.Context, string, string, string) error {
	f.engagement.Watching = false
	return nil
}
func (f *fakeTaskRepo) Vote(context.Context, string, string, string) error {
	f.engagement.Voted = true
	f.engagement.VoteCount++
	return nil
}
func (f *fakeTaskRepo) Unvote(context.Context, string, string, string) error {
	f.engagement.Voted = false
	if f.engagement.VoteCount > 0 {
		f.engagement.VoteCount--
	}
	return nil
}
func (f *fakeTaskRepo) ListWorklogs(_ context.Context, _, taskID string, _ dtask.WorklogFilter) ([]dtask.Worklog, error) {
	out := []dtask.Worklog{}
	for _, entry := range f.worklogs {
		if entry.TaskID == taskID {
			out = append(out, entry)
		}
	}
	return out, nil
}
func (f *fakeTaskRepo) GetWorklog(_ context.Context, _, _, worklogID string) (*dtask.Worklog, error) {
	for i := range f.worklogs {
		if f.worklogs[i].ID == worklogID {
			cp := f.worklogs[i]
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("worklog not found")
}
func (f *fakeTaskRepo) CreateWorklog(_ context.Context, entry *dtask.Worklog) error {
	f.worklogs = append(f.worklogs, *entry)
	return nil
}
func (f *fakeTaskRepo) UpdateWorklog(_ context.Context, entry *dtask.Worklog) error {
	for i := range f.worklogs {
		if f.worklogs[i].ID == entry.ID {
			f.worklogs[i] = *entry
			return nil
		}
	}
	return apperrors.NotFound("worklog not found")
}
func (f *fakeTaskRepo) DeleteWorklog(_ context.Context, _, _, worklogID string) error {
	for i := range f.worklogs {
		if f.worklogs[i].ID == worklogID {
			f.worklogs = append(f.worklogs[:i], f.worklogs[i+1:]...)
			return nil
		}
	}
	return apperrors.NotFound("worklog not found")
}
func (f *fakeTaskRepo) WorklogRollup(context.Context, string, string, string, *time.Time, *time.Time) (dtask.WorklogRollup, error) {
	return dtask.WorklogRollup{}, nil
}

func (f *fakeTaskRepo) ListComponents(context.Context, string, string) ([]dtask.Component, error) {
	return f.components, nil
}
func (f *fakeTaskRepo) GetComponent(_ context.Context, _, componentID string) (*dtask.Component, error) {
	for i := range f.components {
		if f.components[i].ID == componentID {
			cp := f.components[i]
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("component not found")
}
func (f *fakeTaskRepo) CreateComponent(_ context.Context, component *dtask.Component) error {
	f.components = append(f.components, *component)
	return nil
}
func (f *fakeTaskRepo) UpdateComponent(_ context.Context, component *dtask.Component) error {
	for i := range f.components {
		if f.components[i].ID == component.ID {
			f.components[i] = *component
			return nil
		}
	}
	return apperrors.NotFound("component not found")
}
func (f *fakeTaskRepo) DeleteComponent(_ context.Context, _, componentID string) error {
	for i := range f.components {
		if f.components[i].ID == componentID {
			f.components = append(f.components[:i], f.components[i+1:]...)
			return nil
		}
	}
	return apperrors.NotFound("component not found")
}
func (f *fakeTaskRepo) ListReleaseVersions(context.Context, string, string) ([]dtask.Version, error) {
	return f.versions, nil
}
func (f *fakeTaskRepo) GetReleaseVersion(_ context.Context, _, versionID string) (*dtask.Version, error) {
	for i := range f.versions {
		if f.versions[i].ID == versionID {
			cp := f.versions[i]
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("version not found")
}
func (f *fakeTaskRepo) CreateReleaseVersion(_ context.Context, version *dtask.Version) error {
	f.versions = append(f.versions, *version)
	return nil
}
func (f *fakeTaskRepo) UpdateReleaseVersion(_ context.Context, version *dtask.Version) error {
	for i := range f.versions {
		if f.versions[i].ID == version.ID {
			f.versions[i] = *version
			return nil
		}
	}
	return apperrors.NotFound("version not found")
}
func (f *fakeTaskRepo) DeleteReleaseVersion(_ context.Context, _, versionID string) error {
	for i := range f.versions {
		if f.versions[i].ID == versionID {
			f.versions = append(f.versions[:i], f.versions[i+1:]...)
			return nil
		}
	}
	return apperrors.NotFound("version not found")
}
func (f *fakeTaskRepo) SetClassification(_ context.Context, _, taskID string, c dtask.Classification) error {
	for i := range f.created {
		if f.created[i].ID == taskID {
			f.created[i].ComponentIDs = c.ComponentIDs
			f.created[i].AffectsVersionIDs = c.AffectsVersionIDs
			f.created[i].FixVersionIDs = c.FixVersionIDs
			return nil
		}
	}
	return apperrors.NotFound("task not found")
}

func (f *fakeTaskRepo) Create(_ context.Context, t *dtask.Task) error {
	cp := *t
	f.created = append(f.created, &cp)
	return nil
}
func (f *fakeTaskRepo) Get(_ context.Context, _, id string) (*dtask.Task, error) {
	for _, t := range f.created {
		if t.ID == id {
			cp := *t
			return &cp, nil
		}
	}
	if len(f.created) == 0 {
		return nil, apperrors.NotFound("no task stored")
	}
	cp := *f.created[0]
	return &cp, nil
}
func (f *fakeTaskRepo) Update(_ context.Context, t *dtask.Task, _ int) error { return nil }
func (f *fakeTaskRepo) BoardWorkspace(_ context.Context, _, boardID string) (string, error) {
	if workspaceID, ok := f.boardWorkspaces[boardID]; ok {
		return workspaceID, nil
	}
	return "", apperrors.NotFound("board %q", boardID)
}
func (f *fakeTaskRepo) NodeWorkspace(_ context.Context, _, nodeID string) (string, error) {
	if workspaceID, ok := f.nodeWorkspaces[nodeID]; ok {
		return workspaceID, nil
	}
	return "", apperrors.NotFound("node %q", nodeID)
}
func (f *fakeTaskRepo) Archive(context.Context, string, string, time.Time) error { return nil }
func (f *fakeTaskRepo) Restore(context.Context, string, string) error            { return nil }
func (f *fakeTaskRepo) List(context.Context, string, dtask.Filter, pagination.PageRequest) ([]dtask.Task, int64, error) {
	return []dtask.Task{}, 0, nil
}
func (f *fakeTaskRepo) ListCursor(context.Context, string, dtask.Filter, pagination.NumberCursorRequest) (pagination.CursorPage[dtask.Task], int64, error) {
	return pagination.CursorPage[dtask.Task]{}, 0, nil
}
func (f *fakeTaskRepo) Count(context.Context, string, dtask.Filter) (int64, error) {
	return 0, nil
}
func (f *fakeTaskRepo) CountByStates(context.Context, string, string, []string) (int, error) {
	return 0, nil
}
func (f *fakeTaskRepo) StateEnteredAt(context.Context, string, []string) (map[string]time.Time, error) {
	return map[string]time.Time{}, nil
}
func (f *fakeTaskRepo) SubtaskStates(context.Context, string, string) (map[string]int, error) {
	return map[string]int{}, nil
}
func (f *fakeTaskRepo) CreateRelationship(_ context.Context, r *dtask.TaskRelationship) error {
	if f.relationshipErr != nil {
		return f.relationshipErr
	}
	f.relationships = append(f.relationships, *r)
	return nil
}
func (f *fakeTaskRepo) CreateTemplate(_ context.Context, t *dtask.CardTemplate) error {
	f.templates = append(f.templates, *t)
	return nil
}
func (f *fakeTaskRepo) GetTemplate(_ context.Context, tenantID, templateID string) (*dtask.CardTemplate, error) {
	for i := range f.templates {
		if f.templates[i].TenantID == tenantID && f.templates[i].ID == templateID {
			cp := f.templates[i]
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("card template not found")
}
func (f *fakeTaskRepo) ListTemplates(context.Context, string, string, dpolicy.ReadScope) ([]dtask.CardTemplate, error) {
	return f.templates, nil
}
func (f *fakeTaskRepo) UpdateTemplate(_ context.Context, t *dtask.CardTemplate) error {
	for i := range f.templates {
		if f.templates[i].ID == t.ID {
			f.templates[i] = *t
			return nil
		}
	}
	return apperrors.NotFound("card template not found")
}
func (f *fakeTaskRepo) DeleteTemplate(_ context.Context, _, templateID string) error {
	for i := range f.templates {
		if f.templates[i].ID == templateID {
			f.templates = append(f.templates[:i], f.templates[i+1:]...)
			return nil
		}
	}
	return apperrors.NotFound("card template not found")
}
func (f *fakeTaskRepo) ListRelationships(context.Context, string, string) ([]dtask.TaskRelationship, error) {
	return []dtask.TaskRelationship{}, nil
}
func (f *fakeTaskRepo) GetRelationship(context.Context, string, string) (*dtask.TaskRelationship, error) {
	return nil, apperrors.NotFound("task relationship not found")
}
func (f *fakeTaskRepo) LockTaskTree(context.Context, string) error               { return nil }
func (f *fakeTaskRepo) DeleteRelationship(context.Context, string, string) error { return nil }
func (f *fakeTaskRepo) ListForBoard(context.Context, string, dtask.Filter, int) ([]dtask.Task, error) {
	return nil, nil
}
func (f *fakeTaskRepo) CountPerState(context.Context, string, dtask.Filter) (map[string]dtask.StateCount, error) {
	return nil, nil
}
func (f *fakeTaskRepo) ListBoardDependencies(context.Context, string, string, []string) ([]dtask.TaskRelationship, error) {
	return []dtask.TaskRelationship{}, nil
}
func (f *fakeTaskRepo) AddComment(_ context.Context, c *dtask.Comment) error {
	f.comments = append(f.comments, *c)
	return nil
}
func (f *fakeTaskRepo) GetComment(_ context.Context, _, _, commentID string) (*dtask.Comment, error) {
	for i := range f.comments {
		if f.comments[i].ID == commentID {
			cp := f.comments[i]
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("comment not found")
}
func (f *fakeTaskRepo) ListComments(context.Context, string, string) ([]dtask.Comment, error) {
	out := make([]dtask.Comment, len(f.comments))
	copy(out, f.comments)
	return out, nil
}
func (f *fakeTaskRepo) ListCommentPage(_ context.Context, _, _ string, req pagination.CursorRequest) (pagination.CursorPage[dtask.Comment], error) {
	req = req.Normalize()
	start := 0
	if req.Cursor != nil {
		for i, c := range f.comments {
			if c.ID == req.Cursor.ID {
				start = i + 1
				break
			}
		}
	}
	end := start + req.Limit
	if end > len(f.comments) {
		end = len(f.comments)
	}
	out := make([]dtask.Comment, end-start)
	copy(out, f.comments[start:end])
	var next *pagination.Cursor
	if end < len(f.comments) && end > start {
		last := f.comments[end-1]
		next = &pagination.Cursor{At: last.CreatedAt, ID: last.ID}
	}
	return pagination.NewCursorPage(out, end < len(f.comments), next, req.Limit), nil
}
func (f *fakeTaskRepo) UpdateCommentResolution(_ context.Context, c *dtask.Comment) error {
	for i := range f.comments {
		if f.comments[i].ID == c.ID {
			f.comments[i] = *c
			return nil
		}
	}
	return apperrors.NotFound("comment not found")
}
func (f *fakeTaskRepo) CountComments(context.Context, string, string) (dtask.CommentStats, error) {
	var s dtask.CommentStats
	for _, c := range f.comments {
		s.Total++
		if c.ResolvedAt != nil {
			s.Resolved++
		} else {
			s.Unresolved++
		}
		if c.ParentID != nil {
			s.Replies++
		}
	}
	return s, nil
}
func (f *fakeTaskRepo) AddAttachment(_ context.Context, a *dtask.Attachment) error {
	f.attachments = append(f.attachments, *a)
	return nil
}
func (f *fakeTaskRepo) GetAttachment(_ context.Context, tenantID, attachmentID string) (*dtask.Attachment, error) {
	for i := range f.attachments {
		if f.attachments[i].ID == attachmentID && f.attachments[i].TenantID == tenantID {
			cp := f.attachments[i]
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("attachment not found")
}
func (f *fakeTaskRepo) ListAttachments(_ context.Context, tenantID, taskID string) ([]dtask.Attachment, error) {
	out := []dtask.Attachment{}
	for _, a := range f.attachments {
		if a.TenantID == tenantID && a.TaskID == taskID {
			out = append(out, a)
		}
	}
	return out, nil
}
func (f *fakeTaskRepo) DeleteAttachment(_ context.Context, tenantID, attachmentID string) (string, error) {
	for i := range f.attachments {
		if f.attachments[i].ID == attachmentID && f.attachments[i].TenantID == tenantID {
			key := f.attachments[i].StorageKey
			f.attachments = append(f.attachments[:i], f.attachments[i+1:]...)
			return key, nil
		}
	}
	return "", apperrors.NotFound("attachment not found")
}
func (f *fakeTaskRepo) LockStorageKey(context.Context, string) error { return nil }
func (f *fakeTaskRepo) StorageKeyReferenced(_ context.Context, storageKey string) (bool, error) {
	for _, a := range f.attachments {
		if a.StorageKey == storageKey {
			return true, nil
		}
	}
	return false, nil
}
func (f *fakeTaskRepo) StorageUsage(_ context.Context, tenantID string) (int64, int, error) {
	var bytes int64
	count := 0
	for _, a := range f.attachments {
		if a.TenantID == tenantID {
			bytes += a.SizeBytes
			count++
		}
	}
	return bytes, count, nil
}
func (f *fakeTaskRepo) TaskAttachmentCount(_ context.Context, tenantID, taskID string) (int, error) {
	count := 0
	for _, a := range f.attachments {
		if a.TenantID == tenantID && a.TaskID == taskID {
			count++
		}
	}
	return count, nil
}
func (f *fakeTaskRepo) ClaimAtomic(_ context.Context, _, _ string, _ []string, _ int) (*dtask.Task, error) {
	return nil, apperrors.ConcurrencyConflict("not used in this test")
}

type recordedTransition struct {
	from, to, key, note string
}

type fakeWorkflows struct {
	def      *dworkflow.Definition
	recorded []recordedTransition
}

func (f *fakeWorkflows) GetPublished(_ context.Context, _, _ string) (*dworkflow.Definition, error) {
	if f.def == nil {
		return nil, apperrors.NotFound("workflow not published")
	}
	return f.def, nil
}
func (f *fakeWorkflows) ValidateTransition(def *dworkflow.Definition, state, key string, gc dworkflow.GuardContext) (*dworkflow.Transition, error) {
	return appworkflow.ValidateTransition(def, state, key, gc)
}
func (f *fakeWorkflows) RecordTransition(_ context.Context, _, _ string, _ *dworkflow.Definition, from, to, key, _, _, note string) error {
	f.recorded = append(f.recorded, recordedTransition{from: from, to: to, key: key, note: note})
	return nil
}
func (f *fakeWorkflows) CreateInstance(context.Context, string, *dworkflow.Definition, string) error {
	return nil
}
func (f *fakeWorkflows) ListHistory(context.Context, string, string) ([]dworkflow.History, error) {
	return nil, nil
}

type fakeTaskTypes struct {
	types map[string]*dtask.TaskType
}

func (f *fakeTaskTypes) Get(_ context.Context, _, key string) (*dtask.TaskType, error) {
	tt, ok := f.types[key]
	if !ok {
		return nil, apperrors.NotFound("task type %q not found", key)
	}
	return tt, nil
}

type allowEnforcer struct{ seen []string }

func (a *allowEnforcer) Authorize(_ context.Context, action, _ string, _ dpolicy.Resource) dpolicy.Decision {
	a.seen = append(a.seen, action)
	return dpolicy.Decision{Allowed: true, Reason: "test allow-all"}
}

type fakeEvents struct{ published []devent.Event }

func (f *fakeEvents) Publish(_ context.Context, evt devent.Event) error {
	f.published = append(f.published, evt)
	return nil
}

type passthroughTx struct{ ran int }

func (p *passthroughTx) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	p.ran++
	return fn(ctx)
}

// ---- fixture ----

var taskAttributeSchema = []dentity.AttributeDefinition{
	{Key: "summary", Label: "Summary", Type: dentity.TypeText, Required: true},
	{Key: "story_points", Label: "Story Points", Type: dentity.TypeInteger},
	{Key: "priority_level", Label: "Priority", Type: dentity.TypeSingleSel,
		Options: []dentity.SelectOption{{Value: "high", Label: "High"}, {Value: "low", Label: "Low"}}},
	{Key: "reviewers", Label: "Reviewers", Type: dentity.TypeUserRef},
	{Key: "flagged", Label: "Flagged", Type: dentity.TypeBoolean},
}

func workflowDefinition() *dworkflow.Definition {
	return &dworkflow.Definition{
		ID: "cfg-1", TenantID: "t1", Key: "software_dev", Version: 3,
		Document: dworkflow.DefinitionDocument{
			Name:         "Software Development",
			InitialState: "backlog",
			States: []dworkflow.State{
				{Key: "backlog", Label: "Backlog", Category: dworkflow.CategoryOpen, IsInitial: true},
				{Key: "done", Label: "Done", Category: dworkflow.CategoryDone, IsTerminal: true},
			},
			Transitions: []dworkflow.Transition{
				{Key: "finish", FromKey: "backlog", ToKey: "done"},
			},
		},
	}
}

type taskFixture struct {
	repo     *fakeTaskRepo
	enforcer *allowEnforcer
	events   *fakeEvents
	tx       *passthroughTx
	types    *fakeTaskTypes
	wf       *fakeWorkflows
	blobs    *fakeBlobs
	svc      *apptask.Service
}

func newTaskFixture(opts ...apptask.Option) *taskFixture {
	repo := &fakeTaskRepo{}
	enforcer := &allowEnforcer{}
	events := &fakeEvents{}
	tx := &passthroughTx{}
	blobs := &fakeBlobs{objects: map[string][]byte{}}
	types := &fakeTaskTypes{types: map[string]*dtask.TaskType{
		"task": {
			Key: "task", Name: "Task", WorkflowKey: "software_dev", Active: true,
			AttributeSchema: taskAttributeSchema,
		},
		"inactive": {Key: "inactive", Name: "Inactive", WorkflowKey: "software_dev", Active: false},
		"leaf":     {Key: "leaf", Name: "Leaf", WorkflowKey: "software_dev", Active: true},
	}}
	wf := &fakeWorkflows{def: workflowDefinition()}
	svc := apptask.NewService(repo, wf, types, enforcer, events, tx, nil,
		append([]apptask.Option{apptask.WithBlobStore(blobs), apptask.WithAttachmentStore(repo)}, opts...)...)
	return &taskFixture{repo: repo, enforcer: enforcer, events: events, tx: tx, types: types, wf: wf, blobs: blobs, svc: svc}
}

func identityCtx() context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "u1", TenantID: "t1", Type: appctx.ActorHuman,
	})
}

func createInput(attrs json.RawMessage) apptask.CreateInput {
	return apptask.CreateInput{
		WorkspaceID: "w1",
		TypeKey:     "task",
		Title:       "Fix the login bug",
		Description: "Login fails on expired sessions",
		Priority:    dtask.PriorityHigh,
		Attributes:  attrs,
	}
}

// ---- tests ----
// validateAttributes is unexported; it is covered through the exported
// Service.Create flow driven by fakes, exactly as the transport layer calls it.

func TestTaskCreateHappyPath(t *testing.T) {
	f := newTaskFixture()
	ctx := identityCtx()

	created, err := f.svc.Create(ctx, createInput(json.RawMessage(`{
                "summary": "expires too early",
                "story_points": 3,
                "priority_level": "high",
                "reviewers": ["u2"],
                "flagged": true
        }`)))
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	if created.ID == "" {
		t.Fatalf("task ID must be assigned")
	}
	if created.StateKey != "backlog" {
		t.Errorf("task must start in the workflow initial state, got %q", created.StateKey)
	}
	if created.WorkflowKey != "software_dev" || created.WorkflowVersion != 3 {
		t.Errorf("workflow reference mismatch: %s@v%d", created.WorkflowKey, created.WorkflowVersion)
	}
	if created.Version != 1 {
		t.Errorf("new task version = %d, want 1", created.Version)
	}
	if created.CreatorID != "u1" || created.ReporterID != "u1" {
		t.Errorf("creator/reporter should default to the caller, got %q/%q", created.CreatorID, created.ReporterID)
	}
	if created.TenantID != "t1" || created.WorkspaceID != "w1" {
		t.Errorf("tenant/workspace not propagated: %+v", created)
	}
	if created.Tags == nil || created.AssigneeIDs == nil {
		t.Errorf("nil slices should be normalized to empty slices: %v %v", created.Tags, created.AssigneeIDs)
	}

	if len(f.repo.created) != 1 {
		t.Fatalf("expected the task to be persisted once, got %d", len(f.repo.created))
	}
	if f.tx.ran != 1 {
		t.Errorf("creation must run inside a transaction, got %d", f.tx.ran)
	}
	if len(f.events.published) != 1 || f.events.published[0].Type != devent.TypeTaskCreated {
		t.Fatalf("expected one task.created event, got %+v", f.events.published)
	}
	if f.events.published[0].AggregateID != created.ID {
		t.Errorf("event aggregate id should be the task id")
	}
	if len(f.enforcer.seen) == 0 || f.enforcer.seen[0] != dpolicy.ActionCreate {
		t.Errorf("creation must authorize the create action, saw %v", f.enforcer.seen)
	}
}

func TestTaskCreateRequiresIdentity(t *testing.T) {
	f := newTaskFixture()
	_, err := f.svc.Create(context.Background(), createInput(json.RawMessage(`{"summary":"x"}`)))
	if !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("expected unauthorized without identity, got %v", err)
	}
}

func TestTaskCreateBasicValidation(t *testing.T) {
	ctx := identityCtx()

	cases := []struct {
		name    string
		setup   func(f *taskFixture)
		mutate  func(in apptask.CreateInput) apptask.CreateInput
		code    apperrors.Code
		message string
	}{
		{
			"blank title",
			nil,
			func(in apptask.CreateInput) apptask.CreateInput { in.Title = "   "; return in },
			apperrors.CodeValidation, "title is required",
		},
		{
			"invalid priority",
			nil,
			func(in apptask.CreateInput) apptask.CreateInput { in.Priority = "urgent!!"; return in },
			apperrors.CodeValidation, "invalid priority",
		},
		{
			"unknown type",
			nil,
			func(in apptask.CreateInput) apptask.CreateInput { in.TypeKey = "ghost"; return in },
			apperrors.CodeNotFound, "not found",
		},
		{
			"inactive type",
			nil,
			func(in apptask.CreateInput) apptask.CreateInput { in.TypeKey = "inactive"; return in },
			apperrors.CodeConfigurationInvalid, "not active",
		},
		{
			"nesting not allowed",
			nil,
			func(in apptask.CreateInput) apptask.CreateInput {
				in.TypeKey = "leaf"
				parent := "p1"
				in.ParentID = &parent
				return in
			},
			apperrors.CodeConfigurationInvalid, "does not allow nesting",
		},
		{
			"unpublished workflow",
			func(f *taskFixture) {
				f.svc = apptask.NewService(f.repo, &fakeWorkflows{}, f2TypesWith("task"), f.enforcer, f.events, f.tx, nil)
			},
			nil,
			apperrors.CodeConfigurationInvalid, "unpublished workflow",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newTaskFixture()
			if tc.setup != nil {
				tc.setup(f)
			}
			in := createInput(json.RawMessage(`{"summary":"x"}`))
			if tc.mutate != nil {
				in = tc.mutate(in)
			}
			_, err := f.svc.Create(ctx, in)
			if !apperrors.Is(err, tc.code) {
				t.Fatalf("expected %s error, got %v", tc.code, err)
			}
			if !strings.Contains(err.Error(), tc.message) {
				t.Errorf("error %q should contain %q", err.Error(), tc.message)
			}
			if len(f.repo.created) != 0 {
				t.Errorf("rejected creation must not persist any task")
			}
		})
	}
}

func f2TypesWith(key string) apptask.TaskTypeReader {
	return &fakeTaskTypes{types: map[string]*dtask.TaskType{
		key: {Key: key, Name: "No WF", WorkflowKey: "missing_flow", Active: true,
			AttributeSchema: taskAttributeSchema},
	}}
}

func TestTaskCreateAttributeSchemaViolations(t *testing.T) {
	f := newTaskFixture()
	ctx := identityCtx()

	cases := []struct {
		name       string
		attributes string
		message    string
	}{
		{
			"unknown attribute key",
			`{"summary":"ok","mystery_field":1}`,
			"attributes.mystery_field is not defined in the type schema",
		},
		{
			"missing required attribute",
			`{"story_points":2}`,
			"attributes.summary is required",
		},
		{
			"required attribute present but empty",
			`{"summary":""}`,
			"attributes.summary is required",
		},
		{
			"wrong type for integer",
			`{"summary":"ok","story_points":"three"}`,
			"attributes.story_points does not match declared type integer",
		},
		{
			"wrong type for boolean",
			`{"summary":"ok","flagged":"yes"}`,
			"attributes.flagged does not match declared type boolean",
		},
		{
			"wrong type for multi reference",
			`{"summary":"ok","reviewers":"u2"}`,
			"attributes.reviewers does not match declared type",
		},
		{
			"select option not allowed",
			`{"summary":"ok","priority_level":"urgent"}`,
			"attributes.priority_level value \"urgent\" is not one of the allowed options",
		},
		{
			"select value must be a string",
			`{"summary":"ok","priority_level":3}`,
			"attributes.priority_level must be a string",
		},
		{
			"attributes not an object",
			`[1,2]`,
			"attributes must be a JSON object",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := f.svc.Create(ctx, createInput(json.RawMessage(tc.attributes)))
			if !apperrors.Is(err, apperrors.CodeValidation) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if !strings.Contains(err.Error(), tc.message) {
				t.Errorf("error %q should contain %q", err.Error(), tc.message)
			}
			if len(f.repo.created) != 0 {
				t.Fatalf("invalid attributes must not persist any task")
			}
		})
	}
}

func TestTaskCreateAcceptsValidSchemaCombinations(t *testing.T) {
	f := newTaskFixture()
	ctx := identityCtx()

	// Numeric attributes decode as float64 from JSON; select values must be
	// strings present in the declared options.
	created, err := f.svc.Create(ctx, createInput(json.RawMessage(
		`{"summary":"ok","story_points":5,"priority_level":"low"}`)))
	if err != nil {
		t.Fatalf("valid attributes rejected: %v", err)
	}
	var attrs map[string]any
	if err := json.Unmarshal(created.Attributes, &attrs); err != nil {
		t.Fatalf("stored attributes must be JSON: %v", err)
	}
	if attrs["story_points"] != float64(5) {
		t.Errorf("story_points not stored verbatim: %v", attrs["story_points"])
	}
}

func TestTaskCreateAuthorizationDenial(t *testing.T) {
	repo := &fakeTaskRepo{}
	deny := &denyEnforcer{}
	events := &fakeEvents{}
	tx := &passthroughTx{}
	svc := apptask.NewService(repo, &fakeWorkflows{def: workflowDefinition()},
		&fakeTaskTypes{types: map[string]*dtask.TaskType{
			"task": {Key: "task", Name: "Task", WorkflowKey: "software_dev", Active: true},
		}}, deny, events, tx, nil)

	_, err := svc.Create(identityCtx(), createInput(json.RawMessage(`{"summary":"x"}`)))
	if !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("expected forbidden error, got %v", err)
	}
	if len(repo.created) != 0 {
		t.Fatalf("denied creation must not persist")
	}
	if !strings.Contains(err.Error(), "test deny") {
		t.Errorf("denial should carry the explainable reason: %v", err)
	}
}

type denyEnforcer struct{}

func (d *denyEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: false, Reason: "test deny"}
}

func (f *fakeTaskRepo) ToggleReaction(_ context.Context, r *dtask.Reaction) (bool, error) {
	for i := range f.reactions {
		if f.reactions[i].TargetType == r.TargetType && f.reactions[i].TargetID == r.TargetID &&
			f.reactions[i].Emoji == r.Emoji && f.reactions[i].IdentityID == r.IdentityID {
			f.reactions = append(f.reactions[:i], f.reactions[i+1:]...)
			return false, nil
		}
	}
	f.reactions = append(f.reactions, *r)
	return true, nil
}

func (f *fakeTaskRepo) ListReactions(context.Context, string, string) ([]dtask.Reaction, error) {
	return f.reactions, nil
}

func (f *fakeTaskRepo) Timeline(context.Context, string, string, dtask.TimelineFilter, pagination.PageRequest) ([]dtask.TimelineEntry, int64, error) {
	return f.timeline, f.timelineTot, nil
}

func (*allowEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}

func (*denyEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}

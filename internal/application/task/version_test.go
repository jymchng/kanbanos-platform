package task_test

import (
	"context"
	"errors"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// ---- versioning fakes ----

const (
	taskA    = "aaaaaaaa-0000-4000-8000-000000000001"
	taskB    = "aaaaaaaa-0000-4000-8000-000000000002"
	taskC    = "aaaaaaaa-0000-4000-8000-000000000003"
	noTask   = "aaaaaaaa-0000-4000-8000-0000000000ff"
	seedVers = 3
)

// versionRepo stores several tasks and, like the SQL repository, only applies
// an update when the stored version matches.
type versionRepo struct {
	*fakeTaskRepo
	tasks map[string]dtask.Task
	rels  map[string]dtask.TaskRelationship
	locks int
}

func (r *versionRepo) Get(_ context.Context, tenantID, taskID string) (*dtask.Task, error) {
	t, ok := r.tasks[taskID]
	if !ok || t.TenantID != tenantID {
		return nil, apperrors.NotFound("task not found")
	}
	return &t, nil
}

func (r *versionRepo) Update(_ context.Context, t *dtask.Task, expected int) error {
	if r.tasks[t.ID].Version != expected {
		return apperrors.ConcurrencyConflict("stale version %d", expected)
	}
	r.tasks[t.ID] = *t
	return nil
}

func (r *versionRepo) ClaimAtomic(_ context.Context, _, taskID string, assignees []string, expected int) (*dtask.Task, error) {
	t := r.tasks[taskID]
	if t.Version != expected {
		return nil, apperrors.ConcurrencyConflict("stale version %d", expected)
	}
	t.AssigneeIDs = assignees
	t.Version++
	r.tasks[taskID] = t
	return &t, nil
}

func (r *versionRepo) LockTaskTree(context.Context, string) error {
	r.locks++
	return nil
}

func (r *versionRepo) CreateRelationship(_ context.Context, rel *dtask.TaskRelationship) error {
	r.rels[rel.ID] = *rel
	return nil
}

func (r *versionRepo) GetRelationship(_ context.Context, _, relID string) (*dtask.TaskRelationship, error) {
	rel, ok := r.rels[relID]
	if !ok {
		return nil, apperrors.NotFound("task relationship not found")
	}
	return &rel, nil
}

func (r *versionRepo) DeleteRelationship(_ context.Context, _, relID string) error {
	delete(r.rels, relID)
	return nil
}

func (r *versionRepo) ListRelationships(_ context.Context, tenantID, taskID string) ([]dtask.TaskRelationship, error) {
	out := []dtask.TaskRelationship{}
	for _, rel := range r.rels {
		if rel.TenantID == tenantID && (rel.FromTaskID == taskID || rel.ToTaskID == taskID) {
			out = append(out, rel)
		}
	}
	return out, nil
}

type inTxKey struct{}

// rollbackTx marks the context it hands out and undoes repository writes when
// fn fails, so a write made outside the transaction survives and is caught.
type rollbackTx struct {
	repo   *versionRepo
	before func()
	err    error
}

func (x *rollbackTx) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if x.before != nil {
		x.before()
	}
	tasks := make(map[string]dtask.Task, len(x.repo.tasks))
	for k, v := range x.repo.tasks {
		tasks[k] = v
	}
	rels := make(map[string]dtask.TaskRelationship, len(x.repo.rels))
	for k, v := range x.repo.rels {
		rels[k] = v
	}
	comments := append([]dtask.Comment(nil), x.repo.comments...)

	x.err = fn(context.WithValue(ctx, inTxKey{}, true))
	if x.err != nil {
		x.repo.tasks, x.repo.rels, x.repo.comments = tasks, rels, comments
	}
	return x.err
}

// txEvents fails the test for events published outside the transaction and
// fails publishing of the event type in failOn.
type txEvents struct {
	t         *testing.T
	failOn    string
	published []string
}

var errPublish = errors.New("outbox unavailable")

func (e *txEvents) Publish(ctx context.Context, evt devent.Event) error {
	if ctx.Value(inTxKey{}) == nil {
		e.t.Errorf("%s published outside the transaction", evt.Type)
	}
	if evt.Type == e.failOn {
		return errPublish
	}
	e.published = append(e.published, evt.Type)
	return nil
}

type versionFixture struct {
	repo   *versionRepo
	tx     *rollbackTx
	events *txEvents
	types  *fakeTaskTypes
	svc    *apptask.Service
}

// newVersionFixture stores tasks A, B and C, all without a parent.
func newVersionFixture(t *testing.T) *versionFixture {
	repo := &versionRepo{fakeTaskRepo: &fakeTaskRepo{}, tasks: map[string]dtask.Task{}, rels: map[string]dtask.TaskRelationship{}}
	for _, taskID := range []string{taskA, taskB, taskC} {
		repo.tasks[taskID] = dtask.Task{ID: taskID, TenantID: "t1", WorkspaceID: "w1", TypeKey: "task",
			Title: "Card", StateKey: "backlog", AssigneeIDs: []string{}, Version: seedVers}
	}
	f := &versionFixture{
		repo: repo, tx: &rollbackTx{repo: repo}, events: &txEvents{t: t},
		types: &fakeTaskTypes{types: map[string]*dtask.TaskType{
			"task": {Key: "task", WorkflowKey: "software_dev", Active: true, AllowChildren: true},
			"leaf": {Key: "leaf", WorkflowKey: "software_dev", Active: true},
		}},
	}
	f.svc = apptask.NewService(repo, &fakeWorkflows{def: workflowDefinition()}, f.types, &allowEnforcer{}, f.events, f.tx, nil)
	return f
}

func (f *versionFixture) setParent(taskID, parentID string) {
	t := f.repo.tasks[taskID]
	t.ParentID = &parentID
	f.repo.tasks[taskID] = t
}

func (f *versionFixture) setType(taskID, typeKey string) {
	t := f.repo.tasks[taskID]
	t.TypeKey = typeKey
	f.repo.tasks[taskID] = t
}

func (f *versionFixture) link(from, to string) (*dtask.TaskRelationship, error) {
	return f.svc.CreateRelationship(identityCtx(), "t1", apptask.CreateRelationshipInput{
		FromTaskID: from, ToTaskID: to, TypeKey: dtask.RelParentChild,
	})
}

func TestCreateRelationshipRejectsDependencyCycle(t *testing.T) {
	f := newVersionFixture(t)
	link := func(from, to, typeKey string) error {
		_, err := f.svc.CreateRelationship(identityCtx(), "t1", apptask.CreateRelationshipInput{
			FromTaskID: from, ToTaskID: to, TypeKey: typeKey,
		})
		return err
	}
	if err := link(taskA, taskB, dtask.RelBlocks); err != nil {
		t.Fatalf("A blocks B: %v", err)
	}
	if err := link(taskB, taskC, dtask.RelBlocks); err != nil {
		t.Fatalf("B blocks C: %v", err)
	}
	if err := link(taskC, taskA, dtask.RelBlocks); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("C blocks A = %v, want a validation cycle error", err)
	}

	// depends_on states the same edge from the other side: A depends on B is
	// B blocks A, so A -> B -> C -> A closes a cycle across both types.
	f = newVersionFixture(t)
	if err := link(taskA, taskB, dtask.RelDependsOn); err != nil {
		t.Fatalf("A depends on B: %v", err)
	}
	if err := link(taskB, taskC, dtask.RelDependsOn); err != nil {
		t.Fatalf("B depends on C: %v", err)
	}
	if err := link(taskC, taskA, dtask.RelDependsOn); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("C depends on A = %v, want a validation cycle error", err)
	}

	// Named links that represent lineage reject cycles too.
	f = newVersionFixture(t)
	if err := link(taskA, taskB, dtask.RelDuplicates); err != nil {
		t.Fatal(err)
	}
	if err := link(taskB, taskC, dtask.RelDuplicates); err != nil {
		t.Fatal(err)
	}
	if err := link(taskC, taskA, dtask.RelDuplicates); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("duplicates cycle = %v, want a validation error", err)
	}

	// relates_to is symmetric, so a triangle is allowed.
	f = newVersionFixture(t)
	for _, edge := range [][2]string{{taskA, taskB}, {taskB, taskC}, {taskC, taskA}} {
		if err := link(edge[0], edge[1], dtask.RelRelated); err != nil {
			t.Fatalf("relates_to %v: %v", edge, err)
		}
	}
}

func titleUpdate(title string, version int) dtask.UpdateInput {
	return dtask.UpdateInput{Title: &title, ExpectedVersion: version}
}

func parentUpdate(parentID string) dtask.UpdateInput {
	return dtask.UpdateInput{ParentID: &parentID, ExpectedVersion: seedVers}
}

// ---- versions ----

func TestUpdateRejectsReusedVersion(t *testing.T) {
	f := newVersionFixture(t)

	first, err := f.svc.Update(identityCtx(), "t1", taskA, titleUpdate("First", seedVers))
	if err != nil {
		t.Fatalf("first update: %v", err)
	}
	if first.Version != seedVers+1 || f.repo.tasks[taskA].Version != seedVers+1 {
		t.Errorf("version returned %d, stored %d, want %d", first.Version, f.repo.tasks[taskA].Version, seedVers+1)
	}
	if _, err := f.svc.Update(identityCtx(), "t1", taskA, titleUpdate("Second", seedVers)); !apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		t.Fatalf("second update with the same version: got %v, want a concurrency conflict", err)
	}
	if got := f.repo.tasks[taskA].Title; got != "First" {
		t.Errorf("title = %q, the stale update must not be written", got)
	}
	if _, err := f.svc.Update(identityCtx(), "t1", taskA, titleUpdate("Third", first.Version)); err != nil {
		t.Errorf("update with the returned version: %v", err)
	}
}

// Both writers read the same row; the other one commits just before ours.
func TestUpdateLosesRaceAfterRead(t *testing.T) {
	f := newVersionFixture(t)
	f.tx.before = func() {
		other := f.repo.tasks[taskA]
		other.Title, other.Version = "Other writer", other.Version+1
		f.repo.tasks[taskA] = other
	}
	if _, err := f.svc.Update(identityCtx(), "t1", taskA, titleUpdate("Mine", seedVers)); !apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		t.Fatalf("got %v, want a concurrency conflict", err)
	}
	if got := f.repo.tasks[taskA].Title; got != "Other writer" {
		t.Errorf("title = %q, the other write was lost", got)
	}
}

// A version ahead of the row that was read must not be accepted either: the
// merged fields would come from the older row.
func TestUpdateAndReleaseRejectVersionAheadOfRead(t *testing.T) {
	f := newVersionFixture(t)
	task := f.repo.tasks[taskA]
	task.AssigneeIDs = []string{"agent-1"}
	f.repo.tasks[taskA] = task

	if _, err := f.svc.Update(identityCtx(), "t1", taskA, titleUpdate("Mine", seedVers+1)); !apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		t.Errorf("update: got %v, want a concurrency conflict", err)
	}
	if _, err := f.svc.ReleaseForAgent(identityCtx(), "t1", taskA, "agent-1", seedVers+1); !apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		t.Errorf("release: got %v, want a concurrency conflict", err)
	}
}

func TestParentChildBumpsVersionAndConflicts(t *testing.T) {
	f := newVersionFixture(t)
	if _, err := f.link(taskA, taskB); err != nil {
		t.Fatalf("link: %v", err)
	}
	child := f.repo.tasks[taskA]
	if child.Version != seedVers+1 {
		t.Errorf("version = %d, want %d", child.Version, seedVers+1)
	}
	if child.ParentID == nil || *child.ParentID != taskB {
		t.Errorf("parent = %v, want %s", child.ParentID, taskB)
	}
	if f.repo.locks != 1 {
		t.Errorf("tree lock taken %d times, want 1", f.repo.locks)
	}

	// Two links that read the same version: the one that commits second loses.
	f = newVersionFixture(t)
	f.tx.before = func() {
		f.tx.before = nil
		if _, err := f.link(taskA, taskC); err != nil {
			t.Fatalf("competing link: %v", err)
		}
	}
	if _, err := f.link(taskA, taskB); !apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		t.Fatalf("got %v, want a concurrency conflict", err)
	}
	if p := f.repo.tasks[taskA].ParentID; p == nil || *p != taskC {
		t.Errorf("parent = %v, want the winner's %s", p, taskC)
	}
	if len(f.repo.rels) != 1 {
		t.Errorf("%d relationships stored, want only the winner's", len(f.repo.rels))
	}
}

// ---- transactional events ----

func TestPublishFailureFailsTheTransaction(t *testing.T) {
	assignees := []string{"u2"}
	comment := func(f *versionFixture) {
		f.repo.comments = []dtask.Comment{{ID: "c1", TenantID: "t1", TaskID: taskA, Body: "x"}}
	}
	cases := []struct {
		name, event string
		seed        func(f *versionFixture)
		call        func(f *versionFixture, ctx context.Context) error
	}{
		{"Update", devent.TypeTaskUpdated, nil, func(f *versionFixture, ctx context.Context) error {
			_, err := f.svc.Update(ctx, "t1", taskA, titleUpdate("New", seedVers))
			return err
		}},
		{"Update assignees", devent.TypeTaskAssigned, nil, func(f *versionFixture, ctx context.Context) error {
			_, err := f.svc.Update(ctx, "t1", taskA, dtask.UpdateInput{AssigneeIDs: &assignees, ExpectedVersion: seedVers})
			return err
		}},
		{"AddComment", devent.TypeCommentCreated, nil, func(f *versionFixture, ctx context.Context) error {
			_, err := f.svc.AddComment(ctx, "t1", taskA, apptask.CommentInput{Body: "hello"})
			return err
		}},
		{"ResolveComment", devent.TypeCommentResolved, comment, func(f *versionFixture, ctx context.Context) error {
			_, err := f.svc.ResolveComment(ctx, "t1", taskA, "c1", "done")
			return err
		}},
		{"UnresolveComment", devent.TypeCommentUnresolved, comment, func(f *versionFixture, ctx context.Context) error {
			_, err := f.svc.UnresolveComment(ctx, "t1", taskA, "c1")
			return err
		}},
		{"ClaimForAgent", devent.TypeTaskClaimed, nil, func(f *versionFixture, ctx context.Context) error {
			_, err := f.svc.ClaimForAgent(ctx, "t1", taskA, "agent-1", seedVers)
			return err
		}},
		{"CreateRelationship", devent.TypeTaskUpdated, nil, func(f *versionFixture, _ context.Context) error {
			_, err := f.link(taskA, taskB)
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newVersionFixture(t)
			if tc.seed != nil {
				tc.seed(f)
			}
			commentsBefore := len(f.repo.comments)
			f.events.failOn = tc.event
			if err := tc.call(f, identityCtx()); !errors.Is(err, errPublish) {
				t.Fatalf("call returned %v, want the publish error", err)
			}
			if !errors.Is(f.tx.err, errPublish) {
				t.Errorf("transaction returned %v, want the publish error", f.tx.err)
			}
			if got := f.repo.tasks[taskA]; got.Version != seedVers || got.ParentID != nil || len(got.AssigneeIDs) != 0 {
				t.Errorf("task write survived the rollback: %+v", got)
			}
			if len(f.repo.comments) != commentsBefore || len(f.repo.rels) != 0 {
				t.Errorf("comment or relationship write survived the rollback")
			}

			// The same call commits and publishes once the outbox works.
			f.events.failOn = ""
			if err := tc.call(f, identityCtx()); err != nil {
				t.Fatalf("call with a working outbox: %v", err)
			}
			if n := len(f.events.published); n == 0 || f.events.published[n-1] != tc.event {
				t.Errorf("published %v, want %s last", f.events.published, tc.event)
			}
		})
	}
}

// ---- parents ----

func TestUpdateClearsParent(t *testing.T) {
	// Clearing works whether or not the type allows nesting.
	for _, typeKey := range []string{"task", "leaf"} {
		f := newVersionFixture(t)
		f.setParent(taskA, taskB)
		f.setType(taskA, typeKey)
		updated, err := f.svc.Update(identityCtx(), "t1", taskA, parentUpdate(""))
		if err != nil {
			t.Fatalf("%s: %v", typeKey, err)
		}
		if updated.ParentID != nil || f.repo.tasks[taskA].ParentID != nil {
			t.Errorf("%s: parent = %v, want none", typeKey, updated.ParentID)
		}
	}
}

func TestUpdateSetsParent(t *testing.T) {
	f := newVersionFixture(t)
	f.setParent(taskB, taskC)
	updated, err := f.svc.Update(identityCtx(), "t1", taskA, parentUpdate(taskB))
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	if updated.ParentID == nil || *updated.ParentID != taskB {
		t.Errorf("parent = %v, want %s", updated.ParentID, taskB)
	}
}

func TestUpdateRejectsInvalidParent(t *testing.T) {
	cases := []struct {
		name, parent string
		seed         func(f *versionFixture)
		code         apperrors.Code
	}{
		{"missing", noTask, nil, apperrors.CodeValidation},
		{"malformed", "not-a-uuid", nil, apperrors.CodeValidation},
		{"other tenant", taskB, func(f *versionFixture) {
			b := f.repo.tasks[taskB]
			b.TenantID = "t2"
			f.repo.tasks[taskB] = b
		}, apperrors.CodeValidation},
		{"self", taskA, nil, apperrors.CodeValidation},
		{"child", taskB, func(f *versionFixture) { f.setParent(taskB, taskA) }, apperrors.CodeValidation},
		{"grandchild", taskC, func(f *versionFixture) {
			f.setParent(taskB, taskA)
			f.setParent(taskC, taskB)
		}, apperrors.CodeValidation},
		{"already cyclic chain", taskB, func(f *versionFixture) {
			f.setParent(taskB, taskC)
			f.setParent(taskC, taskB)
		}, apperrors.CodeValidation},
		{"type without nesting", taskB, func(f *versionFixture) { f.setType(taskA, "leaf") }, apperrors.CodeConfigurationInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newVersionFixture(t)
			if tc.seed != nil {
				tc.seed(f)
			}
			if _, err := f.svc.Update(identityCtx(), "t1", taskA, parentUpdate(tc.parent)); !apperrors.Is(err, tc.code) {
				t.Fatalf("got %v, want %s", err, tc.code)
			}
			if got := f.repo.tasks[taskA]; got.Version != seedVers || got.ParentID != nil {
				t.Errorf("rejected parent was written: %+v", got)
			}
		})
	}
}

func TestParentChildChecksParent(t *testing.T) {
	f := newVersionFixture(t)
	f.setParent(taskB, taskA)
	if _, err := f.link(taskA, taskB); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Errorf("cycle: got %v, want a validation error", err)
	}
	if _, err := f.link(taskA, taskA); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Errorf("self: got %v, want a validation error", err)
	}
	if _, err := f.link(taskA, noTask); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("missing: got %v, want not found", err)
	}
	f.setType(taskA, "leaf")
	if _, err := f.link(taskA, taskC); !apperrors.Is(err, apperrors.CodeConfigurationInvalid) {
		t.Errorf("nesting: got %v, want configuration invalid", err)
	}
	if len(f.repo.rels) != 0 || f.repo.tasks[taskA].Version != seedVers {
		t.Errorf("a rejected relationship was written")
	}
}

// ---- relationship delete ----

func TestDeleteRelationshipRequiresEdit(t *testing.T) {
	f := newVersionFixture(t)
	f.repo.rels["r1"] = dtask.TaskRelationship{ID: "r1", TenantID: "t1", FromTaskID: taskA, ToTaskID: taskB, TypeKey: dtask.RelBlocks}

	if err := f.svc.DeleteRelationship(context.Background(), "t1", "r1"); !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Errorf("no identity: got %v, want unauthorized", err)
	}
	denied := apptask.NewService(f.repo, &fakeWorkflows{}, f.types, &denyEnforcer{}, f.events, f.tx, nil)
	if err := denied.DeleteRelationship(identityCtx(), "t1", "r1"); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("denied: got %v, want forbidden", err)
	}
	if len(f.repo.rels) != 1 {
		t.Fatal("a refused delete removed the relationship")
	}
	if err := f.svc.DeleteRelationship(identityCtx(), "t1", "r1"); err != nil {
		t.Fatalf("allowed delete: %v", err)
	}
	if len(f.repo.rels) != 0 {
		t.Error("relationship still stored after delete")
	}
}

func TestNamedLinksRejectSelfLinks(t *testing.T) {
	for _, typeKey := range []string{
		dtask.RelParentChild, dtask.RelBlocks, dtask.RelDependsOn,
		dtask.RelRelated, dtask.RelDuplicates, dtask.RelClones, dtask.RelCausedBy,
	} {
		t.Run(typeKey, func(t *testing.T) {
			f := newVersionFixture(t)
			_, err := f.svc.CreateRelationship(identityCtx(), "t1", apptask.CreateRelationshipInput{
				FromTaskID: taskA, ToTaskID: taskA, TypeKey: typeKey,
			})
			if !apperrors.Is(err, apperrors.CodeValidation) {
				t.Fatalf("self %s = %v, want a validation error", typeKey, err)
			}
		})
	}
}

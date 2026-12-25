package agent_test

import (
	"context"
	"strings"
	"testing"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

type filedRepo struct {
	appagent.Repository
	cards      []dagent.FiledCard
	views      []appagent.FiledCardView
	listedFor  [][2]string
	lastPage   pagination.PageRequest
	listCalled bool
}

func (f *filedRepo) CreateFiledCard(_ context.Context, c *dagent.FiledCard) error {
	f.cards = append(f.cards, *c)
	return nil
}

func (f *filedRepo) ListFiledCards(_ context.Context, tenantID, agentID string, _ dpolicy.ReadScope, page pagination.PageRequest) ([]appagent.FiledCardView, int64, error) {
	f.listCalled = true
	f.listedFor = append(f.listedFor, [2]string{tenantID, agentID})
	f.lastPage = page
	return f.views, int64(len(f.views)), nil
}

type filedTasks struct {
	appagent.TaskClaimer
	task   *dtask.Task
	getErr error
	gotFor [][2]string
}

func (f *filedTasks) Get(_ context.Context, tenantID, taskID string) (*dtask.Task, error) {
	f.gotFor = append(f.gotFor, [2]string{tenantID, taskID})
	if f.getErr != nil {
		return nil, f.getErr
	}
	return f.task, nil
}

type filedFiler struct {
	created []apptask.CreateInput
	linked  [][3]string
	task    *dtask.Task
}

func (f *filedFiler) Create(_ context.Context, in apptask.CreateInput) (*dtask.Task, error) {
	f.created = append(f.created, in)
	return f.task, nil
}

func (f *filedFiler) LinkAsOrigin(_ context.Context, _, fromTaskID, originTaskID, typeKey string) (*dtask.TaskRelationship, error) {
	f.linked = append(f.linked, [3]string{fromTaskID, originTaskID, typeKey})
	return &dtask.TaskRelationship{FromTaskID: fromTaskID, ToTaskID: originTaskID, TypeKey: typeKey}, nil
}

type filedBoards struct {
	board *dboard.BoardDefinition
	err   error
	got   [][2]string
}

func (b *filedBoards) Get(_ context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error) {
	b.got = append(b.got, [2]string{tenantID, boardID})
	if b.err != nil {
		return nil, b.err
	}
	return b.board, nil
}

type filedEnforcer struct {
	allow  bool
	reason string
	calls  int
}

func (e *filedEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	e.calls++
	return dpolicy.Decision{Allowed: e.allow, Reason: e.reason}
}

func agentIdentityCtx(tenantID, agentID string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: agentID, TenantID: tenantID, Type: appctx.ActorAgent,
	})
}

type filedFixture struct {
	svc      *appagent.Service
	repo     *filedRepo
	tasks    *filedTasks
	filer    *filedFiler
	boards   *filedBoards
	enforcer *filedEnforcer
}

func newFiledFixture() *filedFixture {
	f := &filedFixture{
		repo: &filedRepo{},
		tasks: &filedTasks{task: &dtask.Task{
			ID: "origin-1", TenantID: "t1", WorkspaceID: "ws-1", TypeKey: "task",
		}},
		filer: &filedFiler{task: &dtask.Task{ID: "filed-1", TenantID: "t1", WorkspaceID: "ws-1"}},
		boards: &filedBoards{board: &dboard.BoardDefinition{
			ID: "board-1", TenantID: "t1", WorkspaceID: "ws-1",
		}},
		enforcer: &filedEnforcer{allow: true},
	}
	f.svc = appagent.NewService(f.repo, f.tasks, nil, nil, f.enforcer, nil, passthroughAgentTx{},
		appagent.WithTaskFiler(f.filer), appagent.WithBoardReader(f.boards))
	return f
}

func strptr(v string) *string { return &v }

func TestFileTaskSuccess(t *testing.T) {
	f := newFiledFixture()
	ctx := agentIdentityCtx("t1", "agent-1")
	view, err := f.svc.FileTask(ctx, appagent.FileTaskInput{
		Title:         "  Clean up the retry loop  ",
		Description:   "the backoff never resets",
		TypeKey:       "task",
		Priority:      dtask.PriorityHigh,
		BoardID:       strptr("board-1"),
		ParentID:      strptr("origin-1"),
		Tags:          []string{"cleanup"},
		Kind:          dagent.FiledCleanup,
		BlockedReason: "waiting on the queue refactor",
	})
	if err != nil {
		t.Fatalf("FileTask: %v", err)
	}
	if len(f.filer.created) != 1 {
		t.Fatalf("expected one task create, got %d", len(f.filer.created))
	}
	in := f.filer.created[0]
	if in.WorkspaceID != "ws-1" {
		t.Errorf("workspace must come from the origin task/board, got %q", in.WorkspaceID)
	}
	if in.ReporterID != "agent-1" {
		t.Errorf("reporter must be the agent identity, got %q", in.ReporterID)
	}
	if in.Title != "Clean up the retry loop" {
		t.Errorf("title should be trimmed, got %q", in.Title)
	}
	if in.ParentID == nil || *in.ParentID != "origin-1" {
		t.Errorf("parent link not passed to create: %+v", in.ParentID)
	}
	if len(f.filer.linked) != 1 || f.filer.linked[0] != [3]string{"filed-1", "origin-1", dtask.RelReferences} {
		t.Errorf("origin relationship not created: %+v", f.filer.linked)
	}
	if len(f.repo.cards) != 1 {
		t.Fatalf("expected one filed-card record, got %d", len(f.repo.cards))
	}
	c := f.repo.cards[0]
	if c.AgentID != "agent-1" || c.TaskID != "filed-1" || c.Kind != dagent.FiledCleanup {
		t.Errorf("unexpected filed record: %+v", c)
	}
	if c.OriginTaskID == nil || *c.OriginTaskID != "origin-1" || c.BlockedReason != "waiting on the queue refactor" {
		t.Errorf("origin/blocked reason not persisted: %+v", c)
	}
	if view.Task == nil || view.Task.ID != "filed-1" {
		t.Errorf("result should carry the created task: %+v", view)
	}
}

func TestFileTaskCreatesThroughTaskEngine(t *testing.T) {
	// The real task engine emits task.created inside Create (covered by
	// TestCreatePublishesTaskCreated in application/task). Filing must always
	// go through it rather than writing a task directly.
	f := newFiledFixture()
	if _, err := f.svc.FileTask(agentIdentityCtx("t1", "agent-1"), appagent.FileTaskInput{
		Title: "file a card", TypeKey: "task", BoardID: strptr("board-1"), Kind: dagent.FiledFollowUp,
	}); err != nil {
		t.Fatalf("FileTask: %v", err)
	}
	if len(f.filer.created) != 1 {
		t.Fatal("filing must create the card through the task engine")
	}
}

func TestFileTaskInputValidation(t *testing.T) {
	cases := []struct {
		name string
		in   appagent.FileTaskInput
	}{
		{"short title", appagent.FileTaskInput{Title: "x", TypeKey: "task", Kind: dagent.FiledFollowUp}},
		{"long title", appagent.FileTaskInput{Title: strings.Repeat("a", 301), TypeKey: "task", Kind: dagent.FiledFollowUp}},
		{"invalid kind", appagent.FileTaskInput{Title: "valid title", TypeKey: "task", Kind: dagent.FiledKind("chore")}},
		{"missing type", appagent.FileTaskInput{Title: "valid title", Kind: dagent.FiledFollowUp}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFiledFixture()
			_, err := f.svc.FileTask(agentIdentityCtx("t1", "agent-1"), tc.in)
			if !apperrors.Is(err, apperrors.CodeValidation) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if len(f.filer.created) != 0 {
				t.Fatal("invalid input must not create a task")
			}
		})
	}
}

func TestFileTaskBoardVisibilityDenied(t *testing.T) {
	f := newFiledFixture()
	f.enforcer.allow = false
	f.enforcer.reason = "resource is outside the caller's membership scope"
	_, err := f.svc.FileTask(agentIdentityCtx("t1", "agent-1"), appagent.FileTaskInput{
		Title: "blocked by board", TypeKey: "task", BoardID: strptr("board-1"), Kind: dagent.FiledBlocker,
	})
	if !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if len(f.filer.created) != 0 {
		t.Fatal("a card must not be created on an invisible board")
	}
}

func TestFileTaskBoardFromAnotherTenant(t *testing.T) {
	f := newFiledFixture()
	f.boards.err = apperrors.NotFound("board not found")
	_, err := f.svc.FileTask(agentIdentityCtx("t1", "agent-1"), appagent.FileTaskInput{
		Title: "cross tenant board", TypeKey: "task", BoardID: strptr("board-other"), Kind: dagent.FiledInvestigation,
	})
	if !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	if f.boards.got[0] != [2]string{"t1", "board-other"} {
		t.Fatalf("board lookup must be tenant-scoped, got %+v", f.boards.got)
	}
}

func TestFileTaskParentFromAnotherTenant(t *testing.T) {
	f := newFiledFixture()
	f.tasks.getErr = apperrors.NotFound("task not found")
	_, err := f.svc.FileTask(agentIdentityCtx("t1", "agent-1"), appagent.FileTaskInput{
		Title: "cross tenant parent", TypeKey: "task", ParentID: strptr("task-other"), Kind: dagent.FiledFollowUp,
	})
	if !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	if f.tasks.gotFor[0] != [2]string{"t1", "task-other"} {
		t.Fatalf("parent lookup must be tenant-scoped, got %+v", f.tasks.gotFor)
	}
	if len(f.filer.created) != 0 {
		t.Fatal("no card should be created for a foreign parent")
	}
}

func TestFileTaskWorkspaceMismatch(t *testing.T) {
	f := newFiledFixture()
	f.boards.board.WorkspaceID = "ws-2"
	_, err := f.svc.FileTask(agentIdentityCtx("t1", "agent-1"), appagent.FileTaskInput{
		Title: "mismatch", TypeKey: "task", BoardID: strptr("board-1"), ParentID: strptr("origin-1"), Kind: dagent.FiledFollowUp,
	})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation, got %v", err)
	}
}

func TestListFiledUsesCallerIdentity(t *testing.T) {
	f := newFiledFixture()
	f.repo.views = []appagent.FiledCardView{{FiledCard: dagent.FiledCard{ID: "fc-1", TaskID: "filed-1", Kind: dagent.FiledBlocker}}}
	page, err := f.svc.ListFiled(agentIdentityCtx("t1", "agent-1"), pagination.PageRequest{Limit: 10})
	if err != nil {
		t.Fatalf("ListFiled: %v", err)
	}
	if !f.repo.listCalled || f.repo.listedFor[0] != [2]string{"t1", "agent-1"} {
		t.Fatalf("list must be scoped to the caller identity, got %+v", f.repo.listedFor)
	}
	if f.repo.lastPage.Limit != 10 {
		t.Errorf("page not forwarded: %+v", f.repo.lastPage)
	}
	if len(page.Items) != 1 || page.Items[0].TaskID != "filed-1" {
		t.Errorf("unexpected page: %+v", page)
	}
}

func TestFileTaskRequiresIdentity(t *testing.T) {
	f := newFiledFixture()
	_, err := f.svc.FileTask(context.Background(), appagent.FileTaskInput{
		Title: "no identity", TypeKey: "task", Kind: dagent.FiledFollowUp,
	})
	if !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("expected unauthorized, got %v", err)
	}
}

func (*filedEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}

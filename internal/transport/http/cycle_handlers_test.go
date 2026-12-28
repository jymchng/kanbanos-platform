package http

import (
	"context"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appaudit "github.com/kanbanos/platform/internal/application/audit"
	appcycle "github.com/kanbanos/platform/internal/application/cycle"
	daudit "github.com/kanbanos/platform/internal/domain/audit"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dcycle "github.com/kanbanos/platform/internal/domain/cycle"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	"github.com/kanbanos/platform/internal/shared/authx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type cycleRepoStub struct {
	appcycle.Repository
	cycles []dcycle.Cycle
	tasks  map[string][]dcycle.Task
}

func (*cycleRepoStub) InTx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (r *cycleRepoStub) ListByBoard(context.Context, string, string) ([]dcycle.Cycle, error) {
	return r.cycles, nil
}

func (r *cycleRepoStub) Get(_ context.Context, _, cycleID string) (*dcycle.Cycle, error) {
	for i := range r.cycles {
		if r.cycles[i].ID == cycleID {
			c := r.cycles[i]
			return &c, nil
		}
	}
	return nil, apperrors.NotFound("cycle")
}

func (r *cycleRepoStub) ListTasks(_ context.Context, _, cycleID string, _ dpolicy.ReadScope) ([]dcycle.Task, error) {
	return r.tasks[cycleID], nil
}

func (r *cycleRepoStub) MoveTasks(_ context.Context, _, from, to string, taskIDs []string) (int, error) {
	moved := 0
	var kept []dcycle.Task
	for _, task := range r.tasks[from] {
		found := false
		for _, taskID := range taskIDs {
			if task.ID == taskID {
				found = true
			}
		}
		if found {
			r.tasks[to] = append(r.tasks[to], task)
			moved++
		} else {
			kept = append(kept, task)
		}
	}
	r.tasks[from] = kept
	return moved, nil
}

func (r *cycleRepoStub) Update(_ context.Context, c *dcycle.Cycle) error {
	for i := range r.cycles {
		if r.cycles[i].ID == c.ID {
			r.cycles[i] = *c
		}
	}
	return nil
}

type auditRepoStub struct{ appaudit.Repository }

func (auditRepoStub) Append(context.Context, *daudit.Event) error { return nil }

type cycleBoards struct{}

func (cycleBoards) Get(_ context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error) {
	return &dboard.BoardDefinition{ID: boardID, TenantID: tenantID, WorkspaceID: "ws-1", WorkflowKey: "software_dev"}, nil
}

type cycleWorkflows struct{}

func (cycleWorkflows) GetPublished(context.Context, string, string) (*dworkflow.Definition, error) {
	return &dworkflow.Definition{Document: dworkflow.DefinitionDocument{States: []dworkflow.State{
		{Key: "backlog", Category: dworkflow.CategoryOpen},
		{Key: "done", Category: dworkflow.CategoryDone},
	}}}, nil
}

func cycleServer(repo *cycleRepoStub) http.Handler {
	return NewServer(Config{AuthSecret: "test"}, ServerDeps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Cycles: appcycle.NewService(repo, cycleBoards{}, cycleWorkflows{}, allowAll{}),
		Audit:  appaudit.NewService(auditRepoStub{}, policytest.AllowAll{}),
	}).Handler()
}

func cycleRequest(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	token, err := authx.IssueToken([]byte("test"), map[string]any{
		authx.ClaimSub: "u1", authx.ClaimTenant: "t1", authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCycleRoutesListAndRollForward(t *testing.T) {
	start := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	repo := &cycleRepoStub{
		cycles: []dcycle.Cycle{
			{ID: "c1", TenantID: "t1", BoardID: "board-1", Name: "Sprint 1", StartsAt: start, EndsAt: start.Add(7 * 24 * time.Hour)},
			{ID: "c2", TenantID: "t1", BoardID: "board-1", Name: "Sprint 2", StartsAt: start.Add(7 * 24 * time.Hour), EndsAt: start.Add(14 * 24 * time.Hour)},
		},
		tasks: map[string][]dcycle.Task{
			"c1": {{ID: "t1", StateKey: "done"}, {ID: "t2", StateKey: "backlog"}},
		},
	}
	h := cycleServer(repo)

	list := cycleRequest(t, h, http.MethodGet, "/api/v1/boards/board-1/cycles", "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "Sprint 1") {
		t.Fatalf("list = %d %s", list.Code, list.Body)
	}

	roll := cycleRequest(t, h, http.MethodPost, "/api/v1/cycles/c1/roll-forward", "")
	if roll.Code != http.StatusOK {
		t.Fatalf("roll-forward = %d %s", roll.Code, roll.Body)
	}
	if !strings.Contains(roll.Body.String(), `"moved":1`) {
		t.Errorf("roll-forward body = %s, want moved 1", roll.Body)
	}
	if len(repo.tasks["c2"]) != 1 || repo.tasks["c2"][0].ID != "t2" {
		t.Errorf("target tasks = %+v, want the open t2", repo.tasks["c2"])
	}
}

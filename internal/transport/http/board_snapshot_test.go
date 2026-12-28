package http

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	appboard "github.com/kanbanos/platform/internal/application/board"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/authx"
)

type snapshotBoards struct{ appboard.Repository }

func (snapshotBoards) GetDefinition(_ context.Context, _, boardID string) (*dboard.BoardDefinition, error) {
	return &dboard.BoardDefinition{
		ID: boardID, WorkspaceID: "w1", Key: "b", Name: "Board",
		Columns: []dboard.Column{{Key: "todo", Label: "To do", StateKeys: []string{"todo"}}},
	}, nil
}

type snapshotTasks struct {
	tasks   []dtask.Task
	pending int64
}

func (s *snapshotTasks) CountHiddenPending(context.Context, string, dtask.Filter) (int64, error) {
	return s.pending, nil
}

func (s *snapshotTasks) ListForBoard(context.Context, string, dtask.Filter, int) ([]dtask.Task, error) {
	return s.tasks, nil
}

func (s *snapshotTasks) CountPerState(context.Context, string, dtask.Filter) (map[string]dtask.StateCount, error) {
	return nil, nil
}

func (s *snapshotTasks) ListBoardDependencies(context.Context, string, string, []string) ([]dtask.TaskRelationship, error) {
	return []dtask.TaskRelationship{}, nil
}

func (s *snapshotTasks) StateEnteredAt(_ context.Context, _ string, taskIDs []string) (map[string]time.Time, error) {
	out := make(map[string]time.Time, len(taskIDs))
	for _, taskID := range taskIDs {
		out[taskID] = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	}
	return out, nil
}

func snapshotServer(t *testing.T, tasks *snapshotTasks) http.Handler {
	t.Helper()
	return NewServer(Config{AuthSecret: "test"}, ServerDeps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Boards: appboard.NewService(snapshotBoards{}, tasks, nil, allowAll{}),
	}).Handler()
}

func snapshotRequest(t *testing.T, h http.Handler, ifNoneMatch string) *httptest.ResponseRecorder {
	t.Helper()
	token, err := authx.IssueToken([]byte("test"), map[string]any{
		authx.ClaimSub: "u1", authx.ClaimTenant: "t1", authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/boards/board-1/snapshot", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	if ifNoneMatch != "" {
		req.Header.Set("If-None-Match", ifNoneMatch)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBoardSnapshotETagAndNotModified(t *testing.T) {
	tasks := &snapshotTasks{tasks: []dtask.Task{{ID: "task-1", Number: 1, Title: "First", StateKey: "todo"}}}
	h := snapshotServer(t, tasks)

	first := snapshotRequest(t, h, "")
	if first.Code != http.StatusOK {
		t.Fatalf("first status = %d, want 200: %s", first.Code, first.Body)
	}
	etag := first.Header().Get("ETag")
	if etag == "" {
		t.Fatal("first response has no ETag")
	}
	if ct := first.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type = %q, want application/json", ct)
	}
	if !strings.Contains(first.Body.String(), "First") {
		t.Errorf("body = %s, want the snapshot", first.Body)
	}

	second := snapshotRequest(t, h, etag)
	if second.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d, want 304: %s", second.Code, second.Body)
	}
	if second.Body.Len() != 0 {
		t.Errorf("304 body = %q, want empty", second.Body)
	}
	if got := second.Header().Get("ETag"); got != etag {
		t.Errorf("304 ETag = %q, want %q", got, etag)
	}

	// A changed card changes the representation, so the old tag no longer matches.
	tasks.tasks[0].Title = "First (edited)"
	third := snapshotRequest(t, h, etag)
	if third.Code != http.StatusOK {
		t.Fatalf("changed status = %d, want 200: %s", third.Code, third.Body)
	}
	if got := third.Header().Get("ETag"); got == etag || got == "" {
		t.Errorf("changed ETag = %q, want a new non-empty tag (old %q)", got, etag)
	}
	if !strings.Contains(third.Body.String(), "First (edited)") {
		t.Errorf("changed body = %s, want the edited snapshot", third.Body)
	}
}

func TestBoardSnapshotCardCarriesStateEnteredAt(t *testing.T) {
	tasks := &snapshotTasks{tasks: []dtask.Task{{ID: "task-1", Number: 1, Title: "First", StateKey: "todo"}}}
	h := snapshotServer(t, tasks)

	rec := snapshotRequest(t, h, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"state_entered_at":"2026-01-02T03:04:05Z"`) {
		t.Errorf("body = %s, want the workflow entered_at on the card", rec.Body)
	}
}

func TestBoardSnapshotReportsHiddenPendingTriage(t *testing.T) {
	tasks := &snapshotTasks{}
	h := snapshotServer(t, tasks)
	none := snapshotRequest(t, h, "")
	if strings.Contains(none.Body.String(), "hidden_pending_triage") {
		t.Errorf("body = %s, want no hidden count when nothing is pending", none.Body)
	}
	// A card entering triage changes the representation, so a client holding
	// the old ETag is told about it.
	tasks.pending = 3
	rec := snapshotRequest(t, h, none.Header().Get("ETag"))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"hidden_pending_triage":3`) {
		t.Errorf("status = %d body = %s, want 200 with hidden_pending_triage 3", rec.Code, rec.Body)
	}
}

func TestBoardSnapshotConditionalPayload500Cards(t *testing.T) {
	tasks := &snapshotTasks{}
	for i := 0; i < 500; i++ {
		tasks.tasks = append(tasks.tasks, dtask.Task{
			ID: "task-" + strconv.Itoa(i), Number: int64(i + 1),
			Title: "Card number " + strconv.Itoa(i), StateKey: "todo",
		})
	}
	h := snapshotServer(t, tasks)

	full := snapshotRequest(t, h, "")
	if full.Code != http.StatusOK {
		t.Fatalf("full status = %d, want 200", full.Code)
	}
	etag := full.Header().Get("ETag")
	conditional := snapshotRequest(t, h, etag)
	if conditional.Code != http.StatusNotModified {
		t.Fatalf("conditional status = %d, want 304", conditional.Code)
	}

	const runs = 20
	start := time.Now()
	for i := 0; i < runs; i++ {
		snapshotRequest(t, h, "")
	}
	fullLatency := time.Since(start) / runs
	start = time.Now()
	for i := 0; i < runs; i++ {
		snapshotRequest(t, h, etag)
	}
	conditionalLatency := time.Since(start) / runs

	t.Logf("500-card board: full=%d bytes in %s, conditional=%d bytes in %s",
		full.Body.Len(), fullLatency, conditional.Body.Len(), conditionalLatency)
	if conditional.Body.Len() != 0 {
		t.Errorf("conditional body = %d bytes, want 0", conditional.Body.Len())
	}
	if full.Body.Len() <= conditional.Body.Len() {
		t.Errorf("full body = %d bytes, want more than conditional", full.Body.Len())
	}
}

func TestETagMatches(t *testing.T) {
	const tag = `"abc"`
	for _, tc := range []struct {
		header string
		want   bool
	}{
		{"", false},
		{`"abc"`, true},
		{`W/"abc"`, true},
		{`"xyz", "abc"`, true},
		{`*`, true},
		{`"xyz"`, false},
	} {
		if got := etagMatches(tc.header, tag); got != tc.want {
			t.Errorf("etagMatches(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}

func TestBoardCardFilterFromQuery(t *testing.T) {
	yes, no := true, false
	for query, want := range map[string]*dtask.Filter{
		"limit=5&include_cancelled=true":    nil,
		"q=+&type=":                         nil,
		"q=+login+":                         {CardText: "login"},
		"q=state+%3D+done":                  {CardText: "state = done"}, // plain text, not the query language
		"type=bug&type=task&priority=high":  {TypeKeys: []string{"bug", "task"}, Priorities: []string{"high"}},
		"unassigned=true":                   {Unassigned: true},
		"unassigned=true&assignee=u1":       {AssigneeIDs: []string{"u1"}, OrUnassigned: true},
		"tag=a&milestone=m1":                {Tags: []string{"a"}, MilestoneIDs: []string{"m1"}},
		"component_id=c1&fix_version_id=v1": {ComponentIDs: []string{"c1"}, FixVersionIDs: []string{"v1"}},
		"cancelled=true":                    {Cancelled: &yes},
		"cancelled=false":                   {Cancelled: &no},
	} {
		values, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		got := boardCardFilterFromQuery(values)
		if (got == nil) != (want == nil) {
			t.Errorf("%q: filter = %+v, want %+v", query, got, want)
			continue
		}
		if got == nil {
			continue
		}
		g, _ := json.Marshal(fields(*got))
		w, _ := json.Marshal(fields(*want))
		if string(g) != string(w) {
			t.Errorf("%q:\n got %s\nwant %s", query, g, w)
		}
	}
}

// fields lists the filter parts the snapshot accepts; most have no JSON tag.
func fields(f dtask.Filter) []any {
	return []any{f.CardText, f.Search, f.StateKeys, f.Unassigned, f.OrUnassigned, f.Cancelled, len(f.TypeKeys),
		len(f.Priorities), len(f.AssigneeIDs), len(f.Tags), len(f.MilestoneIDs), len(f.ComponentIDs), len(f.FixVersionIDs)}
}

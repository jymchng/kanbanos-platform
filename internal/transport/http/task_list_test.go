package http

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// listTaskRepo serves both task list paths and records what the handler asked
// for; the embedded interface satisfies the rest of the repository.
type listTaskRepo struct {
	apptask.Repository
	items       []dtask.Task
	total       int64
	gotPage     pagination.PageRequest
	gotCursor   pagination.NumberCursorRequest
	gotFilter   dtask.Filter
	listCalls   int
	cursorCalls int
	pending     int64
	countFilter *dtask.Filter
}

func (r *listTaskRepo) Count(_ context.Context, _ string, f dtask.Filter) (int64, error) {
	r.countFilter = &f
	return r.pending, nil
}

func (r *listTaskRepo) List(_ context.Context, _ string, f dtask.Filter, page pagination.PageRequest) ([]dtask.Task, int64, error) {
	r.gotPage = page
	r.gotFilter = f
	r.listCalls++
	return r.items, r.total, nil
}

func (r *listTaskRepo) ListCursor(_ context.Context, _ string, f dtask.Filter, req pagination.NumberCursorRequest) (pagination.CursorPage[dtask.Task], int64, error) {
	r.cursorCalls++
	r.gotCursor = req
	r.gotFilter = f
	next := &pagination.NumberCursor{Number: 7, ID: "9f8e7d6c-0000-4000-8000-000000000007"}
	return pagination.NewNumberCursorPage(r.items, true, next, req.Limit), r.total, nil
}

func listServer(t *testing.T, repo *listTaskRepo) http.Handler {
	t.Helper()
	svc := apptask.NewService(repo, nil, nil, allowAllEnforcer{}, nil, nil, nil)
	return NewServer(Config{AuthSecret: "test"}, ServerDeps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Tasks:  svc,
	}).Handler()
}

func serveTaskList(t *testing.T, h http.Handler, url string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Authorization", "Bearer "+bearerToken(t))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestTaskListOffsetPageAdvertisesCursor(t *testing.T) {
	repo := &listTaskRepo{
		items: []dtask.Task{
			{ID: "9f8e7d6c-0000-4000-8000-000000000009", Number: 9, Title: "newest"},
			{ID: "9f8e7d6c-0000-4000-8000-000000000008", Number: 8, Title: "older"},
		},
		total: 42,
	}
	rec := serveTaskList(t, listServer(t, repo), "/api/v1/tasks?limit=2&offset=4")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	meta, _ := decodeEnvelope(t, rec)["meta"].(map[string]any)
	if meta["total"] != float64(42) || meta["limit"] != float64(2) || meta["offset"] != float64(4) {
		t.Errorf("meta = %v, want total 42 limit 2 offset 4", meta)
	}
	cursor, _ := meta["next_cursor"].(string)
	decoded, err := pagination.DecodeNumberCursor(cursor)
	if err != nil || decoded == nil || decoded.Number != 8 || decoded.ID != "9f8e7d6c-0000-4000-8000-000000000008" {
		t.Errorf("next_cursor = %q (%+v, %v), want the last row of the page", cursor, decoded, err)
	}
	if repo.gotPage != (pagination.PageRequest{Limit: 2, Offset: 4}) {
		t.Errorf("page = %+v, want the query passed through", repo.gotPage)
	}
}

func TestTaskListCursorPageUsesKeyset(t *testing.T) {
	repo := &listTaskRepo{items: []dtask.Task{{ID: "9f8e7d6c-0000-4000-8000-000000000007", Number: 7}}, total: 42}
	token := pagination.NumberCursor{Number: 8, ID: "9f8e7d6c-0000-4000-8000-000000000008"}.Encode()
	rec := serveTaskList(t, listServer(t, repo), "/api/v1/tasks?limit=1&offset=99&cursor="+token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	body := decodeEnvelope(t, rec)
	items, _ := body["data"].([]any)
	if len(items) != 1 {
		t.Errorf("data = %v, want one task", body["data"])
	}
	meta, _ := body["meta"].(map[string]any)
	if meta["total"] != float64(42) || meta["limit"] != float64(1) {
		t.Errorf("meta = %v, want total 42 limit 1", meta)
	}
	if meta["has_more"] != true || meta["next_cursor"] != (pagination.NumberCursor{Number: 7, ID: "9f8e7d6c-0000-4000-8000-000000000007"}).Encode() {
		t.Errorf("meta = %v, want has_more true and the next cursor", meta)
	}
	if _, ok := meta["offset"]; ok {
		t.Errorf("meta = %v, cursor pages must not advertise an offset", meta)
	}
	if repo.listCalls != 0 {
		t.Errorf("offset path called %d times, want only the keyset path", repo.listCalls)
	}
	if repo.gotCursor.Limit != 1 || repo.gotCursor.Cursor == nil ||
		repo.gotCursor.Cursor.Number != 8 || repo.gotCursor.Cursor.ID != "9f8e7d6c-0000-4000-8000-000000000008" {
		t.Errorf("cursor request = %+v, want limit 1 at (8, 9f8e7d6c-0000-4000-8000-000000000008)", repo.gotCursor)
	}
}

func TestTaskListOffsetPageOmitsCursorOnLastPage(t *testing.T) {
	repo := &listTaskRepo{
		items: []dtask.Task{
			{ID: "task-2", Number: 2, Title: "older"},
			{ID: "task-1", Number: 1, Title: "oldest"},
		},
		total: 6,
	}
	rec := serveTaskList(t, listServer(t, repo), "/api/v1/tasks?limit=2&offset=4")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	meta, _ := decodeEnvelope(t, rec)["meta"].(map[string]any)
	if meta["total"] != float64(6) || meta["offset"] != float64(4) {
		t.Errorf("meta = %v, want total 6 offset 4", meta)
	}
	if cursor, ok := meta["next_cursor"]; ok && cursor != nil {
		t.Errorf("next_cursor = %v on the last page, want null", cursor)
	}
}

func TestTaskListRejectsMalformedCursor(t *testing.T) {
	repo := &listTaskRepo{}
	rec := serveTaskList(t, listServer(t, repo), "/api/v1/tasks?cursor=not-a-cursor")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
	}
	if repo.listCalls != 0 {
		t.Errorf("a malformed cursor must not reach the repository")
	}
}

// A cursor that decodes but carries a non-UUID id is rejected while decoding,
// before the repository runs its count query.
func TestTaskListRejectsNonUUIDCursorBeforeQuerying(t *testing.T) {
	repo := &listTaskRepo{}
	token := pagination.NumberCursor{Number: 42, ID: "not-a-uuid"}.Encode()
	rec := serveTaskList(t, listServer(t, repo), "/api/v1/tasks?cursor="+token)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
	}
	if repo.listCalls != 0 || repo.cursorCalls != 0 {
		t.Errorf("repository called (list=%d, cursor=%d) for a non-UUID cursor", repo.listCalls, repo.cursorCalls)
	}
}

func TestTaskListRejectsUnknownSortAndOrder(t *testing.T) {
	for _, url := range []string{"/api/v1/tasks?sort=title", "/api/v1/tasks?order=sideways"} {
		repo := &listTaskRepo{}
		rec := serveTaskList(t, listServer(t, repo), url)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400: %s", url, rec.Code, rec.Body)
		}
		if repo.listCalls != 0 || repo.cursorCalls != 0 {
			t.Errorf("%s: repository called (list=%d, cursor=%d)", url, repo.listCalls, repo.cursorCalls)
		}
	}
}

func TestTaskListCursorMustMatchSort(t *testing.T) {
	repo := &listTaskRepo{}
	token := pagination.NumberCursor{Number: 8, ID: "9f8e7d6c-0000-4000-8000-000000000008"}.Encode()
	rec := serveTaskList(t, listServer(t, repo), "/api/v1/tasks?sort=priority&cursor="+token)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", rec.Code, rec.Body)
	}
	if repo.listCalls != 0 || repo.cursorCalls != 0 {
		t.Errorf("repository called (list=%d, cursor=%d) for a cursor from another sort", repo.listCalls, repo.cursorCalls)
	}
}

func TestTaskListPassesSortToRepository(t *testing.T) {
	repo := &listTaskRepo{items: []dtask.Task{{ID: "9f8e7d6c-0000-4000-8000-000000000007", Number: 7}}, total: 1}
	token := pagination.NumberCursor{
		ID:   "9f8e7d6c-0000-4000-8000-000000000008",
		Sort: "created_at", Order: "asc", Key: "2026-01-02T03:04:05Z",
	}.Encode()
	rec := serveTaskList(t, listServer(t, repo), "/api/v1/tasks?sort=created_at&order=asc&cursor="+token)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	if repo.gotFilter.Sort != (dtask.ListSort{Field: dtask.SortCreatedAt, Order: dtask.SortAscending}) {
		t.Errorf("filter sort = %+v, want created_at asc", repo.gotFilter.Sort)
	}
}

// The implicit board triage default is reported in meta on both paging paths;
// listings where the caller chose, or where nothing is hidden, stay as before.
func TestTaskListReportsHiddenPendingTriage(t *testing.T) {
	const board = "board_id=e0000000-0000-4000-8000-000000000001"
	cursor := pagination.NumberCursor{Number: 8, ID: "9f8e7d6c-0000-4000-8000-000000000008"}.Encode()
	for _, tc := range []struct {
		name      string
		query     string
		pending   int64
		wantCount bool // the repository is asked for the hidden count
		want      any  // meta.hidden_pending_triage; nil means absent
	}{
		{"board default", board, 28, true, float64(28)},
		{"board default, cursor page", board + "&cursor=" + cursor, 28, true, float64(28)},
		{"board default, nothing pending", board, 0, true, nil},
		{"explicit triage state", board + "&triage_state=accepted", 28, false, nil},
		{"explicit triage state, cursor page", board + "&triage_state=accepted&cursor=" + cursor, 28, false, nil},
		{"no board", "workspace_id=b0000000-0000-4000-8000-000000000001", 28, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &listTaskRepo{pending: tc.pending}
			rec := serveTaskList(t, listServer(t, repo), "/api/v1/tasks?"+tc.query)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
			}
			meta, _ := decodeEnvelope(t, rec)["meta"].(map[string]any)
			if got := meta["hidden_pending_triage"]; got != tc.want {
				t.Errorf("hidden_pending_triage = %v, want %v", got, tc.want)
			}
			if (repo.countFilter != nil) != tc.wantCount {
				t.Errorf("hidden count queried = %v, want %v", repo.countFilter != nil, tc.wantCount)
			}
		})
	}
}

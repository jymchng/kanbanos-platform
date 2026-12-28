package http

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// versionTaskRepo only serves Get; the version check and the versions read
// stop before any other repository call.
type versionTaskRepo struct {
	apptask.Repository
	task *dtask.Task
	err  error
}

func (r versionTaskRepo) Get(context.Context, string, string) (*dtask.Task, error) {
	return r.task, r.err
}

type allowAllEnforcer struct{}

func (allowAllEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true}
}

type stubVersions struct {
	latest  *dtask.VersionEntry
	items   []dtask.VersionEntry
	total   int64
	gotPage pagination.PageRequest
}

func (s *stubVersions) LatestVersion(context.Context, string, string) (*dtask.VersionEntry, error) {
	return s.latest, nil
}

func (s *stubVersions) ListVersions(_ context.Context, _, _ string, page pagination.PageRequest) ([]dtask.VersionEntry, int64, error) {
	s.gotPage = page
	return s.items, s.total, nil
}

func conflictServer(t *testing.T, task *dtask.Task, versions *stubVersions) http.Handler {
	t.Helper()
	svc := apptask.NewService(versionTaskRepo{task: task}, nil, nil, allowAllEnforcer{}, nil, nil, nil,
		apptask.WithVersionStore(versions))
	return NewServer(Config{AuthSecret: "test"}, ServerDeps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Tasks:  svc,
	}).Handler()
}

func bearerToken(t *testing.T) string {
	t.Helper()
	token, err := authx.IssueToken([]byte("test"), map[string]any{
		authx.ClaimSub: "u1", authx.ClaimTenant: "t1", authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func decodeEnvelope(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body, err)
	}
	return body
}

func TestUpdateTaskConflictShape(t *testing.T) {
	won := time.Date(2026, 12, 21, 10, 11, 12, 0, time.UTC)
	versions := &stubVersions{latest: &dtask.VersionEntry{
		Version: 5, EventType: "task.updated", ActorID: "u2", ActorType: "human",
		ChangedFields: []string{"title"}, OccurredAt: won,
	}}
	h := conflictServer(t, &dtask.Task{ID: "task-1", TenantID: "t1", WorkspaceID: "w1",
		TypeKey: "task", Title: "Server title", Version: 5, UpdatedAt: won}, versions)

	req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-1",
		strings.NewReader(`{"title":"Mine","expected_version":4}`))
	req.Header.Set("Authorization", "Bearer "+bearerToken(t))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409: %s", rec.Code, rec.Body)
	}
	errBody, _ := decodeEnvelope(t, rec)["data"].(map[string]any)["error"].(map[string]any)
	if errBody["code"] != "concurrency_conflict" {
		t.Errorf("code = %v, want concurrency_conflict", errBody["code"])
	}
	details, _ := errBody["details"].(map[string]any)
	if details["current_version"] != float64(5) || details["expected_version"] != float64(4) {
		t.Errorf("details = %v, want expected 4 current 5", details)
	}
	if actor, _ := details["actor"].(map[string]any); actor["id"] != "u2" {
		t.Errorf("actor = %v, want the winning writer", details["actor"])
	}
	if _, ok := details["timestamp"]; !ok {
		t.Errorf("details = %v, want a timestamp", details)
	}
	diff, _ := details["field_diff"].(map[string]any)
	title, _ := diff["title"].(map[string]any)
	if title["submitted"] != "Mine" || title["current"] != "Server title" {
		t.Errorf("field_diff.title = %v, want submitted/current", diff["title"])
	}
}

func TestTaskVersionsEndpointPaginates(t *testing.T) {
	versions := &stubVersions{
		items: []dtask.VersionEntry{{Version: 4, EventType: "task.updated", ChangedFields: []string{"title"}}},
		total: 9,
	}
	h := conflictServer(t, &dtask.Task{ID: "task-1", TenantID: "t1", WorkspaceID: "w1", TypeKey: "task", Version: 4}, versions)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/task-1/versions?limit=1&offset=2", nil)
	req.Header.Set("Authorization", "Bearer "+bearerToken(t))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	body := decodeEnvelope(t, rec)
	items, _ := body["data"].([]any)
	if len(items) != 1 {
		t.Errorf("data = %v, want one entry", body["data"])
	}
	meta, _ := body["meta"].(map[string]any)
	if meta["total"] != float64(9) || meta["limit"] != float64(1) || meta["offset"] != float64(2) {
		t.Errorf("meta = %v, want total 9 limit 1 offset 2", meta)
	}
	if versions.gotPage != (pagination.PageRequest{Limit: 1, Offset: 2}) {
		t.Errorf("store page = %+v, want the query passed through", versions.gotPage)
	}
}

func TestTaskVersionsEndpointRequiresAuth(t *testing.T) {
	h := conflictServer(t, &dtask.Task{ID: "task-1", TenantID: "t1"}, &stubVersions{})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/tasks/task-1/versions", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

func (allowAllEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}

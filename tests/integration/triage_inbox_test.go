package integration

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

// TestTriageInboxExcludesPendingCardsFromBoards drives the real REST
// endpoints over PostgreSQL: a pending card is in the inbox and hidden from
// the board snapshot, and accepting it moves it onto the board.
func TestTriageInboxExcludesPendingCardsFromBoards(t *testing.T) {
	ctx, store := requireDatabase(t)
	boardID, taskIDs := fixtureBoard(t, ctx, store, 2)
	pending, accepted := taskIDs[0], taskIDs[1]
	mustExec(ctx, t, store, `UPDATE tasks SET triage_state='pending' WHERE id=$1`, pending)
	// The fixture board has no columns of its own; give the snapshot one
	// column for the initial workflow state so cards can be projected.
	mustExec(ctx, t, store, `UPDATE board_definitions
		SET columns='[{"key":"backlog","label":"Backlog","state_keys":["backlog"]}]'::jsonb
		WHERE id=$1`, boardID)

	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	tasks := apptask.NewService(postgres.NewTaskRepo(store), nil, nil, policies,
		postgres.NewOutboxPublisher(store), store, nil)
	boards := appboard.NewService(postgres.NewBoardRepo(store), tasks, nil, policies)
	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret},
		httpserver.ServerDeps{Logger: quietLogger(), Tasks: tasks, Boards: boards}).Handler())
	defer srv.Close()

	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: seedHumanID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	call := func(method, path string, body any, out any) int {
		t.Helper()
		var reader io.Reader
		if body != nil {
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(encoded)
		}
		req, err := http.NewRequestWithContext(ctx, method, srv.URL+path, reader)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if out != nil && resp.StatusCode < 300 {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatalf("%s %s: %v (%s)", method, path, err, raw)
			}
		}
		return resp.StatusCode
	}

	// Inbox: only the pending card.
	var inbox struct {
		Data []struct {
			ID          string `json:"id"`
			TriageState string `json:"triage_state"`
		} `json:"data"`
	}
	if code := call(http.MethodGet, "/api/v1/triage?workspace_id="+seedWorkspaceID+"&board_id="+boardID, nil, &inbox); code != http.StatusOK {
		t.Fatalf("GET /triage = %d", code)
	}
	if len(inbox.Data) != 1 || inbox.Data[0].ID != pending || inbox.Data[0].TriageState != "pending" {
		t.Fatalf("inbox = %+v, want only %s", inbox.Data, pending)
	}

	// Board snapshot: the pending card is not rendered, the accepted one is.
	type card struct {
		ID string `json:"id"`
	}
	var snapshot struct {
		Data struct {
			Columns []struct {
				Cards []card `json:"cards"`
			} `json:"columns"`
		} `json:"data"`
	}
	boardCards := func() map[string]bool {
		t.Helper()
		snapshot.Data.Columns = nil
		if code := call(http.MethodGet, "/api/v1/boards/"+boardID+"/snapshot", nil, &snapshot); code != http.StatusOK {
			t.Fatalf("GET board snapshot = %d", code)
		}
		seen := map[string]bool{}
		for _, column := range snapshot.Data.Columns {
			for _, c := range column.Cards {
				seen[c.ID] = true
			}
		}
		return seen
	}
	if seen := boardCards(); seen[pending] || !seen[accepted] {
		t.Fatalf("board cards = %v, want %s hidden and %s shown", seen, pending, accepted)
	}

	// Accept the pending card through the bulk action endpoint.
	var batch struct {
		Data struct {
			Succeeded int `json:"succeeded"`
			Failed    int `json:"failed"`
		} `json:"data"`
	}
	if code := call(http.MethodPost, "/api/v1/triage/actions", map[string]any{
		"action": "accept", "task_ids": []string{pending},
	}, &batch); code != http.StatusOK {
		t.Fatalf("POST /triage/actions = %d", code)
	}
	if batch.Data.Succeeded != 1 || batch.Data.Failed != 0 {
		t.Fatalf("batch = %+v", batch.Data)
	}
	if state := scalar[string](ctx, t, store, `SELECT triage_state FROM tasks WHERE id=$1`, pending); state != "accepted" {
		t.Fatalf("triage_state = %q, want accepted", state)
	}
	if seen := boardCards(); !seen[pending] || !seen[accepted] {
		t.Fatalf("board cards after accept = %v, want both", seen)
	}

	// A bulk action keeps the good decision and reports the already-triaged
	// card instead of rolling everything back.
	mustExec(ctx, t, store, `UPDATE tasks SET triage_state='pending' WHERE id=$1`, pending)
	if code := call(http.MethodPost, "/api/v1/triage/actions", map[string]any{
		"action": "accept", "task_ids": []string{pending, accepted},
	}, &batch); code != http.StatusOK {
		t.Fatalf("POST bulk = %d", code)
	}
	if batch.Data.Succeeded != 1 || batch.Data.Failed != 1 {
		t.Fatalf("bulk = %+v, want one success and one conflict", batch.Data)
	}
}

func TestTriageAssignPersistsAssignees(t *testing.T) {
	ctx, store := requireDatabase(t)
	_, taskIDs := fixtureBoard(t, ctx, store, 1)
	taskID := taskIDs[0]
	mustExec(ctx, t, store, `UPDATE tasks SET triage_state='pending' WHERE id=$1`, taskID)

	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	tasks := apptask.NewService(postgres.NewTaskRepo(store), nil, nil, policies,
		postgres.NewOutboxPublisher(store), store, nil)
	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret},
		httpserver.ServerDeps{Logger: quietLogger(), Tasks: tasks}).Handler())
	defer srv.Close()

	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: seedHumanID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{
		"action": "assign", "task_ids": []string{taskID}, "assignee_ids": []string{seedAgentID},
	})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/api/v1/triage/actions", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(resp.Body)
		t.Fatalf("assign = %d: %s", resp.StatusCode, raw)
	}
	var got struct {
		TriageState string   `json:"triage_state"`
		AssigneeIDs []string `json:"assignee_ids"`
	}
	got.TriageState = scalar[string](ctx, t, store, `SELECT triage_state FROM tasks WHERE id=$1`, taskID)
	raw := scalar[string](ctx, t, store, `SELECT assignee_ids::text FROM tasks WHERE id=$1`, taskID)
	if err := json.Unmarshal([]byte(raw), &got.AssigneeIDs); err != nil {
		t.Fatal(err)
	}
	if got.TriageState != "assigned" || len(got.AssigneeIDs) != 1 || got.AssigneeIDs[0] != seedAgentID {
		t.Fatalf("assigned card = %+v", got)
	}
}

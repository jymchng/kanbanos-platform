package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
)

type transferWorkflowSource struct{}

func (transferWorkflowSource) GetPublished(_ context.Context, _, key string) (*dworkflow.Definition, error) {
	return &dworkflow.Definition{
		Key: key, Version: 1,
		Document: dworkflow.DefinitionDocument{
			InitialState: "backlog",
			States:       []dworkflow.State{{Key: "backlog", Label: "Backlog"}},
		},
	}, nil
}

// TestBoardTransferEndToEnd exports a real board with one saved view over
// HTTP, checks secrets are gone, then imports it with a conflict rename.
func TestBoardTransferEndToEnd(t *testing.T) {
	ctx, store := requireDatabase(t)
	boardID, _ := fixtureBoard(t, ctx, store, 0)
	// The fixture key carries a UUID with dashes; the transfer document is
	// validated as a normal board key.
	boardKey := "fixture_" + strings.ReplaceAll(boardID, "-", "")
	mustExec(ctx, t, store, `UPDATE board_definitions SET key=$2 WHERE id=$1::uuid`, boardID, boardKey)
	boardRepo := postgres.NewBoardRepo(store)
	viewID := id.NewID()
	view := &dboard.SavedView{
		ID: viewID, TenantID: seedTenantID, BoardID: &boardID, OwnerID: seedHumanID,
		Name: "Transfer preset", ViewType: dboard.ViewKanban,
		Config:    json.RawMessage(`{"filters":{"text":"bug"},"auth":{"token":"must-not-leak"}}`),
		Sharing:   "private",
		CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := boardRepo.CreateView(ctx, view); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = store.Exec(clean, `DELETE FROM board_views WHERE id=$1`, viewID)
		_, _ = store.Exec(clean, `DELETE FROM board_views WHERE board_id IN
			(SELECT id FROM board_definitions WHERE key LIKE $1)`, boardKey+"-import-%")
		_, _ = store.Exec(clean, `DELETE FROM board_definitions WHERE key LIKE $1`, boardKey+"-import-%")
	})

	policies := apppolicy.NewService(postgres.NewPolicyRepo(store))
	boards := appboard.NewService(boardRepo, nil, transferWorkflowSource{}, policies)
	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret},
		httpserver.ServerDeps{Logger: quietLogger(), Boards: boards}).Handler())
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
			encoded, _ := json.Marshal(body)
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
		if resp.StatusCode >= 300 {
			t.Logf("%s %s -> %d: %s", method, path, resp.StatusCode, raw)
		}
		if out != nil && resp.StatusCode < 300 {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatalf("%s %s: %v (%s)", method, path, err, raw)
			}
		}
		return resp.StatusCode
	}

	var exported struct {
		Data dboard.TransferDocument `json:"data"`
	}
	if code := call(http.MethodGet, "/api/v1/boards/"+boardID+"/export", nil, &exported); code != http.StatusOK {
		t.Fatalf("export = %d", code)
	}
	if len(exported.Data.SavedViews) != 1 || exported.Data.SavedViews[0].Name != "Transfer preset" {
		t.Fatalf("exported views = %+v", exported.Data.SavedViews)
	}
	if string(exported.Data.SavedViews[0].Config) != `{"auth":{},"filters":{"text":"bug"}}` {
		t.Fatalf("secret not stripped: %s", exported.Data.SavedViews[0].Config)
	}

	importBody := map[string]any{
		"workspace_id": seedWorkspaceID,
		"conflict":     dboard.ConflictRename,
		"document":     exported.Data,
	}
	var dryRun struct {
		Data dboard.TransferResult `json:"data"`
	}
	if code := call(http.MethodPost, "/api/v1/boards/import", map[string]any{
		"workspace_id": seedWorkspaceID, "conflict": dboard.ConflictRename, "dry_run": true, "document": exported.Data,
	}, &dryRun); code != http.StatusOK {
		t.Fatalf("dry run = %d", code)
	}
	if !dryRun.Data.DryRun || dryRun.Data.Actions[0].Action != dboard.TransferActionRename {
		t.Fatalf("dry run = %+v", dryRun.Data)
	}

	var imported struct {
		Data dboard.TransferResult `json:"data"`
	}
	delete(importBody, "dry_run")
	if code := call(http.MethodPost, "/api/v1/boards/import", importBody, &imported); code != http.StatusOK {
		t.Fatalf("import = %d", code)
	}
	if imported.Data.BoardID == "" || imported.Data.BoardID == boardID {
		t.Fatalf("imported board = %+v", imported.Data)
	}
	board, err := boardRepo.GetDefinition(ctx, seedTenantID, imported.Data.BoardID)
	if err != nil {
		t.Fatal(err)
	}
	if board.Key == "" || board.Key == exported.Data.Board.Key {
		t.Fatalf("imported key = %q, original = %q", board.Key, exported.Data.Board.Key)
	}
}

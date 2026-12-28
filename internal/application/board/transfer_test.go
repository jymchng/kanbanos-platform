package board_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	appboard "github.com/kanbanos/platform/internal/application/board"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// transferRepo is the board/view persistence an export/import test needs.
type transferRepo struct {
	appboard.Repository
	boards       map[string]*dboard.BoardDefinition
	views        map[string]*dboard.SavedView
	boardCreates int
	boardUpdates int
	viewCreates  int
	viewUpdates  int
	hasCards     bool
}

func newTransferRepo() *transferRepo {
	return &transferRepo{boards: map[string]*dboard.BoardDefinition{}, views: map[string]*dboard.SavedView{}}
}

func (r *transferRepo) addBoard(b *dboard.BoardDefinition) { r.boards[b.ID] = b }

func (r *transferRepo) addView(v *dboard.SavedView) { r.views[v.ID] = v }

func (r *transferRepo) GetDefinition(_ context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error) {
	b := r.boards[boardID]
	if b == nil || b.TenantID != tenantID {
		return nil, apperrors.NotFound("board not found")
	}
	cp := *b
	return &cp, nil
}

func (r *transferRepo) GetDefinitionByKey(_ context.Context, tenantID, workspaceID, key string) (*dboard.BoardDefinition, error) {
	for _, b := range r.boards {
		if b.TenantID == tenantID && b.WorkspaceID == workspaceID && b.Key == key {
			cp := *b
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("board not found")
}

func (r *transferRepo) CreateDefinition(_ context.Context, b *dboard.BoardDefinition) error {
	cp := *b
	r.boards[b.ID] = &cp
	r.boardCreates++
	return nil
}

func (r *transferRepo) UpdateDefinition(_ context.Context, b *dboard.BoardDefinition) error {
	cp := *b
	r.boards[b.ID] = &cp
	r.boardUpdates++
	return nil
}

func (r *transferRepo) ListViews(_ context.Context, tenantID, ownerID string, boardID *string, _ dpolicy.ReadScope) ([]dboard.SavedView, error) {
	out := []dboard.SavedView{}
	for _, v := range r.views {
		if v.TenantID != tenantID {
			continue
		}
		if boardID != nil && (v.BoardID == nil || *v.BoardID != *boardID) {
			continue
		}
		if v.OwnerID == ownerID || v.Sharing == "workspace" || v.Sharing == "tenant" {
			out = append(out, *v)
		}
	}
	return out, nil
}

func (r *transferRepo) CreateView(_ context.Context, v *dboard.SavedView) error {
	cp := *v
	r.views[v.ID] = &cp
	r.viewCreates++
	return nil
}

func (r *transferRepo) UpdateView(_ context.Context, v *dboard.SavedView) error {
	cp := *v
	r.views[v.ID] = &cp
	r.viewUpdates++
	return nil
}

func (r *transferRepo) HasCards(context.Context, string, string) (bool, error) {
	return r.hasCards, nil
}

func (r *transferRepo) InTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func transferIdentityCtx() context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "owner-1", TenantID: "tenant-1", Type: appctx.ActorHuman,
	})
}

func testBoard(id, key, name string) *dboard.BoardDefinition {
	return &dboard.BoardDefinition{
		ID: id, TenantID: "tenant-1", WorkspaceID: "workspace-1", Key: key, Name: name,
		TypeKey: "kanban", WorkflowKey: "software_dev",
		Columns:   []dboard.Column{{Key: "todo", Label: "To do", StateKeys: []string{"todo"}}},
		Swimlanes: dboard.SwimlaneConfig{Mode: "none"}, WIP: dboard.WIPConfig{Behavior: "warn"},
		DefaultView: dboard.ViewKanban, AllowedViews: []dboard.ViewType{dboard.ViewKanban, dboard.ViewList},
		CreatedBy: "owner-1",
	}
}

func testView(id, boardID, owner, name, sharing string, config string) *dboard.SavedView {
	return &dboard.SavedView{
		ID: id, TenantID: "tenant-1", BoardID: &boardID, OwnerID: owner, Name: name,
		ViewType: dboard.ViewKanban, Config: json.RawMessage(config), Sharing: sharing,
	}
}

func testDocument(boardKey string) dboard.TransferDocument {
	return dboard.TransferDocument{
		Format:        dboard.TransferFormat,
		FormatVersion: dboard.CurrentTransferVersion,
		Board: dboard.BoardExport{
			Key: boardKey, Name: "Imported board", WorkflowKey: "software_dev",
			Columns:      []dboard.Column{{Key: "todo", Label: "To do", StateKeys: []string{"todo"}}},
			DefaultView:  dboard.ViewKanban,
			AllowedViews: []dboard.ViewType{dboard.ViewKanban, dboard.ViewList},
		},
		SavedViews: []dboard.SavedViewExport{
			{Name: "Mine", ViewType: dboard.ViewKanban, Config: json.RawMessage(`{"filters":{"text":"bug"}}`), Sharing: "private"},
			{Name: "New preset", ViewType: dboard.ViewList, Config: json.RawMessage(`{"filters":{"priority":["high"]}}`), Sharing: "workspace"},
		},
	}
}

func TestBoardExportOmitsIdentityAndSecrets(t *testing.T) {
	repo := newTransferRepo()
	board := testBoard("board-1", "eng", "Engineering")
	board.Filters = json.RawMessage(`{"api_key":"board-secret","keep":true}`)
	repo.addBoard(board)
	repo.addView(testView("view-1", "board-1", "owner-1", "Mine", "private",
		`{"filters":{"text":"x"},"auth":{"token":"abc","nested":{"api_key":"xyz","keep":1}},"note":"ok"}`))
	repo.addView(testView("view-2", "board-1", "someone-else", "Theirs", "workspace",
		`{"auth":{"password":"nope"}}`))
	svc := appboard.NewService(repo, nil, fakeWorkflows{}, &fakeEnforcer{allow: true})

	doc, err := svc.Export(transferIdentityCtx(), "tenant-1", "owner-1", "board-1")
	if err != nil {
		t.Fatal(err)
	}
	if doc.Format != dboard.TransferFormat || doc.Board.Key != "eng" || len(doc.SavedViews) != 1 {
		t.Fatalf("document = %+v", doc)
	}
	config := string(doc.SavedViews[0].Config)
	if strings.Contains(config, "token") || strings.Contains(config, "api_key") || strings.Contains(config, "abc") || strings.Contains(config, "xyz") {
		t.Fatalf("secret leaked into export: %s", config)
	}
	if !strings.Contains(config, `"keep":1`) || !strings.Contains(config, `"filters"`) {
		t.Fatalf("non-secret config lost: %s", config)
	}
	if boardFilters := string(doc.Board.Filters); strings.Contains(boardFilters, "api_key") || strings.Contains(boardFilters, "board-secret") {
		t.Fatalf("secret leaked into board filters: %s", boardFilters)
	} else if !strings.Contains(boardFilters, `"keep":true`) {
		t.Fatalf("non-secret board filter lost: %s", boardFilters)
	}
	encoded, _ := json.Marshal(doc)
	for _, forbidden := range []string{"tenant_id", "owner_id", "created_by", "board-1", "view-1", "owner-1"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("export contains %q: %s", forbidden, encoded)
		}
	}
}

func TestBoardImportDryRunConflictStrategies(t *testing.T) {
	doc := testDocument("eng")
	cases := []struct {
		conflict string
		board    string
		view     string
		newView  string
	}{
		{dboard.ConflictRename, dboard.TransferActionRename, dboard.TransferActionCreate, dboard.TransferActionCreate},
		{dboard.ConflictReplace, dboard.TransferActionReplace, dboard.TransferActionReplace, dboard.TransferActionCreate},
		{dboard.ConflictSkip, dboard.TransferActionSkip, dboard.TransferActionSkip, dboard.TransferActionSkip},
	}
	for _, tc := range cases {
		t.Run(tc.conflict, func(t *testing.T) {
			repo := newTransferRepo()
			repo.addBoard(testBoard("board-1", "eng", "Existing"))
			repo.addView(testView("view-1", "board-1", "owner-1", "Mine", "private", `{}`))
			svc := appboard.NewService(repo, nil, fakeWorkflows{}, &fakeEnforcer{allow: true})

			result, err := svc.Import(transferIdentityCtx(), "tenant-1", "owner-1", appboard.ImportInput{
				WorkspaceID: "workspace-1", Conflict: tc.conflict, DryRun: true, Document: doc,
			})
			if err != nil {
				t.Fatal(err)
			}
			if !result.DryRun || len(result.Actions) != 3 {
				t.Fatalf("result = %+v", result)
			}
			if result.Actions[0].Action != tc.board || result.Actions[1].Action != tc.view || result.Actions[2].Action != tc.newView {
				t.Fatalf("actions = %+v", result.Actions)
			}
			if repo.boardCreates != 0 || repo.boardUpdates != 0 || repo.viewCreates != 0 || repo.viewUpdates != 0 {
				t.Fatal("a dry run wrote data")
			}
		})
	}
}

func TestBoardImportRenameCreatesBoardAndViews(t *testing.T) {
	repo := newTransferRepo()
	repo.addBoard(testBoard("board-1", "eng", "Existing"))
	repo.addView(testView("view-1", "board-1", "owner-1", "Mine", "private", `{}`))
	svc := appboard.NewService(repo, nil, fakeWorkflows{}, &fakeEnforcer{allow: true})

	result, err := svc.Import(transferIdentityCtx(), "tenant-1", "owner-1", appboard.ImportInput{
		WorkspaceID: "workspace-1", Conflict: dboard.ConflictRename, Document: testDocument("eng"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.BoardID == "" || result.Renamed != 1 || result.Created != 2 {
		t.Fatalf("result = %+v", result)
	}
	created := repo.boards[result.BoardID]
	if created == nil || created.Key != "eng-import-1" || created.CreatedBy != "owner-1" {
		t.Fatalf("created board = %+v", created)
	}
	if repo.viewCreates != 2 {
		t.Fatalf("view creates = %d, want 2", repo.viewCreates)
	}
	names := map[string]bool{}
	for _, v := range repo.views {
		names[v.Name] = true
	}
	if !names["Mine"] || !names["New preset"] {
		t.Fatalf("view names = %v", names)
	}
}

func TestBoardImportReplaceUpdatesBoardAndView(t *testing.T) {
	repo := newTransferRepo()
	existing := testBoard("board-1", "eng", "Old name")
	repo.addBoard(existing)
	repo.addView(testView("view-1", "board-1", "owner-1", "Mine", "private", `{"old":true}`))
	doc := testDocument("eng")
	doc.SavedViews = doc.SavedViews[:1]
	doc.SavedViews[0].Config = json.RawMessage(`{"filters":{"text":"new"}}`)
	doc.SavedViews[0].Sharing = "workspace"
	svc := appboard.NewService(repo, nil, fakeWorkflows{}, &fakeEnforcer{allow: true})

	result, err := svc.Import(transferIdentityCtx(), "tenant-1", "owner-1", appboard.ImportInput{
		WorkspaceID: "workspace-1", Conflict: dboard.ConflictReplace, Document: doc,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.BoardID != "board-1" || result.Replaced != 2 {
		t.Fatalf("result = %+v", result)
	}
	if got := repo.boards["board-1"]; got.Name != "Imported board" || got.Key != "eng" {
		t.Fatalf("board after replace = %+v", got)
	}
	view := repo.views["view-1"]
	if string(view.Config) != `{"filters":{"text":"new"}}` || view.Sharing != "workspace" {
		t.Fatalf("view after replace = %+v", view)
	}
	if repo.viewCreates != 0 || repo.viewUpdates != 1 {
		t.Fatalf("view writes = create %d update %d", repo.viewCreates, repo.viewUpdates)
	}
}

func TestBoardImportVersionCases(t *testing.T) {
	cases := []struct {
		name       string
		format     string
		version    int
		dryRun     bool
		wantStatus string
		wantErr    bool
		wantWrite  bool
	}{
		{"legacy preview", dboard.LegacyTransferFormat, 0, true, dboard.TransferVersionOlder, false, false},
		{"older preview", dboard.TransferFormat, 1, true, dboard.TransferVersionOlder, false, false},
		{"older import upgrades", dboard.TransferFormat, 1, false, dboard.TransferVersionOlder, false, true},
		{"current", dboard.TransferFormat, dboard.CurrentTransferVersion, true, dboard.TransferVersionCurrent, false, false},
		{"newer preview warns", dboard.TransferFormat, dboard.CurrentTransferVersion + 1, true, dboard.TransferVersionNewer, false, false},
		{"newer import rejects", dboard.TransferFormat, dboard.CurrentTransferVersion + 1, false, "", true, false},
		{"incompatible version", dboard.TransferFormat, -1, true, "", true, false},
		{"unknown format", "other.board/v1", dboard.CurrentTransferVersion, true, "", true, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newTransferRepo()
			svc := appboard.NewService(repo, nil, fakeWorkflows{}, &fakeEnforcer{allow: true})
			doc := testDocument("versioned")
			doc.Format, doc.FormatVersion = tc.format, tc.version
			result, err := svc.Import(transferIdentityCtx(), "tenant-1", "owner-1", appboard.ImportInput{
				WorkspaceID: "workspace-1", Conflict: dboard.ConflictRename, DryRun: tc.dryRun, Document: doc,
			})
			if tc.wantErr {
				if err == nil || !apperrors.Is(err, apperrors.CodeValidation) {
					t.Fatalf("err = %v, want validation", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if !tc.wantErr && result.Version.Status != tc.wantStatus {
				t.Fatalf("version = %+v, want %s", result.Version, tc.wantStatus)
			}
			if !tc.wantErr && len(result.Version.Warnings) == 0 && tc.wantStatus != dboard.TransferVersionCurrent {
				t.Fatalf("version warning missing: %+v", result.Version)
			}
			if tc.wantWrite && repo.boardCreates != 1 {
				t.Fatalf("board creates = %d, want 1", repo.boardCreates)
			}
			if !tc.wantWrite && (repo.boardCreates != 0 || repo.viewCreates != 0) {
				t.Fatal("unexpected write")
			}
		})
	}
}

func TestBoardImportSkipWritesNothing(t *testing.T) {
	repo := newTransferRepo()
	repo.addBoard(testBoard("board-1", "eng", "Existing"))
	svc := appboard.NewService(repo, nil, fakeWorkflows{}, &fakeEnforcer{allow: true})

	result, err := svc.Import(transferIdentityCtx(), "tenant-1", "owner-1", appboard.ImportInput{
		WorkspaceID: "workspace-1", Conflict: dboard.ConflictSkip, Document: testDocument("eng"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.BoardID != "" || result.Skipped != 3 {
		t.Fatalf("result = %+v", result)
	}
	if repo.boardCreates != 0 || repo.boardUpdates != 0 || repo.viewCreates != 0 || repo.viewUpdates != 0 {
		t.Fatal("skip wrote data")
	}
}

func TestBoardImportValidatesTheDocument(t *testing.T) {
	repo := newTransferRepo()
	svc := appboard.NewService(repo, nil, fakeWorkflows{}, &fakeEnforcer{allow: true})
	cases := []struct {
		name     string
		patch    func(*dboard.TransferDocument)
		conflict string
	}{
		{"format", func(d *dboard.TransferDocument) { d.Format = "other" }, ""},
		{"workflow", func(d *dboard.TransferDocument) { d.Board.WorkflowKey = "" }, ""},
		{"column", func(d *dboard.TransferDocument) { d.Board.Columns[0].StateKeys = []string{"ghost"} }, ""},
		{"sharing", func(d *dboard.TransferDocument) { d.SavedViews[0].Sharing = "public" }, ""},
		{"conflict", func(d *dboard.TransferDocument) {}, "overwrite"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := testDocument("new-board")
			tc.patch(&doc)
			_, err := svc.Import(transferIdentityCtx(), "tenant-1", "owner-1", appboard.ImportInput{
				WorkspaceID: "workspace-1", Conflict: tc.conflict, Document: doc,
			})
			if !apperrors.Is(err, apperrors.CodeValidation) && !apperrors.Is(err, apperrors.CodeConfigurationInvalid) {
				t.Fatalf("err = %v, want validation/configuration error", err)
			}
			if repo.boardCreates != 0 || repo.viewCreates != 0 {
				t.Fatal("invalid import wrote data")
			}
		})
	}
}

package board_test

import (
	"context"
	"testing"

	appboard "github.com/kanbanos/platform/internal/application/board"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// fakeRepo embeds the Repository interface so only the methods a test needs
// must be implemented; calling anything else panics, which is what we want.
type fakeRepo struct {
	appboard.Repository
	existingByKey *dboard.BoardDefinition
	createCalls   int
	created       *dboard.BoardDefinition
}

func (f *fakeRepo) GetDefinitionByKey(_ context.Context, _, _, key string) (*dboard.BoardDefinition, error) {
	if f.existingByKey != nil && f.existingByKey.Key == key {
		return f.existingByKey, nil
	}
	return nil, apperrors.NotFound("board not found")
}

func (f *fakeRepo) CreateDefinition(_ context.Context, b *dboard.BoardDefinition) error {
	f.createCalls++
	f.created = b
	return nil
}

func (f *fakeRepo) GetDefinition(_ context.Context, _, boardID string) (*dboard.BoardDefinition, error) {
	if f.created != nil && f.created.ID == boardID {
		return f.created, nil
	}
	return nil, apperrors.NotFound("board not found")
}

type fakeWorkflows struct{}

func (fakeWorkflows) GetPublished(_ context.Context, _, key string) (*dworkflow.Definition, error) {
	return &dworkflow.Definition{
		Key:     key,
		Version: 1,
		Document: dworkflow.DefinitionDocument{
			InitialState: "todo",
			States: []dworkflow.State{
				{Key: "todo", Label: "To do"},
				{Key: "done", Label: "Done"},
			},
		},
	}, nil
}

type fakeEnforcer struct {
	allow      bool
	reason     string
	calls      int
	lastAction string
	lastType   string
	lastRes    dpolicy.Resource
}

func (f *fakeEnforcer) Authorize(_ context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision {
	f.calls++
	f.lastAction = action
	f.lastType = resourceType
	f.lastRes = res
	reason := f.reason
	if reason == "" {
		reason = "test decision"
	}
	return dpolicy.Decision{Allowed: f.allow, Reason: reason}
}

func identityCtx(actorType appctx.ActorType) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "identity-1", TenantID: "tenant-1", Type: actorType,
	})
}

func validInput() appboard.CreateInput {
	return appboard.CreateInput{
		WorkspaceID: "workspace-1",
		Key:         "eng_board",
		Name:        "Engineering Board",
		WorkflowKey: "software_dev",
		Columns: []dboard.Column{
			{Key: "todo", Label: "To do", StateKeys: []string{"todo"}},
		},
	}
}

func TestCreateHumanAdminAllowed(t *testing.T) {
	repo := &fakeRepo{}
	enf := &fakeEnforcer{allow: true}
	svc := appboard.NewService(repo, nil, fakeWorkflows{}, enf)

	b, err := svc.Create(identityCtx(appctx.ActorHuman), validInput())
	if err != nil {
		t.Fatalf("admin create: %v", err)
	}
	if b == nil || repo.createCalls != 1 {
		t.Fatalf("board not persisted: %+v calls=%d", b, repo.createCalls)
	}
	if enf.lastAction != dpolicy.ActionConfigure || enf.lastType != "board" {
		t.Fatalf("authorization call = %q on %q, want configure on board", enf.lastAction, enf.lastType)
	}
	if enf.lastRes.TenantID != "tenant-1" {
		t.Fatalf("resource tenant = %q, want tenant-1", enf.lastRes.TenantID)
	}
	if got := enf.lastRes.Attributes["workspace_id"]; got != "workspace-1" {
		t.Fatalf("resource workspace attribute = %v, want workspace-1", got)
	}
}

func TestCreateAgentAdminAllowed(t *testing.T) {
	repo := &fakeRepo{}
	enf := &fakeEnforcer{allow: true}
	svc := appboard.NewService(repo, nil, fakeWorkflows{}, enf)

	if _, err := svc.Create(identityCtx(appctx.ActorAgent), validInput()); err != nil {
		t.Fatalf("agent admin create: %v", err)
	}
	if repo.createCalls != 1 {
		t.Fatalf("agent admin board not persisted")
	}
}

func TestCreateDeniedByPolicy(t *testing.T) {
	repo := &fakeRepo{}
	enf := &fakeEnforcer{allow: false, reason: `no role or rule grants "configure" on board`}
	svc := appboard.NewService(repo, nil, fakeWorkflows{}, enf)

	_, err := svc.Create(identityCtx(appctx.ActorHuman), validInput())
	if err == nil {
		t.Fatal("non-admin create must be denied")
	}
	if !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("error = %v, want forbidden", err)
	}
	if repo.createCalls != 0 {
		t.Fatal("denied create must not persist a board")
	}
}

func TestCreateRequiresAuthentication(t *testing.T) {
	svc := appboard.NewService(&fakeRepo{}, nil, fakeWorkflows{}, &fakeEnforcer{allow: true})
	_, err := svc.Create(context.Background(), validInput())
	if !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("error = %v, want unauthorized", err)
	}
}

func TestCreateValidatesRequiredFields(t *testing.T) {
	svc := appboard.NewService(&fakeRepo{}, nil, fakeWorkflows{}, &fakeEnforcer{allow: true})
	cases := []struct {
		name  string
		patch func(*appboard.CreateInput)
	}{
		{"workspace", func(in *appboard.CreateInput) { in.WorkspaceID = "" }},
		{"key", func(in *appboard.CreateInput) { in.Key = "Not A Key" }},
		{"name", func(in *appboard.CreateInput) { in.Name = " " }},
		{"workflow", func(in *appboard.CreateInput) { in.WorkflowKey = "" }},
		{"column_state", func(in *appboard.CreateInput) { in.Columns[0].StateKeys = []string{"unknown"} }},
		{"default_view", func(in *appboard.CreateInput) {
			in.DefaultView = dboard.ViewCalendar
			in.AllowedViews = []dboard.ViewType{dboard.ViewKanban}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := validInput()
			tc.patch(&in)
			if _, err := svc.Create(identityCtx(appctx.ActorHuman), in); err == nil {
				t.Fatal("expected validation error")
			} else if !apperrors.Is(err, apperrors.CodeValidation) && !apperrors.Is(err, apperrors.CodeConfigurationInvalid) {
				t.Fatalf("error = %v, want validation/configuration error", err)
			}
		})
	}
}

func TestCreateDuplicateKeyConflict(t *testing.T) {
	repo := &fakeRepo{existingByKey: &dboard.BoardDefinition{ID: "board-1", Key: "eng_board"}}
	svc := appboard.NewService(repo, nil, fakeWorkflows{}, &fakeEnforcer{allow: true})

	_, err := svc.Create(identityCtx(appctx.ActorHuman), validInput())
	if !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("error = %v, want conflict", err)
	}
	if repo.createCalls != 0 {
		t.Fatal("duplicate key must not be persisted")
	}
}

// Ensure the service still satisfies the interfaces used by transports.
var _ appboard.Repository = (*fakeRepo)(nil)
var _ = pagination.PageRequest{}

func (*fakeEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}

package integration

import (
	"context"
	"testing"
	"time"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// Card templates are a workspace-scoped JSONB form; this exercises the real
// SQL: CRUD, the (tenant, workspace, name) uniqueness and the soft fields.
func TestCardTemplateRepoCRUDAndUniqueness(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewTaskRepo(store)
	now := time.Now().UTC().Truncate(time.Second)
	name := "Template " + id.NewID()[:8]

	template := &dtask.CardTemplate{
		ID: id.NewID(), TenantID: seedTenantID, WorkspaceID: seedWorkspaceID,
		Name: name, Description: "Describe the defect.", TypeKey: "task",
		Priority: dtask.PriorityHigh, RequiredFields: []string{"summary"},
		Checklist: []string{"Reproduce"}, DefaultLabels: []string{"bug"},
		DefaultAssigneeIDs: []string{"agent-1"}, Attributes: []byte(`{"summary":"x"}`),
		Active: true, CreatedBy: "test", CreatedAt: now, UpdatedAt: now,
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM card_templates WHERE id=$1::uuid`, template.ID)
	})
	if err := repo.CreateTemplate(ctx, template); err != nil {
		t.Fatalf("create template: %v", err)
	}

	got, err := repo.GetTemplate(ctx, seedTenantID, template.ID)
	if err != nil {
		t.Fatalf("get template: %v", err)
	}
	if got.Name != name || !got.Active || len(got.Checklist) != 1 || got.Priority != dtask.PriorityHigh {
		t.Fatalf("round trip = %+v", got)
	}

	list, err := repo.ListTemplates(ctx, seedTenantID, seedWorkspaceID, dpolicy.ReadScope{All: true})
	if err != nil {
		t.Fatalf("list templates: %v", err)
	}
	found := false
	for _, item := range list {
		if item.ID == template.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("template missing from list: %+v", list)
	}

	template.Name = name + " v2"
	template.Active = false
	template.UpdatedAt = now.Add(time.Minute)
	if err := repo.UpdateTemplate(ctx, template); err != nil {
		t.Fatalf("update template: %v", err)
	}
	if got, _ := repo.GetTemplate(ctx, seedTenantID, template.ID); got.Name != template.Name || got.Active {
		t.Fatalf("update not persisted: %+v", got)
	}

	duplicate := *template
	duplicate.ID = id.NewID()
	if err := repo.CreateTemplate(ctx, &duplicate); !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("duplicate name: err = %v, want conflict", err)
	}

	if err := repo.DeleteTemplate(ctx, seedTenantID, template.ID); err != nil {
		t.Fatalf("delete template: %v", err)
	}
	if _, err := repo.GetTemplate(ctx, seedTenantID, template.ID); err == nil {
		t.Fatal("deleted template is still readable")
	}
}

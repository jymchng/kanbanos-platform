package task_test

import (
	"context"
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

func catalogCtx() context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "u1", TenantID: "t1", Type: appctx.ActorHuman,
	})
}

func TestClassificationAndCatalog(t *testing.T) {
	f := newTaskFixture()
	f.repo.created = []*dtask.Task{{ID: "task-1", TenantID: "t1", Number: 1, Title: "Card"}}
	componentID := "c1000000-0000-4000-8000-000000000001"
	versionA := "d1000000-0000-4000-8000-000000000001"
	versionB := "d1000000-0000-4000-8000-000000000002"
	f.repo.components = []dtask.Component{{ID: componentID, TenantID: "t1", WorkspaceID: "w1", Key: "api", Name: "API"}}
	f.repo.versions = []dtask.Version{{ID: versionA, TenantID: "t1", WorkspaceID: "w1", Name: "1.0"}, {ID: versionB, TenantID: "t1", WorkspaceID: "w1", Name: "1.1"}}

	task, err := f.svc.SetClassification(catalogCtx(), "t1", "task-1", dtask.Classification{
		ComponentIDs: []string{componentID}, AffectsVersionIDs: []string{versionA}, FixVersionIDs: []string{versionB},
	})
	if err != nil {
		t.Fatalf("classify: %v", err)
	}
	if len(task.ComponentIDs) != 1 || task.ComponentIDs[0] != componentID || len(task.FixVersionIDs) != 1 {
		t.Errorf("task classification = %+v", task)
	}

	if _, err := f.svc.SetClassification(catalogCtx(), "t1", "task-1", dtask.Classification{
		ComponentIDs: []string{"c1000000-0000-4000-8000-000000000099"},
	}); err == nil {
		t.Error("unknown component must be rejected")
	}

	component, err := f.svc.CreateComponent(catalogCtx(), "t1", "w1", dtask.Component{Key: "web", Name: "Web"})
	if err != nil || component.ID == "" {
		t.Fatalf("create component = %+v, %v", component, err)
	}
	version, err := f.svc.CreateReleaseVersion(catalogCtx(), "t1", "w1", dtask.Version{Name: "2.0"})
	if err != nil || version.ID == "" {
		t.Fatalf("create version = %+v, %v", version, err)
	}
}

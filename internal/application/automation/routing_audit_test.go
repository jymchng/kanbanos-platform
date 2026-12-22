package automation_test

import (
	"context"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

func TestRoutingAuditOnlyWhenRoutingChanges(t *testing.T) {
	recipient := "a1000000-0000-4000-8000-000000000001"
	fallback := "a1000000-0000-4000-8000-000000000002"
	base := dautomation.ExecutionPolicy{
		AlertRouting:            []dautomation.AlertRoute{{Priorities: []string{"critical"}, Recipients: []string{recipient}}},
		AlertFallbackRecipients: []string{fallback},
	}
	repo := &fakeAutoRepo{enabled: []dautomation.Definition{{ID: "a1", TenantID: "t1", Name: "rule", Policy: base}}}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, &fakeExecutor{})
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "admin-1", TenantID: "t1", Type: appctx.ActorHuman,
	})
	input := appautomation.CreateInput{
		Name: "rule", Enabled: true,
		Trigger: dautomation.TriggerSpec{Type: dautomation.TriggerWorkflowTransition},
		Actions: []dautomation.Action{{Type: dautomation.ActionAddTag}},
		Policy:  &base,
	}

	if _, err := svc.Update(ctx, "t1", "a1", input); err != nil {
		t.Fatalf("unchanged update: %v", err)
	}
	if len(repo.routingAudits) != 0 {
		t.Fatalf("unchanged save recorded %d audit entries, want 0", len(repo.routingAudits))
	}

	changed := base
	changed.AlertRouting = []dautomation.AlertRoute{{Priorities: []string{"low"}, Recipients: []string{recipient}}}
	input.Policy = &changed
	if _, err := svc.Update(ctx, "t1", "a1", input); err != nil {
		t.Fatalf("changed update: %v", err)
	}
	if len(repo.routingAudits) != 1 {
		t.Fatalf("changed save recorded %d audit entries, want exactly 1", len(repo.routingAudits))
	}
	entry := repo.routingAudits[0]
	if entry.ActorID != "admin-1" || entry.ActorType != "human" {
		t.Errorf("actor = %s/%s, want admin-1/human", entry.ActorID, entry.ActorType)
	}
	if entry.Before.Equal(entry.After) {
		t.Error("before and after snapshots must differ")
	}
	if entry.After.Routing[0].Priorities[0] != "low" {
		t.Errorf("after routing = %+v, want the new rule", entry.After.Routing)
	}
}

func TestListRoutingAuditPassesFilterAndPage(t *testing.T) {
	repo := &fakeAutoRepo{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, &fakeExecutor{})
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "admin-1", TenantID: "t1", Type: appctx.ActorHuman,
	})

	page, err := svc.ListRoutingAudit(ctx, "t1", "a1", dautomation.RoutingAuditFilter{ActorID: "admin-1"},
		pagination.PageRequest{Limit: 5, Offset: 5})
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	if page.Limit != 5 || page.Offset != 5 {
		t.Errorf("page = %+v, want limit 5 offset 5", page)
	}
	if repo.lastAuditFilter.ActorID != "admin-1" || repo.lastAuditPage.Offset != 5 {
		t.Errorf("repo got filter %+v page %+v", repo.lastAuditFilter, repo.lastAuditPage)
	}
}

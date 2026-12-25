package automation_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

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
		Actions: []dautomation.Action{{Type: dautomation.ActionAddTag, Config: json.RawMessage(`{"tag_key":"bug"}`)}},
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

func TestRoutingAuditCSV(t *testing.T) {
	csv := string(appautomation.RoutingAuditCSV([]dautomation.RoutingAudit{{
		ID: "audit-1", TenantID: "t1", AutomationID: "a1", ActorID: "admin-1", ActorType: "human",
		Before: dautomation.RoutingSnapshot{Routing: []dautomation.AlertRoute{}, FallbackRecipients: []string{}},
		After: dautomation.RoutingSnapshot{
			Routing:            []dautomation.AlertRoute{{Priorities: []string{"critical"}, Recipients: []string{"r1"}}},
			FallbackRecipients: []string{"f1"},
		},
		ChangedAt: time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC),
	}}))
	for _, want := range []string{
		"id,tenant_id,automation_id,actor_id,actor_type,changed_at,before,after",
		"audit-1,t1,a1,admin-1,human,2026-03-04T05:06:07Z",
		`"critical"`,
		"f1",
	} {
		if !strings.Contains(csv, want) {
			t.Errorf("csv missing %q:\n%s", want, csv)
		}
	}
}

func TestExportRoutingAuditWalksPages(t *testing.T) {
	repo := &fakeAutoRepo{}
	for i := 0; i < 205; i++ {
		repo.routingAudits = append(repo.routingAudits, dautomation.RoutingAudit{ID: fmt.Sprintf("audit-%d", i)})
	}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, &fakeExecutor{})
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "admin-1", TenantID: "t1", Type: appctx.ActorHuman,
	})

	entries, err := svc.ExportRoutingAudit(ctx, "t1", "a1", dautomation.RoutingAuditFilter{}, 0)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if len(entries) != 205 {
		t.Fatalf("exported %d entries, want all 205", len(entries))
	}
	if repo.auditListCalls != 2 {
		t.Errorf("audit list calls = %d, want 2 pages of 200", repo.auditListCalls)
	}

	repo.auditListCalls = 0
	capped, err := svc.ExportRoutingAudit(ctx, "t1", "a1", dautomation.RoutingAuditFilter{}, 3)
	if err != nil {
		t.Fatalf("capped export: %v", err)
	}
	if len(capped) != 3 {
		t.Errorf("capped export = %d entries, want 3", len(capped))
	}
}

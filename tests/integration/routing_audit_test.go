package integration

import (
	"context"
	"testing"
	"time"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

func TestRoutingAuditRepositoryFiltersAndPaginates(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewAutomationRepo(store)
	automationID := id.NewID()
	now := time.Now().UTC().Truncate(time.Second)

	mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, created_by)
		VALUES ($1::uuid,$2::uuid,$3,'Audit fixture','{"type":"task_assigned"}'::jsonb,'test')`,
		automationID, seedTenantID, "audit-"+automationID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1::uuid`, automationID)
	})

	definition := &dautomation.Definition{
		ID: automationID, TenantID: seedTenantID, Key: "audit-" + automationID,
		Name: "Audit fixture", Enabled: true,
		Trigger: dautomation.TriggerSpec{Type: dautomation.TriggerTaskAssigned},
		Policy:  dautomation.ExecutionPolicy{}, UpdatedAt: now,
	}
	entry := func(actor string, at time.Time, priority string) *dautomation.RoutingAudit {
		return &dautomation.RoutingAudit{
			ID: id.NewID(), TenantID: seedTenantID, AutomationID: automationID,
			ActorID: actor, ActorType: "human",
			Before: dautomation.RoutingSnapshot{Routing: []dautomation.AlertRoute{}, FallbackRecipients: []string{}},
			After: dautomation.RoutingSnapshot{
				Routing:            []dautomation.AlertRoute{{Priorities: []string{priority}, Recipients: []string{"a1000000-0000-4000-8000-000000000001"}}},
				FallbackRecipients: []string{},
			},
			ChangedAt: at,
		}
	}
	if err := repo.UpdateDefinitionWithRoutingAudit(ctx, definition, entry("actor-1", now, "critical")); err != nil {
		t.Fatalf("first audited update: %v", err)
	}
	if err := repo.UpdateDefinitionWithRoutingAudit(ctx, definition, entry("actor-2", now.Add(time.Minute), "low")); err != nil {
		t.Fatalf("second audited update: %v", err)
	}

	from := now.Add(-time.Second)
	items, total, err := repo.ListRoutingAudit(ctx, seedTenantID, automationID,
		dautomation.RoutingAuditFilter{From: &from}, pagination.PageRequest{Limit: 1, Offset: 0})
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	if total != 2 || len(items) != 1 {
		t.Fatalf("total=%d items=%d, want 2 and one page item", total, len(items))
	}
	if items[0].ActorID != "actor-2" {
		t.Errorf("first page actor = %s, want newest actor-2", items[0].ActorID)
	}
	if items[0].After.Routing[0].Priorities[0] != "low" {
		t.Errorf("after snapshot = %+v", items[0].After)
	}

	items, total, err = repo.ListRoutingAudit(ctx, seedTenantID, automationID,
		dautomation.RoutingAuditFilter{ActorID: "actor-1"}, pagination.PageRequest{Limit: 10, Offset: 0})
	if err != nil {
		t.Fatalf("filtered list: %v", err)
	}
	if total != 1 || len(items) != 1 || items[0].ActorID != "actor-1" {
		t.Fatalf("filtered total=%d items=%+v, want only actor-1", total, items)
	}
}

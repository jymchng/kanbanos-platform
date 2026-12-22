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

func TestRoutingAuditRetentionKeepsLatestAndBoundary(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewAutomationRepo(store)
	tenant := seedTenantID
	cutoff := time.Now().UTC().Truncate(time.Second)

	create := func(key string) string {
		automationID := id.NewID()
		mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, created_by)
			VALUES ($1::uuid,$2::uuid,$3,'Retention fixture','{"type":"task_assigned"}'::jsonb,'test')`,
			automationID, tenant, key+"-"+automationID)
		t.Cleanup(func() {
			_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1::uuid`, automationID)
		})
		return automationID
	}
	add := func(automationID, actor string, at time.Time) {
		definition := &dautomation.Definition{
			ID: automationID, TenantID: tenant, Key: "k-" + automationID, Name: "Retention fixture",
			Enabled: true, Trigger: dautomation.TriggerSpec{Type: dautomation.TriggerTaskAssigned},
			UpdatedAt: at,
		}
		entry := &dautomation.RoutingAudit{
			ID: id.NewID(), TenantID: tenant, AutomationID: automationID,
			ActorID: actor, ActorType: "human", ChangedAt: at,
			Before: dautomation.RoutingSnapshot{Routing: []dautomation.AlertRoute{}, FallbackRecipients: []string{}},
			After:  dautomation.RoutingSnapshot{Routing: []dautomation.AlertRoute{{Priorities: []string{"low"}}}, FallbackRecipients: []string{}},
		}
		if err := repo.UpdateDefinitionWithRoutingAudit(ctx, definition, entry); err != nil {
			t.Fatalf("insert audit: %v", err)
		}
	}

	a := create("a")
	b := create("b")
	add(a, "actor-a", cutoff.Add(-2*time.Hour)) // older, not latest
	add(a, "actor-a", cutoff)                   // exactly on the boundary: changed_at < cutoff is false
	add(a, "actor-a", cutoff.Add(time.Hour))    // latest for a
	add(b, "actor-b", cutoff.Add(-3*time.Hour)) // oldest but the only entry for b

	deleted, err := repo.PruneRoutingAudit(ctx, cutoff, 100)
	if err != nil {
		t.Fatalf("prune: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want only the non-latest old entry", deleted)
	}
	remaining := func(automationID string) int64 {
		_, total, err := repo.ListRoutingAudit(ctx, tenant, automationID, dautomation.RoutingAuditFilter{}, pagination.PageRequest{Limit: 10})
		if err != nil {
			t.Fatalf("list: %v", err)
		}
		return total
	}
	if remaining(a) != 2 || remaining(b) != 1 {
		t.Fatalf("after first prune: a=%d b=%d, want 2 and 1 (boundary + latest kept)", remaining(a), remaining(b))
	}

	deleted, err = repo.PruneRoutingAudit(ctx, cutoff.Add(2*time.Hour), 100)
	if err != nil {
		t.Fatalf("second prune: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("second deleted = %d, want the now-non-latest boundary entry", deleted)
	}
	if remaining(a) != 1 || remaining(b) != 1 {
		t.Fatalf("after second prune: a=%d b=%d, want one latest entry each", remaining(a), remaining(b))
	}
}

func TestRoutingAuditListPagesByOffset(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewAutomationRepo(store)
	automationID := id.NewID()
	now := time.Now().UTC().Truncate(time.Second)
	mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, created_by)
		VALUES ($1::uuid,$2::uuid,$3,'Paging fixture','{"type":"task_assigned"}'::jsonb,'test')`,
		automationID, seedTenantID, "paging-"+automationID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1::uuid`, automationID)
	})
	definition := &dautomation.Definition{
		ID: automationID, TenantID: seedTenantID, Key: "paging-" + automationID, Name: "Paging fixture",
		Enabled: true, Trigger: dautomation.TriggerSpec{Type: dautomation.TriggerTaskAssigned}, UpdatedAt: now,
	}
	for i := 0; i < 3; i++ {
		entry := &dautomation.RoutingAudit{
			ID: id.NewID(), TenantID: seedTenantID, AutomationID: automationID,
			ActorID: "actor", ActorType: "human", ChangedAt: now.Add(time.Duration(i) * time.Minute),
			Before: dautomation.RoutingSnapshot{Routing: []dautomation.AlertRoute{}, FallbackRecipients: []string{}},
			After:  dautomation.RoutingSnapshot{Routing: []dautomation.AlertRoute{}, FallbackRecipients: []string{}},
		}
		if err := repo.UpdateDefinitionWithRoutingAudit(ctx, definition, entry); err != nil {
			t.Fatalf("insert audit %d: %v", i, err)
		}
	}
	seen := map[string]bool{}
	for offset := 0; offset < 3; offset++ {
		items, total, err := repo.ListRoutingAudit(ctx, seedTenantID, automationID, dautomation.RoutingAuditFilter{},
			pagination.PageRequest{Limit: 1, Offset: offset})
		if err != nil {
			t.Fatalf("page %d: %v", offset, err)
		}
		if total != 3 || len(items) != 1 {
			t.Fatalf("page %d total=%d len=%d, want 3 and 1", offset, total, len(items))
		}
		if seen[items[0].ID] {
			t.Fatalf("page %d repeated entry %s", offset, items[0].ID)
		}
		seen[items[0].ID] = true
	}
	if len(seen) != 3 {
		t.Fatalf("saw %d distinct entries, want 3", len(seen))
	}
}

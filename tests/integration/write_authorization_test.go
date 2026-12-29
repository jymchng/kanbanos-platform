package integration

import (
	"context"
	"testing"
	"time"

	appentity "github.com/kanbanos/platform/internal/application/entity"
	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	dtag "github.com/kanbanos/platform/internal/domain/tag"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// TestWriteAuthorizationAgainstDatabase checks what the unit tests fake: the
// seeded roles, node paths, and the lookups that place a tag target or a
// relationship. bob is a member of the tenant and carol a viewer.
func TestWriteAuthorizationAgainstDatabase(t *testing.T) {
	ctx, store := requireDatabase(t)
	const (
		bob       = "a1000000-0000-4000-8000-000000000002"
		carol     = "a1000000-0000-4000-8000-000000000003"
		workspace = "b0000000-0000-4000-8000-000000000001"
		schema    = "c0000000-0000-4000-8000-000000000001"
	)
	// The seeded tasks are below another team than teamNode.
	orgNode, teamNode := "d0000000-0000-4000-8000-000000000002", "d0000000-0000-4000-8000-000000000005"
	as := func(identity string) context.Context {
		return appctx.WithIdentity(ctx, appctx.IdentityContext{ID: identity, TenantID: seedTenantID, Type: appctx.ActorHuman})
	}
	forbidden := func(what string, err error) {
		t.Helper()
		if !apperrors.Is(err, apperrors.CodeForbidden) {
			t.Errorf("%s: err = %v, want forbidden", what, err)
		}
	}

	// dana is a member of the team node only, and of nothing else.
	dana := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name, status, created_at, updated_at)
		VALUES ($1, $2, 'human', $3, 'Dana', 'active', now(), now())`, dana, seedTenantID, "dana-"+dana)
	mustExec(ctx, t, store, `INSERT INTO memberships (id, tenant_id, workspace_id, identity_id, resource_type, resource_id, role_keys, created_at)
		VALUES ($1, $2, $3, $4, 'hierarchy_node', $5, '["member"]', now())`, id.NewID(), seedTenantID, workspace, dana, teamNode)
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = store.Exec(c, `DELETE FROM memberships WHERE identity_id=$1`, dana)
		_, _ = store.Exec(c, `DELETE FROM identities WHERE id=$1`, dana)
	})

	policy := apppolicy.NewService(postgres.NewPolicyRepo(store))
	nodes := apphierarchy.NewService(postgres.NewHierarchyRepo(store), policy, postgres.NewOutboxPublisher(store))
	entities := appentity.NewService(postgres.NewEntityRepo(store), policy)
	tagRepo := postgres.NewTagRepo(store)
	tags := apptag.NewService(tagRepo, policy, cardService(store, policy))

	department := apphierarchy.CreateNodeInput{
		WorkspaceID: workspace, SchemaID: schema, NodeTypeKey: "department", Name: "KOS-IMP-31", ParentID: &orgNode,
	}
	_, err := nodes.CreateNode(as(carol), seedTenantID, carol, department)
	forbidden("viewer creates a node", err)
	_, err = nodes.CreateNode(as(dana), seedTenantID, dana, department)
	forbidden("node member creates above its node", err)
	node, err := nodes.CreateNode(as(bob), seedTenantID, bob, department)
	if err != nil {
		t.Fatalf("member creates a node: %v", err)
	}
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = store.Exec(c, `DELETE FROM hierarchy_nodes WHERE id=$1`, node.ID)
	})
	name := "Renamed"
	_, err = nodes.UpdateNode(as(dana), seedTenantID, node.ID, apphierarchy.UpdateNodeInput{Name: &name})
	forbidden("node member edits outside its subtree", err)
	if _, err := nodes.UpdateNode(as(dana), seedTenantID, teamNode, apphierarchy.UpdateNodeInput{}); err != nil {
		t.Errorf("node member edits its node: %v", err)
	}

	// Entities: one inside dana's node, one outside, linked to each other.
	typeKey := "kos_imp_31_" + id.NewID()[:8]
	if _, err := entities.UpsertType(as(seedHumanID), appentity.EntityTypeInput{Key: typeKey, Name: "Doc"}); err != nil {
		t.Fatalf("tenant admin defines a type: %v", err)
	}
	newEntity := func(nodeID *string) *dentity.Entity {
		t.Helper()
		e, err := entities.CreateEntity(as(bob), appentity.EntityInput{WorkspaceID: workspace, TypeKey: typeKey, Title: "E", HierarchyNodeID: nodeID})
		if err != nil {
			t.Fatalf("member creates an entity: %v", err)
		}
		return e
	}
	inside, outside := newEntity(&teamNode), newEntity(&orgNode)
	rel, err := entities.CreateRelationship(as(bob), appentity.RelationshipInput{DefKey: "uses", SourceID: outside.ID, TargetID: inside.ID})
	if err != nil {
		t.Fatalf("member relates entities: %v", err)
	}
	forbidden("node member deletes a foreign relationship", entities.DeleteRelationship(as(dana), seedTenantID, rel.ID))
	if err := entities.DeleteRelationship(as(bob), seedTenantID, rel.ID); err != nil {
		t.Errorf("member deletes a relationship: %v", err)
	}

	// Tags on every kind of target, by scope and without an identity.
	tagKey := "kos_imp_31_" + id.NewID()[:8]
	if _, err := tags.UpsertTag(as(seedHumanID), apptag.UpsertTagInput{Key: tagKey, Name: "T"}); err != nil {
		t.Fatalf("tenant admin creates a tag: %v", err)
	}
	// The demo seed no longer ships placeholder cards, so make the task this
	// test tags instead of relying on seeded data.
	task := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title,
			workflow_key, workflow_version, state_key, creator_id, board_id, node_id)
		VALUES ($1, $2, $3,
			(SELECT coalesce(max(number), 0) + 1 FROM tasks WHERE workspace_id = $3),
			'task', 'Tag target', 'software_dev', 1, 'backlog', $4,
			'e0000000-0000-4000-8000-000000000001', 'd0000000-0000-4000-8000-000000000006')`,
		task, seedTenantID, workspace, seedHumanID)
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = store.Exec(c, `DELETE FROM domain_events WHERE aggregate_id=$1`, task)
		_, _ = store.Exec(c, `DELETE FROM tasks WHERE id=$1`, task)
	})
	for _, target := range []struct {
		kind   dtag.TargetType
		id     string
		inDana bool
	}{
		{dtag.TargetEntity, inside.ID, true},
		{dtag.TargetEntity, outside.ID, false},
		{dtag.TargetHierarchyNode, teamNode, true},
		{dtag.TargetHierarchyNode, node.ID, false},
		{dtag.TargetTask, task, false},
	} {
		kind := string(target.kind)
		forbidden("viewer tags "+kind, tags.TagTarget(as(carol), seedTenantID, tagKey, kind, target.id))
		who := dana
		if !target.inDana {
			forbidden("node member tags foreign "+kind, tags.TagTarget(as(dana), seedTenantID, tagKey, kind, target.id))
			who = bob
		}
		if err := tags.TagTarget(as(who), seedTenantID, tagKey, kind, target.id); err != nil {
			t.Errorf("tag %s: %v", kind, err)
		}
		forbidden("viewer untags "+kind, tags.UntagTarget(as(carol), seedTenantID, tagKey, kind, target.id))
		if err := tags.UntagTarget(as(who), seedTenantID, tagKey, kind, target.id); err != nil {
			t.Errorf("untag %s: %v", kind, err)
		}
	}
	// Tagging a card is an edit of it.
	if got := scalar[string](ctx, t, store, `SELECT concat_ws(' ', version, (SELECT string_agg(type || ' ' || actor_id, ',') FROM domain_events WHERE aggregate_id=t.id::text))
		FROM tasks t WHERE id=$1`, task); got != "3 task.updated "+bob+",task.updated "+bob {
		t.Errorf("card after tag and untag = %s, want version 3 and two updates by bob", got)
	}
	if err := tags.TagTarget(as(bob), seedTenantID, tagKey, string(dtag.TargetTask), id.NewID()); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("unknown task: err = %v, want not found", err)
	}
}

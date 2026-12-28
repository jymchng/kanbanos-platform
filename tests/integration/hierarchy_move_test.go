package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// nodeTree is a workspace with its own schema: folders that nest freely.
type nodeTree struct {
	ctx               context.Context // the platform itself
	store             *postgres.Store
	repo              *postgres.HierarchyRepo
	policy            *apppolicy.Service
	svc               *apphierarchy.Service
	workspace, schema string
}

func newNodeTree(t *testing.T) *nodeTree {
	ctx, store := requireDatabase(t)
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store))
	repo := postgres.NewHierarchyRepo(store)
	n := &nodeTree{ctx: seededCtx(ctx, id.NewID(), appctx.ActorSystem), store: store, repo: repo, policy: policy,
		svc: apphierarchy.NewService(repo, policy, postgres.NewOutboxPublisher(store)), workspace: id.NewID(), schema: id.NewID()}
	n.exec(t, `INSERT INTO workspaces (id, tenant_id, slug, name) VALUES ($1::uuid,$2,$1::text,'Node tree')`, n.workspace, seedTenantID)
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = store.Exec(clean, `DELETE FROM board_definitions WHERE workspace_id=$1`, n.workspace)
		_, _ = store.Exec(clean, `DELETE FROM hierarchy_nodes WHERE workspace_id=$1`, n.workspace)
		_, _ = store.Exec(clean, `DELETE FROM hierarchy_node_types WHERE schema_id=$1`, n.schema)
		_, _ = store.Exec(clean, `DELETE FROM hierarchy_relationship_rules WHERE schema_id=$1`, n.schema)
		_, _ = store.Exec(clean, `DELETE FROM workspaces WHERE id=$1`, n.workspace)
	})
	if err := repo.ReplaceSchemaArtifacts(ctx, seedTenantID, n.schema,
		[]dhierarchy.NodeType{{ID: id.NewID(), TenantID: seedTenantID, SchemaID: n.schema, Key: "folder", LabelSingular: "Folder",
			LabelPlural: "Folders", IsContainer: true, Active: true}},
		[]dhierarchy.RelationshipRule{{ID: id.NewID(), TenantID: seedTenantID, SchemaID: n.schema, ParentKey: "folder", ChildKey: "folder"}}); err != nil {
		t.Fatal(err)
	}
	return n
}

func (n *nodeTree) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := n.store.Exec(n.ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
}

// root stores a top-level folder; the schema allows folders only below others.
func (n *nodeTree) root(t *testing.T) string {
	t.Helper()
	nodeID := id.NewID()
	n.exec(t, `INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, name, path, created_by)
		VALUES ($1::uuid,$2,$3,$4,'folder','root','/'||$1::text||'/','test')`, nodeID, seedTenantID, n.workspace, n.schema)
	return nodeID
}

func (n *nodeTree) create(parent string) (string, error) {
	node, err := n.svc.CreateNode(n.ctx, seedTenantID, "test", apphierarchy.CreateNodeInput{
		WorkspaceID: n.workspace, SchemaID: n.schema, NodeTypeKey: "folder", ParentID: &parent, Name: "folder"})
	if err != nil {
		return "", err
	}
	return node.ID, nil
}

func (n *nodeTree) child(t *testing.T, parent string) string {
	t.Helper()
	nodeID, err := n.create(parent)
	if err != nil {
		t.Fatal(err)
	}
	return nodeID
}

func (n *nodeTree) move(nodeID, parent string, position *int) (*dhierarchy.MoveResult, error) {
	return n.svc.MoveNode(n.ctx, seedTenantID, nodeID, apphierarchy.MoveInput{NewParentID: &parent, Position: position})
}

// consistent walks parent_id from the roots and compares every stored path and
// depth. A node in a loop is not reached.
func (n *nodeTree) consistent(t *testing.T) {
	t.Helper()
	var total, reached, wrong int
	rows, err := n.store.Query(n.ctx, `
		WITH RECURSIVE tree AS (
			SELECT id, path, depth, '/'||id::text||'/' AS want, 0 AS level FROM hierarchy_nodes WHERE workspace_id=$1 AND parent_id IS NULL
			UNION ALL
			SELECT c.id, c.path, c.depth, tree.want||c.id::text||'/', tree.level+1
			FROM hierarchy_nodes c JOIN tree ON c.parent_id=tree.id)
		SELECT (SELECT count(*) FROM hierarchy_nodes WHERE workspace_id=$1), count(*),
			count(*) FILTER (WHERE path<>want OR depth<>level) FROM tree`, n.workspace)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pgx.ForEachRow(rows, []any{&total, &reached, &wrong}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if reached != total || wrong != 0 {
		t.Errorf("%d nodes, %d reachable from a root, %d with a wrong path or depth", total, reached, wrong)
	}
}

func (n *nodeTree) children(t *testing.T, parent string) []string {
	t.Helper()
	nodes, err := n.svc.ListChildren(n.ctx, seedTenantID, parent, false)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, node := range nodes {
		out = append(out, node.ID)
	}
	return out
}

func TestNodeMovesWithItsSubtree(t *testing.T) {
	n := newNodeTree(t)
	root := n.root(t)
	left, right := n.child(t, root), n.child(t, root)
	first, second := n.child(t, right), n.child(t, right)
	node := n.child(t, left)
	stays := n.child(t, left)
	child := n.child(t, node)
	grandchild, archived := n.child(t, child), n.child(t, child)
	if err := n.svc.ArchiveNode(n.ctx, seedTenantID, archived); err != nil {
		t.Fatal(err)
	}
	wantChildren := func(parent string, want ...string) {
		t.Helper()
		if got := n.children(t, parent); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("children = %v, want %v", got, want)
		}
	}

	// One level deeper, and last among its new siblings.
	result, err := n.move(node, second, nil)
	if err != nil {
		t.Fatalf("move: %v", err)
	}
	if want := "/" + root + "/" + right + "/" + second + "/" + node + "/"; result.NewPath != want || result.NewDepth != 3 {
		t.Errorf("result = %+v, want path %s and depth 3", result, want)
	}
	n.consistent(t)
	wantChildren(left, stays)
	wantChildren(second, node)
	descendants, err := n.svc.Descendants(n.ctx, seedTenantID, second, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range descendants {
		got = append(got, d.ID)
	}
	if want := []string{node, child, grandchild}; fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("descendants = %v, want %v", got, want)
	}

	// Next to siblings: last without a position, elsewhere with one.
	if _, err := n.move(node, right, nil); err != nil {
		t.Fatal(err)
	}
	wantChildren(right, first, second, node)
	before := -1
	if _, err := n.move(node, right, &before); err != nil {
		t.Fatal(err)
	}
	wantChildren(right, node, first, second)
	n.consistent(t)

	// Nothing moves below itself, or below an archived node.
	for name, target := range map[string]string{"itself": right, "itself in capitals": strings.ToUpper(right), "a child": node, "a descendant": grandchild} {
		for _, moving := range []string{right, strings.ToUpper(right)} {
			if _, err := n.move(moving, target, nil); !apperrors.Is(err, apperrors.CodeConflict) {
				t.Errorf("move below %s: %v, want a conflict", name, err)
			}
		}
	}
	if _, err := n.move(stays, archived, nil); !apperrors.Is(err, apperrors.CodeConflict) {
		t.Errorf("move below an archived node: %v, want a conflict", err)
	}
	n.consistent(t)
}

// Each of the two moves is fine alone; together they would cut both nodes off
// the tree in a loop.
func TestConcurrentNodeMovesMakeNoLoop(t *testing.T) {
	n := newNodeTree(t)
	root := n.root(t)
	for range 15 {
		a, b := n.child(t, root), n.child(t, root)
		var errs [2]error
		together(func() { _, errs[0] = n.move(a, b, nil) }, func() { _, errs[1] = n.move(b, a, nil) })
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("results = %v, want exactly one move to succeed", errs)
		}
	}
	n.consistent(t)
}

// A node created below a node that is being moved must end up at its new place.
func TestCreateDuringMoveFollowsTheParent(t *testing.T) {
	n := newNodeTree(t)
	root := n.root(t)
	left, right := n.child(t, root), n.child(t, root)
	node := n.child(t, left)
	for i := range 30 {
		target := []string{right, left}[i%2]
		var moveErr, createErr error
		together(func() { _, moveErr = n.move(node, target, nil) }, func() { _, createErr = n.create(node) })
		if moveErr != nil || createErr != nil {
			t.Fatal(moveErr, createErr)
		}
	}
	n.consistent(t)
}

func together(fns ...func()) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, fn := range fns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			fn()
		}()
	}
	close(start)
	wg.Wait()
}

// Roles, and the board the node owns, follow the move at once.
func TestPermissionsFollowAMovedNode(t *testing.T) {
	n := newNodeTree(t)
	root := n.root(t)
	from, to := n.child(t, root), n.child(t, root)
	node := n.child(t, from)
	child := n.child(t, node)
	boardID := id.NewID()
	n.exec(t, `INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, workflow_key, owner_node_id, created_by)
		VALUES ($1,$2,$3,'moved_board','Moved board','software_dev',$4,'test')`, boardID, seedTenantID, n.workspace, node)

	member := func(nodeID string) context.Context {
		who := id.NewID()
		n.exec(t, `INSERT INTO identities (id, tenant_id, type, display_name) VALUES ($1,$2,'human','Node member')`, who, seedTenantID)
		t.Cleanup(func() { _, _ = n.store.Exec(context.Background(), `DELETE FROM identities WHERE id=$1`, who) })
		n.exec(t, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, resource_id, role_keys)
			VALUES ($1,$2,$3,'tenant',NULL,'["viewer"]'), ($4,$2,$3,'hierarchy_node',$5,'["member"]')`,
			id.NewID(), seedTenantID, who, id.NewID(), nodeID)
		return seededCtx(n.ctx, who, appctx.ActorHuman)
	}
	oldParent, newParent := member(from), member(to)
	check := func(when string, oldWant, newWant bool) {
		t.Helper()
		card := func(node, board *string) dpolicy.Resource {
			return dpolicy.Resource{Type: "task", TenantID: seedTenantID, NodeID: node, BoardID: board, AnyMembership: true,
				Attributes: map[string]any{"workspace_id": n.workspace}}
		}
		for place, res := range map[string]dpolicy.Resource{
			"the node": card(&node, nil), "its child": card(&child, nil), "its board": card(nil, &boardID),
		} {
			if got := n.policy.Authorize(oldParent, "edit", "task", res).Allowed; got != oldWant {
				t.Errorf("%s: role on the old parent on %s = %v, want %v", when, place, got, oldWant)
			}
			if got := n.policy.Authorize(newParent, "edit", "task", res).Allowed; got != newWant {
				t.Errorf("%s: role on the new parent on %s = %v, want %v", when, place, got, newWant)
			}
		}
	}
	check("before", true, false)
	if _, err := n.move(node, to, nil); err != nil {
		t.Fatalf("move: %v", err)
	}
	check("after", false, true)
}

// Every statement of the hierarchy repository, on a real database.
func TestHierarchyRepositoryStatements(t *testing.T) {
	n := newNodeTree(t)
	ctx, repo := n.ctx, n.repo
	root := n.root(t)
	node := n.child(t, root)
	ok := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	count := func(name string, got, want int, err error) {
		t.Helper()
		if err != nil || got != want {
			t.Errorf("%s: %d rows, %v; want %d", name, got, err, want)
		}
	}
	types, err := repo.ListNodeTypes(ctx, seedTenantID, n.schema)
	count("ListNodeTypes", len(types), 1, err)
	_, err = repo.GetNodeType(ctx, seedTenantID, n.schema, "folder")
	ok("GetNodeType", err)
	rules, err := repo.ListRelationshipRules(ctx, seedTenantID, n.schema)
	count("ListRelationshipRules", len(rules), 1, err)
	stored, err := repo.GetNode(ctx, seedTenantID, node)
	if err != nil {
		t.Fatalf("GetNode: %v", err)
	}
	stored.Name, stored.Metadata = "100% done_now", json.RawMessage(`{"a":1}`)
	ok("UpdateNodeMeta", repo.UpdateNodeMeta(ctx, stored))
	ok("ArchiveNode", repo.ArchiveNode(ctx, seedTenantID, node, time.Now()))
	list, err := repo.ListChildren(ctx, seedTenantID, root, false, dpolicy.ReadScope{All: true})
	count("ListChildren", len(list), 0, err)
	list, err = repo.ListChildren(ctx, seedTenantID, root, true, dpolicy.ReadScope{All: true})
	count("ListChildren with archived", len(list), 1, err)
	ok("RestoreNode", repo.RestoreNode(ctx, seedTenantID, node))
	list, err = repo.DescendantsByPath(ctx, seedTenantID, "/"+root+"/", 10)
	count("DescendantsByPath", len(list), 1, err)
	list, err = repo.NodesByIDs(ctx, seedTenantID, []string{root, node})
	count("NodesByIDs", len(list), 2, err)
	byType, err := repo.CountChildren(ctx, seedTenantID, root)
	count("CountChildren", byType["folder"], 1, err)
	page := pagination.PageRequest{Limit: 10}
	for query, want := range map[string]int{"": 2, "DONE": 1, "100%": 1, "0%d": 0, "done_": 1, "don_": 0, `\`: 0} {
		found, total, err := repo.SearchNodes(ctx, seedTenantID, n.workspace, query, []string{"folder"}, dpolicy.ReadScope{All: true}, page)
		count(fmt.Sprintf("SearchNodes %q", query), len(found), want, err)
		count(fmt.Sprintf("SearchNodes %q total", query), int(total), want, err)
	}
	rel := dhierarchy.NodeRelationship{ID: id.NewID(), TenantID: seedTenantID, FromNodeID: root, ToNodeID: node, RelType: "references", CreatedBy: "test", CreatedAt: time.Now()}
	ok("AddNodeRelationship", repo.AddNodeRelationship(ctx, rel))
	rels, err := repo.ListNodeRelationships(ctx, seedTenantID, node)
	count("ListNodeRelationships", len(rels), 1, err)
	ok("DeleteNodeRelationship", repo.DeleteNodeRelationship(ctx, seedTenantID, rel.ID))

	// A missing row is NotFound; a failing statement is not reported as one.
	stopped, stop := context.WithCancel(ctx)
	stop()
	for name, write := range map[string]func(context.Context) error{
		"UpdateNodeMeta": func(ctx context.Context) error {
			return repo.UpdateNodeMeta(ctx, &dhierarchy.Node{ID: id.NewID(), TenantID: seedTenantID})
		},
		"ArchiveNode":            func(ctx context.Context) error { return repo.ArchiveNode(ctx, seedTenantID, id.NewID(), time.Now()) },
		"RestoreNode":            func(ctx context.Context) error { return repo.RestoreNode(ctx, seedTenantID, id.NewID()) },
		"DeleteNodeRelationship": func(ctx context.Context) error { return repo.DeleteNodeRelationship(ctx, seedTenantID, id.NewID()) },
		"MoveSubtree": func(ctx context.Context) error {
			return repo.MoveSubtree(ctx, seedTenantID, id.NewID(), nil, "/x/", "/y/", 0)
		},
	} {
		if err := write(ctx); !apperrors.Is(err, apperrors.CodeNotFound) {
			t.Errorf("%s of a missing row: %v, want not found", name, err)
		}
		if err := write(stopped); err == nil || apperrors.Is(err, apperrors.CodeNotFound) {
			t.Errorf("%s with a failing statement: %v, want another error", name, err)
		}
	}
}

// The move and its event are committed together, or not at all.
func TestNodeMoveAndItsEventAreOneTransaction(t *testing.T) {
	n := newNodeTree(t)
	root := n.root(t)
	from, to := n.child(t, root), n.child(t, root)
	node := n.child(t, from)
	t.Cleanup(func() {
		_, _ = n.store.Exec(context.Background(), `DELETE FROM domain_events WHERE workspace_id=$1`, n.workspace)
	})
	events := func() (payloads []string) {
		rows, err := n.store.Query(n.ctx, `SELECT payload::text FROM domain_events
			WHERE type='hierarchy.node.moved' AND aggregate_id=$1 AND workspace_id=$2 ORDER BY seq`, node, n.workspace)
		if err == nil {
			payloads, err = pgx.CollectRows(rows, pgx.RowTo[string])
		}
		if err != nil {
			t.Fatal(err)
		}
		return payloads
	}

	failing := apphierarchy.NewService(n.repo, n.policy, afterPublish{postgres.NewOutboxPublisher(n.store)})
	if _, err := failing.MoveNode(n.ctx, seedTenantID, node, apphierarchy.MoveInput{NewParentID: &to}); err == nil {
		t.Fatal("the move succeeded without its event")
	}
	if got := events(); len(got) != 0 || fmt.Sprint(n.children(t, from)) != fmt.Sprint([]string{node}) {
		t.Errorf("after a failure: events = %v, children of the old parent = %v", got, n.children(t, from))
	}
	if _, err := n.move(node, to, nil); err != nil {
		t.Fatal(err)
	}
	want := fmt.Sprintf(`{"new_parent_id": %q, "old_parent_id": %q}`, to, from)
	if got := events(); len(got) != 1 || got[0] != want {
		t.Errorf("events = %v, want %s", got, want)
	}
}

// afterPublish stores the event and then fails.
type afterPublish struct{ next *postgres.OutboxPublisher }

func (p afterPublish) Publish(ctx context.Context, evt devent.Event) error {
	if err := p.next.Publish(ctx, evt); err != nil {
		return err
	}
	return apperrors.Internal("stopped after the event")
}

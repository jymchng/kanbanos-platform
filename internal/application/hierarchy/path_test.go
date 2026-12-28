package hierarchy_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// fakeHierarchyRepo is a minimal in-memory implementation of the hierarchy
// Repository interface, used to exercise path construction and reparenting
// logic through the exported service API.
type fakeHierarchyRepo struct {
	types map[string]dhierarchy.NodeType
	nodes map[string]*dhierarchy.Node
	rules []dhierarchy.RelationshipRule
	moved *moveCall
	moves int
}

type moveCall struct {
	nodeID      string
	newParentID *string
	oldPath     string
	newPath     string
	depthDelta  int
}

func (f *fakeHierarchyRepo) ReplaceSchemaArtifacts(context.Context, string, string, []dhierarchy.NodeType, []dhierarchy.RelationshipRule) error {
	return nil
}
func (f *fakeHierarchyRepo) ListNodeTypes(context.Context, string, string) ([]dhierarchy.NodeType, error) {
	out := []dhierarchy.NodeType{}
	for _, t := range f.types {
		out = append(out, t)
	}
	return out, nil
}
func (f *fakeHierarchyRepo) GetNodeType(_ context.Context, _, _, key string) (*dhierarchy.NodeType, error) {
	t, ok := f.types[key]
	if !ok {
		return nil, apperrors.NotFound("node type %q not found", key)
	}
	return &t, nil
}
func (f *fakeHierarchyRepo) ListRelationshipRules(context.Context, string, string) ([]dhierarchy.RelationshipRule, error) {
	return f.rules, nil
}
func (f *fakeHierarchyRepo) CreateNode(_ context.Context, n *dhierarchy.Node) error {
	cp := *n
	f.nodes[n.ID] = &cp
	return nil
}
func (f *fakeHierarchyRepo) GetNode(_ context.Context, _, nodeID string) (*dhierarchy.Node, error) {
	n, ok := f.nodes[nodeID]
	if !ok {
		return nil, apperrors.NotFound("node %q not found", nodeID)
	}
	cp := *n
	return &cp, nil
}
func (f *fakeHierarchyRepo) UpdateNodeMeta(context.Context, *dhierarchy.Node) error {
	return nil
}
func (f *fakeHierarchyRepo) ArchiveNode(context.Context, string, string, time.Time) error {
	return nil
}
func (f *fakeHierarchyRepo) RestoreNode(context.Context, string, string) error { return nil }
func (f *fakeHierarchyRepo) InTreeTx(ctx context.Context, _ string, fn func(context.Context) error) error {
	return fn(ctx)
}
func (f *fakeHierarchyRepo) SetNodePosition(context.Context, string, string, *int) error { return nil }
func (f *fakeHierarchyRepo) MoveSubtree(_ context.Context, _, nodeID string, newParentID *string, oldPath, newPath string, depthDelta int) error {
	f.moves++
	f.moved = &moveCall{nodeID: nodeID, newParentID: newParentID, oldPath: oldPath, newPath: newPath, depthDelta: depthDelta}
	return nil
}
func (f *fakeHierarchyRepo) ListChildren(context.Context, string, string, bool, dpolicy.ReadScope) ([]dhierarchy.Node, error) {
	return []dhierarchy.Node{}, nil
}
func (f *fakeHierarchyRepo) DescendantsByPath(context.Context, string, string, int) ([]dhierarchy.Node, error) {
	return []dhierarchy.Node{}, nil
}
func (f *fakeHierarchyRepo) NodesByIDs(_ context.Context, _ string, ids []string) ([]dhierarchy.Node, error) {
	// Deliberately return in reverse order to exercise orderAlongPath.
	out := make([]dhierarchy.Node, 0, len(ids))
	for i := len(ids) - 1; i >= 0; i-- {
		if n, ok := f.nodes[ids[i]]; ok {
			out = append(out, *n)
		}
	}
	return out, nil
}
func (f *fakeHierarchyRepo) SearchNodes(context.Context, string, string, string, []string, dpolicy.ReadScope, pagination.PageRequest) ([]dhierarchy.Node, int64, error) {
	return []dhierarchy.Node{*f.nodes["f1"], *f.nodes["g3"]}, 2, nil
}
func (f *fakeHierarchyRepo) CountChildren(context.Context, string, string) (map[string]int, error) {
	return map[string]int{}, nil
}
func (f *fakeHierarchyRepo) AddNodeRelationship(context.Context, dhierarchy.NodeRelationship) error {
	return nil
}
func (f *fakeHierarchyRepo) ListNodeRelationships(context.Context, string, string) ([]dhierarchy.NodeRelationship, error) {
	return []dhierarchy.NodeRelationship{}, nil
}
func (f *fakeHierarchyRepo) DeleteNodeRelationship(context.Context, string, string) error {
	return nil
}

func newNode(id, typeKey, path string, depth int, parentID *string) dhierarchy.Node {
	archived := false
	_ = archived
	n := dhierarchy.Node{
		ID:          id,
		TenantID:    "t1",
		WorkspaceID: "w1",
		SchemaID:    "schema1",
		NodeTypeKey: typeKey,
		Name:        "node-" + id,
		Path:        path,
		Depth:       depth,
	}
	if parentID != nil {
		p := *parentID
		n.ParentID = &p
	}
	return n
}

func ptr(s string) *string { return &s }

func newHierarchyFixture() (*fakeHierarchyRepo, *apphierarchy.Service) {
	repo := &fakeHierarchyRepo{
		types: map[string]dhierarchy.NodeType{
			"federation": {Key: "federation", IsContainer: true, Active: true},
			"project":    {Key: "project", IsContainer: true, Active: true},
			"board":      {Key: "board", IsBoard: true, Active: true},
		},
		nodes: map[string]*dhierarchy.Node{},
		rules: []dhierarchy.RelationshipRule{
			{ParentKey: "federation", ChildKey: "project"},
			{ParentKey: "project", ChildKey: "board"},
		},
	}
	f1 := newNode("f1", "federation", "f1/", 0, nil)
	p1 := newNode("p1", "project", "f1/p1/", 1, ptr("f1"))
	p2 := newNode("p2", "project", "f1/p2/", 1, ptr("f1"))
	f2 := newNode("f2", "federation", "f1/p2/f2/", 2, ptr("p2"))
	b1 := newNode("b1", "board", "f1/p1/b1/", 2, ptr("p1"))
	b2 := newNode("b2", "board", "f1/p1/b2/", 2, ptr("p1"))
	g3 := newNode("g3", "project", "f1/p2/g3/", 2, ptr("p2"))
	for _, n := range []dhierarchy.Node{f1, p1, p2, f2, b1, b2, g3} {
		cp := n
		repo.nodes[n.ID] = &cp
	}
	return repo, apphierarchy.NewService(repo, policytest.New(nil), &recordedEvents{})
}

// The hierarchy package computes node paths internally (splitPath,
// orderAlongPath, nodePathRoot are unexported); these tests cover that
// behavior exclusively through the exported service API.

func TestMoveNodeUnderParentRewritesPath(t *testing.T) {
	repo, svc := newHierarchyFixture()
	res, err := svc.MoveNode(context.Background(), "t1", "b1", apphierarchy.MoveInput{NewParentID: ptr("p2")})
	if err != nil {
		t.Fatalf("MoveNode failed: %v", err)
	}
	if res.NewPath != "f1/p2/b1/" {
		t.Errorf("new path = %q, want f1/p2/b1/", res.NewPath)
	}
	if res.NewDepth != 2 {
		t.Errorf("new depth = %d, want 2", res.NewDepth)
	}
	if res.MovedNodeIDs != 1 {
		t.Errorf("moved node ids = %d, want 1", res.MovedNodeIDs)
	}
	if repo.moved == nil {
		t.Fatalf("MoveSubtree was not invoked")
	}
	if repo.moved.nodeID != "b1" || repo.moved.oldPath != "f1/p1/b1/" || repo.moved.newPath != "f1/p2/b1/" {
		t.Errorf("unexpected MoveSubtree args: %+v", repo.moved)
	}
	if repo.moved.depthDelta != 0 {
		t.Errorf("depth delta = %d, want 0", repo.moved.depthDelta)
	}
}

func TestMoveNodeToRootUsesRootPath(t *testing.T) {
	repo, svc := newHierarchyFixture()
	res, err := svc.MoveNode(context.Background(), "t1", "f2", apphierarchy.MoveInput{}) // nil parent -> root
	if err != nil {
		t.Fatalf("MoveNode to root failed: %v", err)
	}
	if res.NewPath != "f2/" {
		t.Errorf("root path = %q, want f2/", res.NewPath)
	}
	if res.NewDepth != 0 {
		t.Errorf("root depth = %d, want 0", res.NewDepth)
	}
	if repo.moved == nil || repo.moved.newParentID != nil {
		t.Fatalf("root move must pass nil parent to MoveSubtree: %+v", repo.moved)
	}
	if repo.moved.oldPath != "f1/p2/f2/" || repo.moved.newPath != "f2/" || repo.moved.depthDelta != -2 {
		t.Errorf("unexpected MoveSubtree args: %+v", repo.moved)
	}
}

func TestMoveNodeToSamePlaceIsNoop(t *testing.T) {
	repo, svc := newHierarchyFixture()
	res, err := svc.MoveNode(context.Background(), "t1", "p2", apphierarchy.MoveInput{NewParentID: ptr("f1")})
	if err != nil {
		t.Fatalf("MoveNode failed: %v", err)
	}
	if res.MovedNodeIDs != 0 {
		t.Errorf("no-op move reported %d moved nodes, want 0", res.MovedNodeIDs)
	}
	if res.NewPath != "f1/p2/" || res.NewDepth != 1 {
		t.Errorf("no-op move must report the current path/depth: %+v", res)
	}
	if repo.moves != 0 {
		t.Fatalf("MoveSubtree must not be called for a no-op move")
	}
}

func TestMoveNodeRejectsOwnDescendant(t *testing.T) {
	_, svc := newHierarchyFixture()
	// f1 cannot become a child of b1 (inside f1's own subtree).
	_, err := svc.MoveNode(context.Background(), "t1", "f1", apphierarchy.MoveInput{NewParentID: ptr("b1")})
	if !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("expected conflict for move under own descendant, got %v", err)
	}
}

func TestMoveNodeRejectsSelfParent(t *testing.T) {
	_, svc := newHierarchyFixture()
	_, err := svc.MoveNode(context.Background(), "t1", "p1", apphierarchy.MoveInput{NewParentID: ptr("p1")})
	if !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("expected conflict for self parent, got %v", err)
	}
}

func TestMoveNodeRejectsArchivedNode(t *testing.T) {
	repo, svc := newHierarchyFixture()
	now := time.Now()
	n := repo.nodes["b1"]
	n.ArchivedAt = &now
	_, err := svc.MoveNode(context.Background(), "t1", "b1", apphierarchy.MoveInput{NewParentID: ptr("p2")})
	if !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("expected conflict for archived node, got %v", err)
	}
}

func TestMoveNodeToRootDeniedForChildTypes(t *testing.T) {
	_, svc := newHierarchyFixture()
	// Boards require a project parent per the relationship rules.
	_, err := svc.MoveNode(context.Background(), "t1", "b1", apphierarchy.MoveInput{})
	if !apperrors.Is(err, apperrors.CodeConfigurationInvalid) {
		t.Fatalf("expected configuration error for root move of child type, got %v", err)
	}
	if err != nil && !strings.Contains(err.Error(), "board") {
		t.Errorf("error should name the node type, got %v", err)
	}
}

func TestMoveNodeRejectsNonContainerParent(t *testing.T) {
	_, svc := newHierarchyFixture()
	// Boards are not containers, so b1 cannot be moved under b2.
	_, err := svc.MoveNode(context.Background(), "t1", "b1", apphierarchy.MoveInput{NewParentID: ptr("b2")})
	if !apperrors.Is(err, apperrors.CodeConfigurationInvalid) {
		t.Fatalf("expected configuration error for non-container parent, got %v", err)
	}
	if err != nil && !strings.Contains(err.Error(), "cannot contain children") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestSearchNamesThePath(t *testing.T) {
	repo, svc := newHierarchyFixture()
	page, err := svc.Search(context.Background(), "t1", "", "", nil, pagination.PageRequest{})
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if got := page.Items[0].PathNames; len(got) != 0 {
		t.Errorf("a root has no path names, got %v", got)
	}
	want := []string{repo.nodes["f1"].Name, repo.nodes["p2"].Name}
	if got := page.Items[1].PathNames; !slices.Equal(got, want) {
		t.Errorf("path names = %v, want %v", got, want)
	}

	// Data from before the check can have a parent in another workspace.
	foreign := repo.nodes["f1"]
	foreign.WorkspaceID = "w2"
	repo.nodes["f1"] = foreign
	page, err = svc.Search(context.Background(), "t1", "", "", nil, pagination.PageRequest{})
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if got := page.Items[1].PathNames; !slices.Equal(got, want[1:]) {
		t.Errorf("path names = %v, want %v without the node of the other workspace", got, want[1:])
	}
}

func TestAncestorsReturnsPathOrder(t *testing.T) {
	_, svc := newHierarchyFixture()
	// NodesByIDs returns in reverse order; the service must reorder along
	// the materialized path (orderAlongPath behavior).
	ancestors, err := svc.Ancestors(context.Background(), "t1", "g3")
	if err != nil {
		t.Fatalf("Ancestors failed: %v", err)
	}
	if len(ancestors) != 2 {
		t.Fatalf("expected 2 ancestors, got %d: %+v", len(ancestors), ancestors)
	}
	if ancestors[0].ID != "f1" || ancestors[1].ID != "p2" {
		t.Fatalf("ancestors not ordered along path: %s, %s", ancestors[0].ID, ancestors[1].ID)
	}

	root, err := svc.Ancestors(context.Background(), "t1", "f1")
	if err != nil {
		t.Fatalf("Ancestors(root) failed: %v", err)
	}
	if len(root) != 0 {
		t.Fatalf("root node must have no ancestors, got %+v", root)
	}
}

func TestCreateNodeComputesMaterializedPath(t *testing.T) {
	repo, svc := newHierarchyFixture()
	ctx := context.Background()

	// Child of p2: path must extend the parent's path, depth parent+1.
	child, err := svc.CreateNode(ctx, "t1", "alice", apphierarchy.CreateNodeInput{
		WorkspaceID: "w1", SchemaID: "schema1", NodeTypeKey: "board",
		ParentID: ptr("p2"), Name: "New Board",
	})
	if err != nil {
		t.Fatalf("CreateNode failed: %v", err)
	}
	if child.Path != "f1/p2/"+child.ID+"/" {
		t.Errorf("child path = %q, want f1/p2/<id>/", child.Path)
	}
	if child.Depth != 2 {
		t.Errorf("child depth = %d, want 2", child.Depth)
	}
	if child.ParentID == nil || *child.ParentID != "p2" {
		t.Errorf("child parent not recorded: %+v", child.ParentID)
	}

	// Root creation: path is the bare node id plus separator (nodePathRoot).
	root, err := svc.CreateNode(ctx, "t1", "alice", apphierarchy.CreateNodeInput{
		WorkspaceID: "w1", SchemaID: "schema1", NodeTypeKey: "federation", Name: "New Federation",
	})
	if err != nil {
		t.Fatalf("CreateNode root failed: %v", err)
	}
	if root.Path != root.ID+"/" {
		t.Errorf("root path = %q, want <id>/", root.Path)
	}
	if root.Depth != 0 {
		t.Errorf("root depth = %d, want 0", root.Depth)
	}
	if _, ok := repo.nodes[root.ID]; !ok {
		t.Errorf("created root node was not persisted by the repo")
	}
}

func TestCreateNodeValidation(t *testing.T) {
	_, svc := newHierarchyFixture()
	ctx := context.Background()

	cases := []struct {
		name string
		in   apphierarchy.CreateNodeInput
		code apperrors.Code
	}{
		{
			name: "empty name",
			in:   apphierarchy.CreateNodeInput{SchemaID: "schema1", NodeTypeKey: "federation", Name: "  "},
			code: apperrors.CodeValidation,
		},
		{
			name: "child type without parent",
			in:   apphierarchy.CreateNodeInput{WorkspaceID: "w1", SchemaID: "schema1", NodeTypeKey: "board", Name: "Orphan Board"},
			code: apperrors.CodeConfigurationInvalid,
		},
		{
			name: "unknown node type",
			in:   apphierarchy.CreateNodeInput{WorkspaceID: "w1", SchemaID: "schema1", NodeTypeKey: "ghost", Name: "Ghost"},
			code: apperrors.CodeNotFound,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreateNode(ctx, "t1", "alice", tc.in)
			if !apperrors.Is(err, tc.code) {
				t.Fatalf("expected %s error, got %v", tc.code, err)
			}
		})
	}
}

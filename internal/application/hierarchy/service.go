// Package hierarchy implements the configurable organizational structure
// engine (PRD 9): configuration-driven node types, generic node instances
// with materialized paths, traversal, reparenting, and schema evolution.
package hierarchy

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/kanbanos/platform/internal/application/common"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// Repository abstracts hierarchy persistence.
type Repository interface {
	ReplaceSchemaArtifacts(ctx context.Context, tenantID, schemaID string, nodeTypes []dhierarchy.NodeType, rules []dhierarchy.RelationshipRule) error
	ListNodeTypes(ctx context.Context, tenantID, schemaID string) ([]dhierarchy.NodeType, error)
	GetNodeType(ctx context.Context, tenantID, schemaID, key string) (*dhierarchy.NodeType, error)
	ListRelationshipRules(ctx context.Context, tenantID, schemaID string) ([]dhierarchy.RelationshipRule, error)

	CreateNode(ctx context.Context, n *dhierarchy.Node) error
	GetNode(ctx context.Context, tenantID, nodeID string) (*dhierarchy.Node, error)
	UpdateNodeMeta(ctx context.Context, n *dhierarchy.Node) error
	ArchiveNode(ctx context.Context, tenantID, nodeID string, at time.Time) error
	RestoreNode(ctx context.Context, tenantID, nodeID string) error
	InTreeTx(ctx context.Context, tenantID string, fn func(ctx context.Context) error) error
	SetNodePosition(ctx context.Context, tenantID, nodeID string, position *int) error
	MoveSubtree(ctx context.Context, tenantID, nodeID string, newParentID *string, oldPath, newPath string, depthDelta int) error

	ListChildren(ctx context.Context, tenantID, parentID string, includeArchived bool, scope dpolicy.ReadScope) ([]dhierarchy.Node, error)
	DescendantsByPath(ctx context.Context, tenantID, path string, limit int) ([]dhierarchy.Node, error)
	NodesByIDs(ctx context.Context, tenantID string, ids []string) ([]dhierarchy.Node, error)
	SearchNodes(ctx context.Context, tenantID, workspaceID, query string, typeKeys []string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dhierarchy.Node, int64, error)
	CountChildren(ctx context.Context, tenantID, parentID string) (map[string]int, error)

	AddNodeRelationship(ctx context.Context, r dhierarchy.NodeRelationship) error
	ListNodeRelationships(ctx context.Context, tenantID, nodeID string) ([]dhierarchy.NodeRelationship, error)
	DeleteNodeRelationship(ctx context.Context, tenantID, relID string) error
}

// Service implements hierarchy use cases.
type Service struct {
	repo     Repository
	enforcer apppolicy.Reader
	events   common.EventPublisher
}

func NewService(repo Repository, enforcer apppolicy.Reader, events common.EventPublisher) *Service {
	return &Service{repo: repo, enforcer: enforcer, events: events}
}

// require authorizes action on a node; memberships on an ancestor count.
func (s *Service) require(ctx context.Context, action string, n *dhierarchy.Node) error {
	return apppolicy.Require(ctx, s.enforcer, action, dpolicy.Resource{
		Type: "hierarchy_node", ID: n.ID, TenantID: n.TenantID, NodeID: &n.ID,
		Attributes: map[string]any{
			"creator_id": n.CreatedBy, "node_type_key": n.NodeTypeKey, "workspace_id": n.WorkspaceID,
		},
	})
}

// requireRoot authorizes action at the top of the tree, which no node covers:
// only tenant-scoped memberships count.
func (s *Service) requireRoot(ctx context.Context, action, tenantID string) error {
	return apppolicy.RequireTenant(ctx, s.enforcer, action, "hierarchy_node", tenantID)
}

// requireStored authorizes action on a node that already exists.
func (s *Service) requireStored(ctx context.Context, action, tenantID, nodeID string) error {
	node, err := s.node(ctx, tenantID, nodeID)
	if err != nil {
		return err
	}
	return s.require(ctx, action, node)
}

// node loads a node that the caller names. One outside the caller's read scope
// is not found, exactly like one that does not exist, whatever the caller wants
// to do with it.
func (s *Service) node(ctx context.Context, tenantID, nodeID string) (*dhierarchy.Node, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	n, err := s.repo.GetNode(ctx, tenantID, nodeID)
	if err != nil {
		return nil, err
	}
	if !scope.Node(n.WorkspaceID, n.ID) {
		return nil, apperrors.NotFound("hierarchy node not found")
	}
	return n, nil
}

// SyncSchema materializes a published hierarchy schema document into node
// types and relationship rules (PRD 9.1). Called by the configuration
// publication hook.
func (s *Service) SyncSchema(ctx context.Context, tenantID, schemaID string, document json.RawMessage) error {
	var doc dhierarchy.SchemaDocument
	if err := json.Unmarshal(document, &doc); err != nil {
		return apperrors.ConfigurationInvalid("invalid hierarchy schema document: %v", err)
	}
	types := make([]dhierarchy.NodeType, 0, len(doc.NodeTypes))
	for i, t := range doc.NodeTypes {
		types = append(types, dhierarchy.NodeType{
			ID:             id.NewID(),
			TenantID:       tenantID,
			SchemaID:       schemaID,
			Key:            t.Key,
			LabelSingular:  t.Label,
			LabelPlural:    labelOr(t.LabelPlural, t.Label),
			Description:    t.Description,
			Icon:           t.Icon,
			Color:          t.Color,
			IsContainer:    t.IsContainer,
			IsBoard:        t.IsBoard,
			SortOrder:      i + 1,
			Active:         true,
			MetadataSchema: t.MetadataSchema,
		})
	}
	rules := make([]dhierarchy.RelationshipRule, 0, len(doc.Relationships))
	for _, r := range doc.Relationships {
		rules = append(rules, dhierarchy.RelationshipRule{
			ID:          id.NewID(),
			TenantID:    tenantID,
			SchemaID:    schemaID,
			ParentKey:   r.Parent,
			ChildKey:    r.Child,
			MinChildren: r.MinChildren,
			MaxChildren: r.MaxChildren,
			Required:    r.Required,
			Ordered:     r.Ordered,
		})
	}
	return s.repo.ReplaceSchemaArtifacts(ctx, tenantID, schemaID, types, rules)
}

func labelOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// ValidateSchemaDocument validates a hierarchy schema document (PRD 9.1,
// 8.5). No node type is hardcoded (anti-pattern 34.1).
func ValidateSchemaDocument(document json.RawMessage) []dconfig.Issue {
	var doc dhierarchy.SchemaDocument
	if err := json.Unmarshal(document, &doc); err != nil {
		return []dconfig.Issue{{Path: "$", Code: "invalid_json", Message: err.Error()}}
	}
	var issues []dconfig.Issue
	if err := validate.RequiredString("$.name", doc.Name, 120); err != nil {
		issues = append(issues, issue("$.name", "required", "%s", err.Error()))
	}
	if len(doc.NodeTypes) == 0 {
		issues = append(issues, issue("$.node_types", "required", "at least one node type is required"))
	}
	keys := map[string]bool{}
	for i, t := range doc.NodeTypes {
		path := fmt.Sprintf("$.node_types[%d]", i)
		if err := validate.StableKey(path+".key", t.Key); err != nil {
			issues = append(issues, issue(path+".key", "invalid_key", "%s", err.Error()))
		}
		if keys[t.Key] {
			issues = append(issues, issue(path+".key", "duplicate", "node type key %q is duplicated", t.Key))
		}
		keys[t.Key] = true
		if t.IsBoard && t.IsContainer {
			issues = append(issues, issue(path, "invalid", "a board node type cannot also be a container"))
		}
	}
	childKeys := map[string]bool{}
	for i, r := range doc.Relationships {
		path := fmt.Sprintf("$.relationships[%d]", i)
		if !keys[r.Parent] {
			issues = append(issues, issue(path+".parent", "unknown_reference", "parent type %q is not defined", r.Parent))
		}
		if !keys[r.Child] {
			issues = append(issues, issue(path+".child", "unknown_reference", "child type %q is not defined", r.Child))
		}
		if r.Parent == r.Child {
			issues = append(issues, issue(path, "self_reference", "a node type cannot be its own child"))
		}
		childKeys[r.Child] = true
	}
	// Cycle detection over the type graph.
	adj := map[string][]string{}
	for _, r := range doc.Relationships {
		adj[r.Parent] = append(adj[r.Parent], r.Child)
	}
	state := map[string]int{}
	var visit func(string) bool
	visit = func(k string) bool {
		switch state[k] {
		case 1:
			return true // cycle
		case 2:
			return false
		}
		state[k] = 1
		for _, c := range adj[k] {
			if visit(c) {
				return true
			}
		}
		state[k] = 2
		return false
	}
	for k := range keys {
		if visit(k) {
			issues = append(issues, issue("$.relationships", "cycle", "the parent-child graph contains a cycle"))
			break
		}
	}
	return issues
}

func issue(path, code, format string, args ...any) dconfig.Issue {
	return dconfig.Issue{Path: path, Code: code, Message: fmt.Sprintf(format, args...)}
}

// CreateNodeInput is the input for hierarchy node creation.
type CreateNodeInput struct {
	WorkspaceID string          `json:"workspace_id"` // the parent's when left out
	SchemaID    string          `json:"schema_id"`
	NodeTypeKey string          `json:"node_type_key"`
	ParentID    *string         `json:"parent_id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Metadata    json.RawMessage `json:"metadata"`
	Position    *int            `json:"position"`
}

// CreateNode creates a node instance, validating the configured schema:
// node type activity, parent-child relationship rules, cardinality, and
// metadata schema conformance (PRD 9.3, 9.4).
func (s *Service) CreateNode(ctx context.Context, tenantID, actor string, in CreateNodeInput) (*dhierarchy.Node, error) {
	if err := validate.RequiredString("name", in.Name, 200); err != nil {
		return nil, err
	}
	var node *dhierarchy.Node
	err := s.repo.InTreeTx(ctx, tenantID, func(ctx context.Context) (err error) {
		node, err = s.createNode(ctx, tenantID, actor, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return node, nil
}

// createNode runs in InTreeTx: the new path is built on the parent's.
func (s *Service) createNode(ctx context.Context, tenantID, actor string, in CreateNodeInput) (*dhierarchy.Node, error) {
	// Creating a node changes its parent's subtree, so the parent decides.
	var parent *dhierarchy.Node
	if in.ParentID != nil && *in.ParentID != "" {
		var err error
		if parent, err = s.node(ctx, tenantID, *in.ParentID); err != nil {
			return nil, err
		}
		if err := s.require(ctx, dpolicy.ActionCreate, parent); err != nil {
			return nil, err
		}
		if in.WorkspaceID != "" {
			if err := requireParentWorkspace(parent, in.WorkspaceID); err != nil {
				return nil, err
			}
		}
		in.WorkspaceID = parent.WorkspaceID
	} else if err := s.requireRoot(ctx, dpolicy.ActionCreate, tenantID); err != nil {
		return nil, err
	}
	nodeType, err := s.repo.GetNodeType(ctx, tenantID, in.SchemaID, in.NodeTypeKey)
	if err != nil {
		return nil, err
	}
	if !nodeType.Active {
		return nil, apperrors.ConfigurationInvalid("node type %q is not active", in.NodeTypeKey)
	}

	var parentPath string
	depth := 0
	if parent != nil {
		if parent.ArchivedAt != nil {
			return nil, apperrors.Conflict("cannot create a child under an archived node")
		}
		parentType, err := s.repo.GetNodeType(ctx, tenantID, parent.SchemaID, parent.NodeTypeKey)
		if err != nil {
			return nil, err
		}
		if err := s.checkRelationship(ctx, nodeType, parentType, parent.ID); err != nil {
			return nil, err
		}
		parentPath = parent.Path
		depth = parent.Depth + 1
	} else {
		// Root nodes: allowed only for types that are not a child of any rule.
		rules, err := s.repo.ListRelationshipRules(ctx, tenantID, nodeType.SchemaID)
		if err != nil {
			return nil, err
		}
		for _, r := range rules {
			if r.ChildKey == nodeType.Key {
				return nil, apperrors.ConfigurationInvalid("node type %q requires a parent of type %q", nodeType.Key, r.ParentKey)
			}
		}
	}

	if err := validateMetadata(nodeType.MetadataSchema, in.Metadata); err != nil {
		return nil, err
	}

	now := clock.Now()
	nodeID := id.NewID()
	node := &dhierarchy.Node{
		ID:          nodeID,
		TenantID:    tenantID,
		WorkspaceID: in.WorkspaceID,
		SchemaID:    nodeType.SchemaID,
		NodeTypeKey: nodeType.Key,
		ParentID:    in.ParentID,
		Name:        in.Name,
		Description: in.Description,
		Metadata:    in.Metadata,
		Path:        parentPath + nodeID + dhierarchy.PathSeparator,
		Depth:       depth,
		Position:    positionOr(in.Position),
		CreatedBy:   actor,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.CreateNode(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}

func (s *Service) checkRelationship(ctx context.Context, childType, parentType *dhierarchy.NodeType, parentID string) error {
	if !parentType.IsContainer {
		return apperrors.ConfigurationInvalid("node type %q cannot contain children", parentType.Key)
	}
	rules, err := s.repo.ListRelationshipRules(ctx, childType.TenantID, childType.SchemaID)
	if err != nil {
		return err
	}
	var rule *dhierarchy.RelationshipRule
	for i := range rules {
		if rules[i].ParentKey == parentType.Key && rules[i].ChildKey == childType.Key {
			rule = &rules[i]
			break
		}
	}
	if rule == nil {
		return apperrors.ConfigurationInvalid("relationship %s -> %s is not allowed by the schema", parentType.Key, childType.Key)
	}
	if rule.MaxChildren != nil {
		counts, err := s.repo.CountChildren(ctx, childType.TenantID, parentID)
		if err != nil {
			return err
		}
		total := 0
		for _, n := range counts {
			total += n
		}
		if total >= *rule.MaxChildren {
			return apperrors.Conflict("parent already has %d children (max %d)", total, *rule.MaxChildren)
		}
	}
	return nil
}

// MoveInput describes a reparenting request.
type MoveInput struct {
	NewParentID *string `json:"new_parent_id"` // nil moves the node to root level
	Position    *int    `json:"position"`      // among the new siblings; nil puts the node last
}

// MoveNode puts a node with its subtree under a new parent, or at the top. All
// checks run in the transaction that moves it, under the hierarchy lock, so two
// moves at the same time cannot make a loop (PRD 9.7).
func (s *Service) MoveNode(ctx context.Context, tenantID, nodeID string, in MoveInput) (*dhierarchy.MoveResult, error) {
	var result *dhierarchy.MoveResult
	err := s.repo.InTreeTx(ctx, tenantID, func(ctx context.Context) (err error) {
		result, err = s.moveNode(ctx, tenantID, nodeID, in)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (s *Service) moveNode(ctx context.Context, tenantID, nodeID string, in MoveInput) (*dhierarchy.MoveResult, error) {
	node, err := s.node(ctx, tenantID, nodeID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionMove, node); err != nil {
		return nil, err
	}
	if node.ArchivedAt != nil {
		return nil, apperrors.Conflict("cannot move an archived node")
	}

	// Compare ids as stored: the caller may spell a UUID in another way.
	nodeID = node.ID
	var newParent *dhierarchy.Node
	newParentID := deref(in.NewParentID)
	if newParentID != "" {
		if newParent, err = s.node(ctx, tenantID, newParentID); err != nil {
			return nil, err
		}
		newParentID = newParent.ID
	}
	sameParent := deref(node.ParentID) == newParentID
	var newPath string
	newDepth := 0
	if newParent != nil {
		if newParentID == nodeID {
			return nil, apperrors.Conflict("a node cannot be its own parent")
		}
		if err := s.require(ctx, dpolicy.ActionMove, newParent); err != nil {
			return nil, err
		}
		if newParent.WorkspaceID != node.WorkspaceID {
			return nil, apperrors.Validation("the new parent belongs to another workspace")
		}
		// Cycle prevention: the new parent must not be inside the subtree.
		if slices.Contains(splitPath(newParent.Path), nodeID) {
			return nil, apperrors.Conflict("cannot move a node under its own descendant")
		}
		if newParent.ArchivedAt != nil {
			return nil, apperrors.Conflict("cannot move a node under an archived node")
		}
		parentType, err := s.repo.GetNodeType(ctx, tenantID, newParent.SchemaID, newParent.NodeTypeKey)
		if err != nil {
			return nil, err
		}
		childType, err := s.repo.GetNodeType(ctx, tenantID, node.SchemaID, node.NodeTypeKey)
		if err != nil {
			return nil, err
		}
		// A node that stays under its parent is already counted there.
		if !sameParent {
			if err := s.checkRelationship(ctx, childType, parentType, newParent.ID); err != nil {
				return nil, err
			}
		}
		newPath = newParent.Path + nodeID + dhierarchy.PathSeparator
		newDepth = newParent.Depth + 1
	} else {
		if err := s.requireRoot(ctx, dpolicy.ActionMove, tenantID); err != nil {
			return nil, err
		}
		// Root move: verify the type may be a root.
		rules, err := s.repo.ListRelationshipRules(ctx, tenantID, node.SchemaID)
		if err != nil {
			return nil, err
		}
		for _, r := range rules {
			if r.ChildKey == node.NodeTypeKey {
				return nil, apperrors.ConfigurationInvalid("node type %q requires a parent", node.NodeTypeKey)
			}
		}
		newPath = nodePathRoot(nodeID)
		newDepth = 0
	}

	if !sameParent {
		var parentID *string
		if newParentID != "" {
			parentID = &newParentID
		}
		if err := s.repo.MoveSubtree(ctx, tenantID, nodeID, parentID, node.Path, newPath, newDepth-node.Depth); err != nil {
			return nil, err
		}
	} else if in.Position == nil {
		return &dhierarchy.MoveResult{MovedNodeIDs: 0, NewPath: node.Path, NewDepth: node.Depth}, nil
	} else {
		newPath, newDepth = node.Path, node.Depth
	}
	if err := s.repo.SetNodePosition(ctx, tenantID, nodeID, in.Position); err != nil {
		return nil, err
	}
	if err := s.publishMoved(ctx, node, newParentID); err != nil {
		return nil, err
	}
	return &dhierarchy.MoveResult{MovedNodeIDs: 1, NewPath: newPath, NewDepth: newDepth}, nil
}

// publishMoved records the move, or a new position under the same parent, in
// the transaction of ctx. Events reach receivers all over the tenant, so the
// payload holds ids only, and leaves out an old parent of another workspace
// (possible in data from before parents had to be in the same one).
func (s *Service) publishMoved(ctx context.Context, node *dhierarchy.Node, newParentID string) error {
	payload := map[string]any{"old_parent_id": node.ParentID, "new_parent_id": nil}
	if newParentID != "" {
		payload["new_parent_id"] = newParentID
	}
	if oldParentID := deref(node.ParentID); oldParentID != "" && oldParentID != newParentID {
		oldParent, err := s.repo.GetNode(ctx, node.TenantID, oldParentID)
		if err != nil {
			return err
		}
		if oldParent.WorkspaceID != node.WorkspaceID {
			delete(payload, "old_parent_id")
		}
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return apperrors.Internal("encode node move: %v", err)
	}
	idn, _ := appctx.IdentityFrom(ctx)
	evt := devent.New(node.TenantID, devent.TypeNodeMoved, "hierarchy_node", node.ID, string(idn.Type), idn.ID, raw)
	evt.WorkspaceID = &node.WorkspaceID
	return s.events.Publish(ctx, evt)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func nodePathRoot(nodeID string) string {
	return nodeID + dhierarchy.PathSeparator
}

func (s *Service) GetNode(ctx context.Context, tenantID, nodeID string) (*dhierarchy.Node, error) {
	return s.node(ctx, tenantID, nodeID)
}

// Ancestors returns the ancestor chain from the node's materialized path. A
// role on a node does not cover what is above it: those keep their id only.
func (s *Service) Ancestors(ctx context.Context, tenantID, nodeID string) ([]dhierarchy.Node, error) {
	node, err := s.node(ctx, tenantID, nodeID)
	if err != nil {
		return nil, err
	}
	ids := splitPath(node.Path)
	// Exclude the node itself.
	if len(ids) > 0 && ids[len(ids)-1] == nodeID {
		ids = ids[:len(ids)-1]
	}
	if len(ids) == 0 {
		return []dhierarchy.Node{}, nil
	}
	nodes, err := s.repo.NodesByIDs(ctx, tenantID, ids)
	if err != nil {
		return nil, err
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if !scope.All {
		readable := nodes[:0]
		for _, n := range nodes {
			if scope.Node(n.WorkspaceID, n.ID) {
				readable = append(readable, n)
			}
		}
		nodes = readable
		for _, id := range ids {
			if !slices.ContainsFunc(nodes, func(n dhierarchy.Node) bool { return n.ID == id }) {
				nodes = append(nodes, dhierarchy.Node{ID: id, TenantID: tenantID, Hidden: true})
			}
		}
	}
	return orderAlongPath(nodes, ids), nil
}

// Descendants returns nodes under the given node (exclusive). Who may read the
// node may read them all.
func (s *Service) Descendants(ctx context.Context, tenantID, nodeID string, limit int) ([]dhierarchy.Node, error) {
	node, err := s.node(ctx, tenantID, nodeID)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 10000 {
		limit = 1000
	}
	return s.repo.DescendantsByPath(ctx, tenantID, node.Path, limit)
}

func (s *Service) ListChildren(ctx context.Context, tenantID, nodeID string, includeArchived bool) ([]dhierarchy.Node, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return s.repo.ListChildren(ctx, tenantID, nodeID, includeArchived, scope)
}

func (s *Service) Search(ctx context.Context, tenantID, workspaceID, query string, typeKeys []string, page pagination.PageRequest) (pagination.Page[dhierarchy.Node], error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return pagination.Page[dhierarchy.Node]{}, err
	}
	items, total, err := s.repo.SearchNodes(ctx, tenantID, workspaceID, query, typeKeys, scope, page.Normalize())
	if err != nil {
		return pagination.Page[dhierarchy.Node]{}, err
	}
	if err := s.namePaths(ctx, tenantID, scope, items); err != nil {
		return pagination.Page[dhierarchy.Node]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// namePaths fills PathNames, so that equal names can be told apart. Old data can
// have a parent in another workspace; its name is left out, and so is the name of
// a node that the caller may not read.
func (s *Service) namePaths(ctx context.Context, tenantID string, scope dpolicy.ReadScope, nodes []dhierarchy.Node) error {
	above := map[string]bool{}
	for _, n := range nodes {
		for _, id := range splitPath(n.Path) {
			if id != n.ID {
				above[id] = true
			}
		}
	}
	if len(above) == 0 {
		return nil
	}
	found, err := s.repo.NodesByIDs(ctx, tenantID, slices.Collect(maps.Keys(above)))
	if err != nil {
		return err
	}
	byID := map[string]dhierarchy.Node{}
	for _, n := range found {
		if scope.Node(n.WorkspaceID, n.ID) {
			byID[n.ID] = n
		}
	}
	for i, n := range nodes {
		for _, id := range splitPath(n.Path) {
			if a, ok := byID[id]; ok && id != n.ID && a.WorkspaceID == n.WorkspaceID {
				nodes[i].PathNames = append(nodes[i].PathNames, a.Name)
			}
		}
	}
	return nil
}

func (s *Service) ListNodeTypes(ctx context.Context, tenantID, schemaID string) ([]dhierarchy.NodeType, error) {
	return s.repo.ListNodeTypes(ctx, tenantID, schemaID)
}

func (s *Service) ListRelationshipRules(ctx context.Context, tenantID, schemaID string) ([]dhierarchy.RelationshipRule, error) {
	return s.repo.ListRelationshipRules(ctx, tenantID, schemaID)
}

func (s *Service) UpdateNode(ctx context.Context, tenantID, nodeID string, in UpdateNodeInput) (*dhierarchy.Node, error) {
	node, err := s.node(ctx, tenantID, nodeID)
	if err != nil {
		return nil, err
	}
	if err := s.require(ctx, dpolicy.ActionEdit, node); err != nil {
		return nil, err
	}
	if in.Name != nil {
		if err := validate.RequiredString("name", *in.Name, 200); err != nil {
			return nil, err
		}
		node.Name = *in.Name
	}
	if in.Description != nil {
		node.Description = *in.Description
	}
	if in.Metadata != nil {
		nodeType, err := s.repo.GetNodeType(ctx, tenantID, node.SchemaID, node.NodeTypeKey)
		if err != nil {
			return nil, err
		}
		if err := validateMetadata(nodeType.MetadataSchema, in.Metadata); err != nil {
			return nil, err
		}
		node.Metadata = in.Metadata
	}
	node.UpdatedAt = clock.Now()
	if err := s.repo.UpdateNodeMeta(ctx, node); err != nil {
		return nil, err
	}
	return node, nil
}

type UpdateNodeInput struct {
	Name        *string         `json:"name"`
	Description *string         `json:"description"`
	Metadata    json.RawMessage `json:"metadata"`
}

func (s *Service) ArchiveNode(ctx context.Context, tenantID, nodeID string) error {
	if err := s.requireStored(ctx, dpolicy.ActionArchive, tenantID, nodeID); err != nil {
		return err
	}
	return s.repo.ArchiveNode(ctx, tenantID, nodeID, clock.Now())
}

func (s *Service) RestoreNode(ctx context.Context, tenantID, nodeID string) error {
	if err := s.requireStored(ctx, dpolicy.ActionRestore, tenantID, nodeID); err != nil {
		return err
	}
	return s.repo.RestoreNode(ctx, tenantID, nodeID)
}

// NodeRelationshipInput creates a cross-hierarchy typed relationship (PRD 9.9).
type NodeRelationshipInput struct {
	FromNodeID string          `json:"from_node_id"`
	ToNodeID   string          `json:"to_node_id"`
	RelType    string          `json:"rel_type"`
	Metadata   json.RawMessage `json:"metadata"`
}

var allowedRelTypes = map[string]bool{
	"related_to": true, "depends_on": true, "owned_by": true, "sponsored_by": true,
	"reports_to": true, "part_of": true, "references": true,
}

func (s *Service) AddNodeRelationship(ctx context.Context, tenantID, actor string, in NodeRelationshipInput) (dhierarchy.NodeRelationship, error) {
	if !allowedRelTypes[in.RelType] {
		return dhierarchy.NodeRelationship{}, apperrors.Validation("rel_type must be one of related_to|depends_on|owned_by|sponsored_by|reports_to|part_of|references")
	}
	// The relationship belongs to the source node; the target is only named.
	if err := s.requireStored(ctx, dpolicy.ActionEdit, tenantID, in.FromNodeID); err != nil {
		return dhierarchy.NodeRelationship{}, err
	}
	if err := s.requireStored(ctx, dpolicy.ActionView, tenantID, in.ToNodeID); err != nil {
		return dhierarchy.NodeRelationship{}, err
	}
	rel := dhierarchy.NodeRelationship{
		ID:         id.NewID(),
		TenantID:   tenantID,
		FromNodeID: in.FromNodeID,
		ToNodeID:   in.ToNodeID,
		RelType:    in.RelType,
		Metadata:   in.Metadata,
		CreatedBy:  actor,
		CreatedAt:  clock.Now(),
	}
	if err := s.repo.AddNodeRelationship(ctx, rel); err != nil {
		return dhierarchy.NodeRelationship{}, err
	}
	return rel, nil
}

// ListNodeRelationships returns the links of a node. A link to a node that the
// caller may not read keeps its type and loses the id, like links between cards.
func (s *Service) ListNodeRelationships(ctx context.Context, tenantID, nodeID string) ([]dhierarchy.NodeRelationship, error) {
	rels, err := s.repo.ListNodeRelationships(ctx, tenantID, nodeID)
	if err != nil {
		return nil, err
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if scope.All || len(rels) == 0 {
		return rels, nil
	}
	ids := map[string]bool{}
	for _, r := range rels {
		ids[r.FromNodeID], ids[r.ToNodeID] = true, true
	}
	nodes, err := s.repo.NodesByIDs(ctx, tenantID, slices.Collect(maps.Keys(ids)))
	if err != nil {
		return nil, err
	}
	readable := map[string]bool{}
	for _, n := range nodes {
		readable[n.ID] = scope.Node(n.WorkspaceID, n.ID)
	}
	if !readable[strings.ToLower(nodeID)] {
		return []dhierarchy.NodeRelationship{}, nil // as for a node that does not exist
	}
	for i := range rels {
		for _, end := range []*string{&rels[i].FromNodeID, &rels[i].ToNodeID} {
			if !readable[*end] {
				*end, rels[i].Hidden = "", true
			}
		}
	}
	return rels, nil
}

// validateMetadata checks metadata against the node type's declared
// metadata schema (required properties and shallow types).
func validateMetadata(schema json.RawMessage, metadata json.RawMessage) error {
	if len(schema) == 0 {
		return nil
	}
	var spec struct {
		Required []string `json:"required"`
		Props    map[string]struct {
			Type string `json:"type"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(schema, &spec); err != nil {
		return apperrors.ConfigurationInvalid("node type metadata_schema is not a valid schema object")
	}
	if len(metadata) == 0 {
		if len(spec.Required) > 0 {
			return apperrors.Validation("metadata is required for this node type").OnField("metadata")
		}
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(metadata, &m); err != nil {
		return apperrors.Validation("metadata must be a JSON object").OnField("metadata")
	}
	for _, req := range spec.Required {
		if _, ok := m[req]; !ok {
			return apperrors.Validation("metadata.%s is required", req).OnField("metadata")
		}
	}
	for k, v := range m {
		if p, ok := spec.Props[k]; ok {
			if !typeMatches(p.Type, v) {
				return apperrors.Validation("metadata.%s must be of type %s", k, p.Type).OnField("metadata")
			}
		}
	}
	return nil
}

func typeMatches(jsonType string, v any) bool {
	switch jsonType {
	case "string":
		_, ok := v.(string)
		return ok
	case "number":
		_, ok := v.(float64)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	default:
		return true
	}
}

// splitPath parses a materialized path "/a/b/" into ["a","b"].
func splitPath(path string) []string {
	trimmed := strings.Trim(path, dhierarchy.PathSeparator)
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, dhierarchy.PathSeparator)
}

func orderAlongPath(nodes []dhierarchy.Node, ids []string) []dhierarchy.Node {
	byID := map[string]dhierarchy.Node{}
	for _, n := range nodes {
		byID[n.ID] = n
	}
	out := make([]dhierarchy.Node, 0, len(ids))
	for _, i := range ids {
		if n, ok := byID[i]; ok {
			out = append(out, n)
		}
	}
	return out
}

func positionOr(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

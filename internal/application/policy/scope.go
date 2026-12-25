package policy

import (
	"context"
	"slices"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

// PlaceRef names what a placement lookup starts from; empty fields are unset.
type PlaceRef struct {
	TaskID, NodeID, BoardID string
}

// Placement is where a resource is, as far as memberships are concerned.
type Placement struct {
	NodePath      []string // the resource's node and every node above it
	BoardID       string
	BoardNodePath []string // the node that owns the board and every node above it
	WorkspaceID   string
}

func (m MembershipRow) tenantWide() bool {
	return m.ResourceType == "tenant" || m.ResourceType == ""
}

// workspace is the workspace the membership's scope lies in.
func (m MembershipRow) workspace() string {
	if m.ResourceType == "workspace" && m.ResourceID != "" {
		return m.ResourceID
	}
	return m.WorkspaceID
}

// scoped reports whether m is held on an existing kind of narrower scope.
func (m MembershipRow) scoped() bool {
	switch m.ResourceType {
	case "workspace":
		return m.workspace() != ""
	case "hierarchy_node", "board":
		return m.ResourceID != ""
	}
	return false
}

// covers reports whether the roles of m count for action on res, which is at
// the given place.
func (m MembershipRow) covers(res dpolicy.Resource, at Placement, action string) bool {
	switch {
	case m.tenantWide():
		return true
	case tenantLevel(res) || !m.scoped():
		return false
	case unplaced(res, at), res.Type == "board" && namedByID(res) && action == dpolicy.ActionView:
		// Nothing narrower than a workspace to compare with: an unplaced task,
		// the boards of a workspace, the caller's own subscriptions. A board
		// definition may also be read from anywhere in its workspace; what is
		// on the board is checked with BoardID set.
		return at.WorkspaceID == "" || m.workspace() == at.WorkspaceID
	}
	switch m.ResourceType {
	case "workspace":
		return m.workspace() == at.WorkspaceID
	case "hierarchy_node":
		return slices.Contains(at.NodePath, m.ResourceID) || slices.Contains(at.BoardNodePath, m.ResourceID)
	case "board":
		return m.ResourceID == at.BoardID
	}
	return false
}

// rolesOn splits the caller's existing roles into those that count for action on
// res and those held elsewhere only. It is the one place that decides this, for
// authorization and for ResolveSubject. All held roles are loaded, so checks on
// different resources share one query per request.
func (s *Service) rolesOn(ctx context.Context, action string, res dpolicy.Resource, scope ScopeInfo, at Placement, pooled bool) (here, elsewhere []dpolicy.Role, err error) {
	counts := map[string]bool{}
	for _, m := range scope.Memberships {
		if m.covers(res, at, action) || pooled && !tenantLevel(res) {
			for _, key := range m.RoleKeys {
				counts[key] = true
			}
		}
	}
	roles, err := s.repo.RolesByKeys(ctx, res.TenantID, scope.RoleKeys)
	if err != nil {
		return nil, nil, err
	}
	for _, role := range roles {
		if counts[role.Key] {
			here = append(here, role)
		} else {
			elsewhere = append(elsewhere, role)
		}
	}
	return here, elsewhere, nil
}

// nodeMembershipOn reports whether a node membership is held on path.
func (s ScopeInfo) nodeMembershipOn(path []string) bool {
	return slices.ContainsFunc(s.Memberships, func(m MembershipRow) bool {
		return m.ResourceType == "hierarchy_node" && slices.Contains(path, m.ResourceID)
	})
}

func (s ScopeInfo) holds(resourceType string) bool {
	return slices.ContainsFunc(s.Memberships, func(m MembershipRow) bool { return m.ResourceType == resourceType })
}

// tenantLevel reports whether only tenant-scoped memberships count for res.
func tenantLevel(res dpolicy.Resource) bool {
	return res.NodeID == nil && res.BoardID == nil && !res.AnyMembership
}

// namedByID reports whether res is a board or task given by id alone, without
// the node or board it is on. A task given with its workspace was read by the
// caller and is on no node or board.
func namedByID(res dpolicy.Resource) bool {
	if res.NodeID != nil || res.BoardID != nil || !res.AnyMembership || res.ID == "" {
		return false
	}
	return res.Type == "board" || res.Type == "task" && workspaceOf(res) == ""
}

// unplaced reports whether res is known to be on no node and no board.
func unplaced(res dpolicy.Resource, at Placement) bool {
	if res.NodeID != nil || res.BoardID != nil {
		return false
	}
	return !namedByID(res) || res.Type == "task" && at.WorkspaceID != "" && len(at.NodePath) == 0 && at.BoardID == ""
}

func workspaceOf(res dpolicy.Resource) string {
	id, _ := res.Attributes["workspace_id"].(string)
	return id
}

// place locates res. It uses what the caller already said and asks the
// repository, once, only when a membership of the caller depends on the rest:
// tenant-wide members never cause a lookup.
func (s *Service) place(ctx context.Context, action string, res dpolicy.Resource, scope ScopeInfo) (Placement, error) {
	at := Placement{WorkspaceID: workspaceOf(res)}
	var ref PlaceRef
	if res.NodeID != nil {
		ref.NodeID = *res.NodeID
	}
	if res.BoardID != nil {
		ref.BoardID, at.BoardID = *res.BoardID, *res.BoardID
	}
	byID := namedByID(res)
	if byID && res.Type == "board" {
		ref.BoardID, at.BoardID = res.ID, res.ID
	} else if byID {
		ref.TaskID = res.ID
	}

	// On create the workspace is the caller's input: check it with the node.
	unchecked := action == dpolicy.ActionCreate && ref.NodeID != ""
	onNode, inWorkspace := scope.holds("hierarchy_node"), scope.holds("workspace")
	var lookup bool
	switch {
	case tenantLevel(res) || !onNode && !inWorkspace && !scope.holds("board"):
		return at, nil
	case byID:
		lookup = onNode || at.WorkspaceID == ""
	case ref == PlaceRef{}:
		return at, nil
	default:
		lookup = onNode || inWorkspace && (at.WorkspaceID == "" || unchecked)
	}
	if !lookup {
		return at, nil
	}
	found, err := s.repo.Placement(ctx, res.TenantID, ref)
	if err != nil {
		return Placement{}, err
	}
	switch {
	case at.WorkspaceID == "" || unchecked && found.WorkspaceID == at.WorkspaceID:
	case unchecked:
		found.WorkspaceID = "" // the two disagree: no workspace role counts
	default:
		found.WorkspaceID = at.WorkspaceID
	}
	return found, nil
}

// inScope reports whether the caller reaches res at all; which of its roles
// then count is decided by covers. A resource that names its node or board
// needs a tenant, node or board membership there. AnyMembership resources that
// name neither are reached from a membership of any scope.
func inScope(res dpolicy.Resource, scope ScopeInfo, at Placement) bool {
	if scope.AllNodes {
		return true
	}
	if tenantLevel(res) {
		return false
	}
	if res.NodeID == nil && res.BoardID == nil {
		return slices.ContainsFunc(scope.Memberships, MembershipRow.scoped)
	}
	return res.NodeID != nil && scope.nodeMembershipOn(at.NodePath) ||
		res.BoardID != nil && slices.ContainsFunc(scope.Memberships, func(m MembershipRow) bool {
			return m.ResourceType == "board" && m.ResourceID == *res.BoardID
		})
}

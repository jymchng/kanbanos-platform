package policy

import (
	"slices"
	"strings"
)

// ReadScope is what one caller may read: the scope rule (MembershipRow.covers) for the
// memberships with a view role, resolved to ids so that a list can be filtered
// in SQL. postgres.ReadableCards and its siblings are the same rules in SQL;
// TestReadScopeAgreesWithCovers compares all three.
//
// Policy rules (ABAC) are not part of it: they apply where single records are
// authorized, not to lists.
type ReadScope struct {
	All        bool     // a tenant-wide view role, or a tenant without the limit
	Workspaces []string // with everything in them
	Nodes      []string // with the nodes below them
	Boards     []string // held, or owned by one of Nodes
	Around     []string // workspaces of any covering membership: cards on no node or board

	nodes, boards map[string]bool // Nodes and Boards, after Indexed
}

// Indexed returns the same scope for asking about many places.
func (r ReadScope) Indexed() ReadScope {
	index := func(ids []string) map[string]bool {
		out := make(map[string]bool, len(ids))
		for _, id := range ids {
			out[id] = true
		}
		return out
	}
	r.nodes, r.boards = index(r.Nodes), index(r.Boards)
	return r
}

// has accepts the id of a request, which may be written in capitals.
func has(ids []string, index map[string]bool, id string) bool {
	id = strings.ToLower(id)
	if index != nil {
		return index[id]
	}
	return slices.Contains(ids, id)
}

// Card reports whether a card at this place may be read. Empty ids are unset.
func (r ReadScope) Card(workspaceID, nodeID, boardID string) bool {
	return r.All || slices.Contains(r.Workspaces, workspaceID) ||
		nodeID != "" && has(r.Nodes, r.nodes, nodeID) ||
		boardID != "" && has(r.Boards, r.boards, boardID) ||
		nodeID == "" && boardID == "" && slices.Contains(r.Around, workspaceID)
}

// Board reports whether a board and what is on it may be read.
func (r ReadScope) Board(workspaceID, boardID string) bool {
	return r.All || slices.Contains(r.Workspaces, workspaceID) || has(r.Boards, r.boards, boardID)
}

// Node reports whether a hierarchy node may be read.
func (r ReadScope) Node(workspaceID, nodeID string) bool {
	return r.All || slices.Contains(r.Workspaces, workspaceID) || has(r.Nodes, r.nodes, nodeID)
}

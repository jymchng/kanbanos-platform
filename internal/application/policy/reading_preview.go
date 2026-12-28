package policy

import (
	"cmp"
	"context"
	"slices"
)

// ReadingPreview tells who reads less while the tenant limits reading, in
// numbers only. Archived cards, boards and nodes and inactive people do not
// count.
type ReadingPreview struct {
	Cards  int `json:"cards"` // in the whole tenant
	Boards int `json:"boards"`
	Nodes  int `json:"nodes"`
	// People counts everybody, SeesAll those with a tenant-wide view role.
	People  int `json:"people"`
	SeesAll int `json:"sees_all"`
	// Affected are those from whom something is hidden, those with the most
	// hidden assigned cards first.
	Affected []ReadingLoss `json:"affected"`
}

// ReadingLoss is what limited reading hides from one person or agent.
type ReadingLoss struct {
	IdentityID    string `json:"identity_id"`
	Name          string `json:"name"`
	Type          string `json:"type"` // human | agent | service_account
	Cards         int    `json:"cards"`
	Boards        int    `json:"boards"`
	Nodes         int    `json:"nodes"`
	AssignedCards int    `json:"assigned_cards"` // of Cards
	SeesNothing   bool   `json:"sees_nothing"`
}

// ReadingSnapshot is what a tenant holds, as a preview needs it.
type ReadingSnapshot struct {
	People        []ReadingPerson
	Cards         []CountAt
	Boards, Nodes []CountAt // one each; the id is in Board or Node
	Assigned      map[string][]CountAt
	// What is below each node that somebody holds a membership on.
	NodesBelow, BoardsBelow map[string][]string
}

// ReadingPerson is one active person or agent.
type ReadingPerson struct {
	ID, Name, Type string
	Memberships    []MembershipRow
}

// CountAt is a number of records at one place. Empty ids are unset.
type CountAt struct {
	Workspace, Node, Board string
	Count                  int
}

// SnapshotSource loads a tenant for the preview, with a number of statements
// that does not depend on how many people or cards there are.
type SnapshotSource interface {
	ReadingSnapshot(ctx context.Context, tenantID string) (*ReadingSnapshot, error)
}

// PreviewReading applies the rule of ReadScope to everybody in the tenant,
// whether or not the tenant limits reading now. The caller must have checked
// that the person asking may see it.
func (s *Service) PreviewReading(ctx context.Context, src SnapshotSource, tenantID string) (*ReadingPreview, error) {
	snap, err := src.ReadingSnapshot(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, p := range snap.People {
		for _, m := range p.Memberships {
			keys = append(keys, m.RoleKeys...)
		}
	}
	slices.Sort(keys)
	roles, err := s.repo.RolesByKeys(ctx, tenantID, slices.Compact(keys))
	if err != nil {
		return nil, err
	}
	below := func(ids []string) (nodes, boards []string, err error) {
		for _, id := range ids {
			nodes, boards = append(nodes, snap.NodesBelow[id]...), append(boards, snap.BoardsBelow[id]...)
		}
		return nodes, boards, nil
	}

	all := func(CountAt) bool { return true }
	out := &ReadingPreview{
		People: len(snap.People), Affected: []ReadingLoss{},
		Cards: count(snap.Cards, all), Boards: count(snap.Boards, all), Nodes: count(snap.Nodes, all),
	}
	for _, p := range snap.People {
		scope, err := readScopeOf(p.Memberships, roles, below)
		if err != nil {
			return nil, err
		}
		if scope.All {
			out.SeesAll++
			continue
		}
		scope = scope.Indexed()
		hiddenCard := func(c CountAt) bool { return !scope.Card(c.Workspace, c.Node, c.Board) }
		loss := ReadingLoss{
			IdentityID: p.ID, Name: p.Name, Type: p.Type,
			Cards:         count(snap.Cards, hiddenCard),
			Boards:        count(snap.Boards, func(b CountAt) bool { return !scope.Board(b.Workspace, b.Board) }),
			Nodes:         count(snap.Nodes, func(n CountAt) bool { return !scope.Node(n.Workspace, n.Node) }),
			AssignedCards: count(snap.Assigned[p.ID], hiddenCard),
		}
		if loss.Cards+loss.Boards+loss.Nodes == 0 {
			continue
		}
		loss.SeesNothing = loss.Cards == out.Cards && loss.Boards == out.Boards && loss.Nodes == out.Nodes
		out.Affected = append(out.Affected, loss)
	}
	slices.SortFunc(out.Affected, func(a, b ReadingLoss) int {
		return cmp.Or(cmp.Compare(b.AssignedCards, a.AssignedCards), cmp.Compare(b.Cards, a.Cards),
			cmp.Compare(a.Name, b.Name), cmp.Compare(a.IdentityID, b.IdentityID))
	})
	return out, nil
}

func count(at []CountAt, which func(CountAt) bool) (n int) {
	for _, c := range at {
		if which(c) {
			n += c.Count
		}
	}
	return n
}

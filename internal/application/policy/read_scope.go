package policy

import (
	"context"
	"slices"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// ReadLimits tells which tenants limit reading to roles. An error means that
// it is not known, and the caller must not read.
type ReadLimits interface {
	Limited(tenantID string) (bool, error)
}

// WithReadLimits gives the service the tenants' setting. ReadScope needs it.
func WithReadLimits(limits ReadLimits) Option {
	return func(s *Service) { s.limits = limits }
}

// ReadScope is what one caller may read: MembershipRow.covers for the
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
}

// Card reports whether a card at this place may be read. Empty ids are unset.
func (r ReadScope) Card(workspaceID, nodeID, boardID string) bool {
	return r.All || slices.Contains(r.Workspaces, workspaceID) ||
		nodeID != "" && slices.Contains(r.Nodes, nodeID) ||
		boardID != "" && slices.Contains(r.Boards, boardID) ||
		nodeID == "" && boardID == "" && slices.Contains(r.Around, workspaceID)
}

// Board reports whether a board and what is on it may be read.
func (r ReadScope) Board(workspaceID, boardID string) bool {
	return r.All || slices.Contains(r.Workspaces, workspaceID) || slices.Contains(r.Boards, boardID)
}

// Node reports whether a hierarchy node may be read.
func (r ReadScope) Node(workspaceID, nodeID string) bool {
	return r.All || slices.Contains(r.Workspaces, workspaceID) || slices.Contains(r.Nodes, nodeID)
}

// ReadScope resolves what the caller may read in the tenant. It costs nothing
// while the tenant does not limit reading. An error means that the caller may
// read nothing.
func (s *Service) ReadScope(ctx context.Context, tenantID string) (ReadScope, error) {
	if s.limits == nil {
		return ReadScope{}, apperrors.Internal("read scope: the service has no read limits")
	}
	limited, err := s.limits.Limited(tenantID)
	if err != nil {
		return ReadScope{}, err
	}
	idn, ok := appctx.IdentityFrom(ctx)
	if !limited || !ok || idn.Type == appctx.ActorSystem {
		return ReadScope{All: true}, nil
	}
	return s.resolveReadScope(ctx, tenantID, idn.ID)
}

// resolveReadScope reads the memberships and roles that authorization reads too,
// and one more statement for a caller with node memberships. The request memo
// keeps all of them.
func (s *Service) resolveReadScope(ctx context.Context, tenantID, identityID string) (ReadScope, error) {
	held, err := s.scopeForIdentity(ctx, tenantID, identityID)
	if err != nil {
		return ReadScope{}, err
	}
	roles, err := s.repo.RolesByKeys(ctx, tenantID, held.RoleKeys)
	if err != nil {
		return ReadScope{}, err
	}
	views := func(m MembershipRow) bool {
		return slices.ContainsFunc(roles, func(r dpolicy.Role) bool {
			return slices.Contains(m.RoleKeys, r.Key) && hasPermission(r.Permissions, dpolicy.ActionView)
		})
	}
	var out ReadScope
	for _, m := range held.Memberships {
		if !views(m) {
			continue
		}
		if m.tenantWide() {
			return ReadScope{All: true}, nil
		}
		if !m.scoped() {
			continue
		}
		out.Around = append(out.Around, m.workspace())
		switch m.ResourceType {
		case "workspace":
			out.Workspaces = append(out.Workspaces, m.workspace())
		case "hierarchy_node":
			out.Nodes = append(out.Nodes, m.ResourceID)
		case "board":
			out.Boards = append(out.Boards, m.ResourceID)
		}
	}
	if len(out.Nodes) > 0 {
		nodes, boards, err := s.repo.NodesAndBoardsBelow(ctx, tenantID, out.Nodes)
		if err != nil {
			return ReadScope{}, err
		}
		out.Nodes, out.Boards = nodes, append(out.Boards, boards...)
	}
	return out, nil
}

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

// Reader is an Enforcer that also resolves what the caller may read.
type Reader interface {
	Enforcer
	ReadScope(ctx context.Context, tenantID string) (dpolicy.ReadScope, error)
}

// AsRecipient returns a context in which ReadScope gives what somebody other
// than the caller may read, as of now. It is not for authorizing changes.
func AsRecipient(ctx context.Context, tenantID, identityID string) context.Context {
	return appctx.WithIdentity(WithRequestMemo(ctx), appctx.IdentityContext{ID: identityID, TenantID: tenantID, Type: appctx.ActorHuman})
}

// LimitsReading reports whether the tenant limits reading.
func (s *Service) LimitsReading(ctx context.Context, tenantID string) (bool, error) {
	return s.limited(ctx, tenantID)
}

// WithReadLimits gives the service the tenants' setting from memory. Without it
// ReadScope asks the repository, one more query per request.
func WithReadLimits(limits ReadLimits) Option {
	return func(s *Service) { s.limits = limits }
}

// ReadScope resolves what the caller may read in the tenant. It costs nothing
// while the tenant does not limit reading. An error means that the caller may
// read nothing. That includes a missing identity: unlike Authorize, ReadScope
// does not take it for the system, so that a path which forgets the caller
// shows nothing. Work of the platform itself passes ActorSystem.
func (s *Service) ReadScope(ctx context.Context, tenantID string) (dpolicy.ReadScope, error) {
	limited, err := s.limited(ctx, tenantID)
	if err != nil {
		return dpolicy.ReadScope{}, err
	}
	if !limited {
		return dpolicy.ReadScope{All: true}, nil
	}
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return dpolicy.ReadScope{}, apperrors.Unauthorized("authentication required")
	}
	if idn.Type == appctx.ActorSystem {
		return dpolicy.ReadScope{All: true}, nil
	}
	return s.resolveReadScope(ctx, tenantID, idn.ID)
}

func (s *Service) limited(ctx context.Context, tenantID string) (bool, error) {
	if s.limits == nil {
		return s.repo.LimitsReading(ctx, tenantID)
	}
	return s.limits.Limited(tenantID)
}

// resolveReadScope reads the memberships and roles that authorization reads too,
// and one more statement for a caller with node memberships. The request memo
// keeps all of them.
func (s *Service) resolveReadScope(ctx context.Context, tenantID, identityID string) (dpolicy.ReadScope, error) {
	held, err := s.scopeForIdentity(ctx, tenantID, identityID)
	if err != nil {
		return dpolicy.ReadScope{}, err
	}
	roles, err := s.repo.RolesByKeys(ctx, tenantID, held.RoleKeys)
	if err != nil {
		return dpolicy.ReadScope{}, err
	}
	return readScopeOf(held.Memberships, roles, func(nodeIDs []string) (nodes, boards []string, err error) {
		return s.repo.NodesAndBoardsBelow(ctx, tenantID, nodeIDs)
	})
}

// readScopeOf is the scope of somebody with these memberships. roles holds at
// least the roles they name; below is asked once, and only for node memberships.
func readScopeOf(memberships []MembershipRow, roles []dpolicy.Role, below func(nodeIDs []string) (nodes, boards []string, err error)) (dpolicy.ReadScope, error) {
	views := func(m MembershipRow) bool {
		return slices.ContainsFunc(roles, func(r dpolicy.Role) bool {
			return slices.Contains(m.RoleKeys, r.Key) && hasPermission(r.Permissions, dpolicy.ActionView)
		})
	}
	var out dpolicy.ReadScope
	for _, m := range memberships {
		if !views(m) {
			continue
		}
		if m.tenantWide() {
			return dpolicy.ReadScope{All: true}, nil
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
		nodes, boards, err := below(out.Nodes)
		if err != nil {
			return dpolicy.ReadScope{}, err
		}
		out.Nodes, out.Boards = nodes, append(out.Boards, boards...)
	}
	return out, nil
}

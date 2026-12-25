package policy

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

// ReportIdentity is an identity with at least one membership that is not
// tenant-wide; nobody else is affected by scoped role resolution.
type ReportIdentity struct {
	ID, TenantID, Type, Name, Status string
}

// ReportResource is one object access is checked on. Label is a name or number
// for people; it never holds task titles or other content.
type ReportResource struct {
	Kind, Label string // Kind: workspace | node | board | task | entity
	Res         dpolicy.Resource
}

// AccessSource lists what the access report compares. It only reads.
type AccessSource interface {
	ScopedIdentities(ctx context.Context) ([]ReportIdentity, error)
	ReportResources(ctx context.Context, tenantID string) ([]ReportResource, error)
	RoleActions(ctx context.Context, tenantID string) ([]string, error)
	StaleMemberships(ctx context.Context) ([]StaleMembership, error)
}

// StaleMembership is held on a node that no longer exists. It grants nothing
// now. Its roles used to count wherever another membership gave access, and
// what that was cannot be compared: the memberships are listed instead.
type StaleMembership struct {
	Identity ReportIdentity
	NodeID   string
	RoleKeys []string
}

// AccessChanges is the result of an access report.
type AccessChanges struct {
	Checked int // identities compared
	Lost    []LostAccess
	Stale   []StaleMembership
}

// LostAccess is what one identity may no longer do on one resource.
type LostAccess struct {
	Identity ReportIdentity
	Resource ReportResource
	Actions  []string
}

// AccessReport lists the actions each identity was allowed while roles counted
// outside their scope, and is not allowed now that they do not. It evaluates
// both rules with the engine Authorize uses. A lookup error fails the report:
// a partial list would read as "nothing else changes".
func (s *Service) AccessReport(ctx context.Context, src AccessSource) (*AccessChanges, error) {
	identities, err := src.ScopedIdentities(ctx)
	if err != nil {
		return nil, err
	}
	stale, err := src.StaleMemberships(ctx)
	if err != nil {
		return nil, err
	}
	out := &AccessChanges{Checked: len(identities), Stale: stale}
	resources := map[string][]ReportResource{}
	actions := map[string][]string{}
	ctx = WithRequestMemo(ctx)
	for _, who := range identities {
		if _, ok := resources[who.TenantID]; !ok {
			if resources[who.TenantID], err = src.ReportResources(ctx, who.TenantID); err != nil {
				return nil, err
			}
			granted, err := src.RoleActions(ctx, who.TenantID)
			if err != nil {
				return nil, err
			}
			all := append(slices.Clone(dpolicy.Actions), granted...)
			slices.Sort(all)
			actions[who.TenantID] = slices.DeleteFunc(slices.Compact(all), func(a string) bool { return a == "*" })
		}
		as := appctx.WithIdentity(ctx, appctx.IdentityContext{ID: who.ID, TenantID: who.TenantID, Type: appctx.ActorType(who.Type)})
		for _, r := range resources[who.TenantID] {
			var gone []string
			for _, action := range actions[who.TenantID] {
				for _, check := range checksFor(action, r) {
					before := s.decide(as, action, check.res.Type, check.res, true)
					after := s.decide(as, action, check.res.Type, check.res, false)
					if err := cmp.Or(before.Err, after.Err); err != nil {
						return nil, fmt.Errorf("check %s on %s %s: %w", action, r.Kind, r.Label, err)
					}
					if before.Allowed && !after.Allowed {
						gone = append(gone, check.name)
					}
				}
			}
			if len(gone) > 0 {
				out.Lost = append(out.Lost, LostAccess{Identity: who, Resource: r, Actions: slices.Compact(gone)})
			}
		}
	}
	return out, nil
}

type reportCheck struct {
	name string
	res  dpolicy.Resource
}

// checksFor returns the shapes in which services ask about action on r.
// Delegations and handoff notes name a task by id alone. Reading a board is
// asked twice: for its definition, and for the cards and activity on it.
func checksFor(action string, r ReportResource) []reportCheck {
	checks := []reportCheck{{action, r.Res}}
	switch {
	case r.Kind == "workspace":
		// What is on no node or board, and what is about to be created.
		checks = nil
		for _, kind := range []string{"board", "task", "entity"} {
			res := r.Res
			res.Type = kind
			checks = append(checks, reportCheck{action, res})
		}
	case r.Kind == "task" && (action == dpolicy.ActionDelegate || action == dpolicy.ActionComment):
		byID := dpolicy.Resource{Type: "task", ID: r.Res.ID, TenantID: r.Res.TenantID, AnyMembership: true}
		if action == dpolicy.ActionDelegate {
			return []reportCheck{{action, byID}}
		}
		return append(checks, reportCheck{"handoff", byID})
	case r.Kind == "board":
		definition := r.Res
		definition.NodeID, definition.BoardID = nil, nil
		if action != dpolicy.ActionView {
			return []reportCheck{{action, definition}}
		}
		return []reportCheck{{action, definition}, {"view content", r.Res}}
	}
	return checks
}

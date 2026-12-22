// Package policytest provides policy enforcers for service tests: the real
// policy engine over the seeded roles, so tests check decisions, not mocks.
package policytest

import (
	"context"
	"strings"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

// Tenant is the tenant every identity made by Context belongs to.
const Tenant = "t1"

// AllowAll permits everything, for tests that are not about authorization.
type AllowAll struct{}

func (AllowAll) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true}
}

// permissions mirrors the roles seeded by migrations/000002_seed_demo.
var permissions = map[string][]string{
	"tenant_admin": {"*"},
	"member":       {"view", "create", "edit", "assign", "move", "comment", "attach", "transition"},
	"viewer":       {"view"},
	"agent_worker": {"view", "claim", "transition", "comment", "attach", "execute"},
}

// repo derives memberships from the identity id: "member" holds the role on
// the tenant, "member@n1" on hierarchy node n1 and "member@board:b1" on board b1.
type repo struct {
	apppolicy.Repository
	parents map[string]string
}

// New returns the policy engine over a node tree given as child -> parent.
func New(parents map[string]string) apppolicy.Enforcer {
	return apppolicy.NewService(repo{parents: parents})
}

// Context returns a request context for the identity described by who.
func Context(who string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: who, TenantID: Tenant, Type: appctx.ActorHuman})
}

func (repo) MembershipsForIdentity(_ context.Context, _, who string) ([]apppolicy.MembershipRow, error) {
	role, scope, scoped := strings.Cut(who, "@")
	row := apppolicy.MembershipRow{ResourceType: "tenant", RoleKeys: []string{role}}
	if board, ok := strings.CutPrefix(scope, "board:"); ok {
		row.ResourceType, row.ResourceID = "board", board
	} else if scoped {
		row.ResourceType, row.ResourceID = "hierarchy_node", scope
	}
	return []apppolicy.MembershipRow{row}, nil
}

func (repo) RolesByKeys(_ context.Context, _ string, keys []string) ([]dpolicy.Role, error) {
	var out []dpolicy.Role
	for _, k := range keys {
		if p, ok := permissions[k]; ok {
			out = append(out, dpolicy.Role{Key: k, Permissions: p})
		}
	}
	return out, nil
}

func (repo) ListRules(context.Context, string) ([]dpolicy.Rule, error) { return nil, nil }

func (r repo) AncestorIDs(_ context.Context, _, nodeID string) ([]string, error) {
	var out []string
	for p := r.parents[nodeID]; p != ""; p = r.parents[p] {
		out = append(out, p)
	}
	return out, nil
}

func (r repo) SubtreeIDs(ctx context.Context, tenantID, rootID string, _ int) ([]string, error) {
	out := []string{rootID}
	for child := range r.parents {
		ancestors, _ := r.AncestorIDs(ctx, tenantID, child)
		for _, a := range ancestors {
			if a == rootID {
				out = append(out, child)
			}
		}
	}
	return out, nil
}

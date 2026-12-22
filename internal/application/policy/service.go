// Package policy implements the hybrid authorization engine (PRD 17):
// RBAC via configurable roles, ABAC via declarative rules, resource scoping
// via memberships and hierarchy inheritance, with explainable decisions.
package policy

import (
	"context"
	"encoding/json"
	"fmt"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// MembershipRow is a flat membership view used for scope resolution.
type MembershipRow struct {
	ResourceType string
	ResourceID   string
	WorkspaceID  string
	RoleKeys     []string
}

// Repository abstracts policy persistence.
type Repository interface {
	RolesByKeys(ctx context.Context, tenantID string, keys []string) ([]dpolicy.Role, error)
	ListRules(ctx context.Context, tenantID string) ([]dpolicy.Rule, error)
	MembershipsForIdentity(ctx context.Context, tenantID, identityID string) ([]MembershipRow, error)
	AncestorIDs(ctx context.Context, tenantID, nodeID string) ([]string, error)
	SubtreeIDs(ctx context.Context, tenantID, rootID string, limit int) ([]string, error)
	ProfileCapabilities(ctx context.Context, tenantID, identityID string) ([]string, error)
}

// Enforcer is the authorization boundary used by all application services.
type Enforcer interface {
	Authorize(ctx context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision
}

// Service is the concrete policy engine.
type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: memoRepository{repo}}
}

var _ Enforcer = (*Service)(nil)

// DenyError converts a Decision into a Forbidden application error when the
// decision was not allowed. Services call this after Authorize.
func DenyError(dec dpolicy.Decision) error {
	if dec.Allowed {
		return nil
	}
	return apperrors.Forbidden("forbidden: %s", dec.Reason)
}

// RequireTenant authorizes action on a tenant-level resource and returns a
// Forbidden error on denial. It is the guard for tenant administration: only
// tenant-scoped memberships count, a role held on a workspace, node or board
// does not.
func RequireTenant(ctx context.Context, e Enforcer, action, resourceType, tenantID string) error {
	return DenyError(e.Authorize(ctx, action, resourceType, dpolicy.Resource{Type: resourceType, TenantID: tenantID}))
}

// Require authorizes action on one resource and returns a Forbidden error on
// denial.
func Require(ctx context.Context, e Enforcer, action string, res dpolicy.Resource) error {
	return DenyError(e.Authorize(ctx, action, res.Type, res))
}

// ScopeInfo summarizes which resources an identity can reach.
type ScopeInfo struct {
	AllNodes     bool
	NodeIDs      map[string]bool
	WorkspaceIDs map[string]bool
	RoleKeys     []string
	// TenantRoleKeys is the subset of RoleKeys held through tenant-scoped
	// memberships; only these count for tenant-level resources.
	TenantRoleKeys []string
}

// ScopeFor resolves the access scope of the authenticated identity.
func (s *Service) ScopeFor(ctx context.Context, tenantID string) (ScopeInfo, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return ScopeInfo{}, fmt.Errorf("authentication required")
	}
	return s.scopeForIdentity(ctx, tenantID, idn.ID)
}

func (s *Service) scopeForIdentity(ctx context.Context, tenantID, identityID string) (ScopeInfo, error) {
	rows, err := s.repo.MembershipsForIdentity(ctx, tenantID, identityID)
	if err != nil {
		return ScopeInfo{}, err
	}
	info := ScopeInfo{NodeIDs: map[string]bool{}, WorkspaceIDs: map[string]bool{}}
	for _, m := range rows {
		info.RoleKeys = append(info.RoleKeys, m.RoleKeys...)
		switch m.ResourceType {
		case "tenant", "":
			info.AllNodes = true
			info.TenantRoleKeys = append(info.TenantRoleKeys, m.RoleKeys...)
		case "workspace":
			if m.ResourceID != "" {
				info.WorkspaceIDs[m.ResourceID] = true
			} else if m.WorkspaceID != "" {
				info.WorkspaceIDs[m.WorkspaceID] = true
			}
		case "hierarchy_node":
			// Expand membership to the whole subtree (PRD 17.4 inheritance).
			ids, err := s.repo.SubtreeIDs(ctx, tenantID, m.ResourceID, 10000)
			if err == nil {
				for _, id := range ids {
					info.NodeIDs[id] = true
				}
			} else {
				info.NodeIDs[m.ResourceID] = true
			}
		case "board":
			// Board-scoped roles only grant permissions on that board.
			info.NodeIDs["board:"+m.ResourceID] = true
		}
	}
	return info, nil
}

// Authorize evaluates an authorization request (PRD 17.1). Decisions are
// explainable: the matched roles and rules are returned (PRD 17.4).
func (s *Service) Authorize(ctx context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok || idn.Type == appctx.ActorSystem {
		return dpolicy.Decision{Allowed: true, Reason: "system actor"}
	}

	scope, err := s.scopeForIdentity(ctx, res.TenantID, idn.ID)
	if err != nil {
		return dpolicy.Decision{Allowed: false, Reason: "failed to resolve scope: " + err.Error(), Err: err}
	}
	if len(scope.RoleKeys) == 0 && !scope.AllNodes {
		return dpolicy.Decision{Allowed: false, Reason: "caller has no membership in this tenant"}
	}

	// 1. Membership scope check: the resource must be inside the subject scope.
	if !s.inScope(ctx, res, scope) {
		return dpolicy.Decision{Allowed: false, Reason: "resource is outside the caller's membership scope"}
	}

	roleKeys := scope.RoleKeys
	if tenantLevel(res) {
		roleKeys = scope.TenantRoleKeys
	}

	matched := []string{}

	// 2. Deny rules take precedence (PRD 17.1).
	// Rules that cannot be read may contain a deny, so the request is denied.
	rules, err := s.repo.ListRules(ctx, res.TenantID)
	if err != nil {
		return dpolicy.Decision{Allowed: false, Reason: "failed to load policy rules", Err: err}
	}
	for _, r := range rules {
		if r.Effect != "deny" || !ruleApplies(r, action, resourceType) {
			continue
		}
		if ok, _ := s.evalCondition(ctx, res, r, scope); ok {
			return dpolicy.Decision{Allowed: false, Reason: "denied by rule " + r.Key, MatchedRules: []string{r.Key}}
		}
	}

	// 3. RBAC: role permission sets resolved from memberships.
	roles, err := s.repo.RolesByKeys(ctx, res.TenantID, roleKeys)
	if err != nil {
		return dpolicy.Decision{Allowed: false, Reason: "failed to resolve roles", Err: err}
	}
	for _, role := range roles {
		if hasPermission(role.Permissions, action) {
			matched = append(matched, "role:"+role.Key)
		}
	}
	if len(matched) > 0 {
		return dpolicy.Decision{Allowed: true, Reason: "granted by roles", MatchedRules: matched}
	}

	// 4. ABAC allow rules.
	for _, r := range rules {
		if r.Effect != "allow" || !ruleApplies(r, action, resourceType) {
			continue
		}
		if ok, _ := s.evalCondition(ctx, res, r, scope); ok {
			return dpolicy.Decision{Allowed: true, Reason: "granted by rule " + r.Key, MatchedRules: []string{r.Key}}
		}
	}

	return dpolicy.Decision{
		Allowed: false,
		Reason:  fmt.Sprintf("no role or rule grants %q on %s", action, resourceType),
	}
}

// AuthorizeRoleGrant checks that the caller may hand out roleKeys: every key
// must exist in the tenant, and every permission it carries must be one the
// caller holds through a tenant-scoped membership. It complements, and does
// not replace, the manage_permissions check on the membership itself.
func (s *Service) AuthorizeRoleGrant(ctx context.Context, tenantID string, roleKeys []string) error {
	granted, err := s.repo.RolesByKeys(ctx, tenantID, roleKeys)
	if err != nil {
		return err
	}
	known := map[string]bool{}
	for _, role := range granted {
		known[role.Key] = true
	}
	for _, key := range roleKeys {
		if !known[key] {
			return apperrors.Validation("unknown role key %q", key)
		}
	}
	if appctx.IsSystem(ctx) {
		return nil
	}
	scope, err := s.ScopeFor(ctx, tenantID)
	if err != nil {
		return err
	}
	held, err := s.repo.RolesByKeys(ctx, tenantID, scope.TenantRoleKeys)
	if err != nil {
		return err
	}
	var own []string
	for _, role := range held {
		own = append(own, role.Permissions...)
	}
	for _, role := range granted {
		for _, perm := range role.Permissions {
			if !hasPermission(own, perm) {
				return apperrors.Forbidden("forbidden: role %q carries permission %q, which you do not hold tenant-wide", role.Key, perm)
			}
		}
	}
	return nil
}

// tenantLevel reports whether only tenant-scoped memberships count for res.
func tenantLevel(res dpolicy.Resource) bool {
	return res.NodeID == nil && res.BoardID == nil && !res.AnyMembership
}

func (s *Service) inScope(ctx context.Context, res dpolicy.Resource, scope ScopeInfo) bool {
	if tenantLevel(res) {
		return scope.AllNodes
	}
	if res.NodeID == nil && res.BoardID == nil {
		// AnyMembership resource: a membership of any scope suffices.
		return scope.AllNodes || len(scope.WorkspaceIDs) > 0 || len(scope.NodeIDs) > 0
	}
	for nodeID := range scope.NodeIDs {
		if res.NodeID != nil && nodeID == *res.NodeID {
			return true
		}
		if res.BoardID != nil && nodeID == "board:"+*res.BoardID {
			return true
		}
	}
	// Node inheritance: a membership on any ancestor covers descendants.
	if res.NodeID != nil && !scope.AllNodes {
		ancestors, err := s.repo.AncestorIDs(ctx, res.TenantID, *res.NodeID)
		if err == nil {
			for _, a := range ancestors {
				if scope.NodeIDs[a] {
					return true
				}
			}
		}
	}
	return scope.AllNodes
}

func (s *Service) evalCondition(ctx context.Context, res dpolicy.Resource, r dpolicy.Rule, scope ScopeInfo) (bool, error) {
	switch r.Condition {
	case dpolicy.CondIsAssignee:
		ids, _ := toStringSlice(res.Attributes["assignee_ids"])
		idn, _ := appctx.IdentityFrom(ctx)
		for _, id := range ids {
			if id == idn.ID {
				return true, nil
			}
		}
		return false, nil
	case dpolicy.CondIsCreator:
		idn, _ := appctx.IdentityFrom(ctx)
		v, _ := res.Attributes["creator_id"].(string)
		return v == idn.ID, nil
	case dpolicy.CondSameNode:
		if res.NodeID == nil {
			return false, nil
		}
		return scope.NodeIDs[*res.NodeID], nil
	case dpolicy.CondInNodeSubtree:
		if res.NodeID == nil {
			return false, nil
		}
		if scope.AllNodes || scope.NodeIDs[*res.NodeID] {
			return true, nil
		}
		ancestors, err := s.repo.AncestorIDs(ctx, res.TenantID, *res.NodeID)
		if err != nil {
			return false, err
		}
		for _, a := range ancestors {
			if scope.NodeIDs[a] {
				return true, nil
			}
		}
		return false, nil
	case dpolicy.CondIdentityTypeIs:
		idn, _ := appctx.IdentityFrom(ctx)
		var want string
		_ = json.Unmarshal(r.ConditionValue, &want)
		return want == "" || want == string(idn.Type), nil
	case dpolicy.CondHasCapability:
		var want string
		_ = json.Unmarshal(r.ConditionValue, &want)
		caps, _ := s.repo.ProfileCapabilities(ctx, res.TenantID, mustCaller(ctx))
		for _, c := range caps {
			if c == want {
				return true, nil
			}
		}
		return false, nil
	case dpolicy.CondAttributeEquals:
		var want any
		_ = json.Unmarshal(r.ConditionValue, &want)
		return fmtAny(res.Attributes[r.ConditionField]) == fmtAny(want), nil
	default:
		return false, fmt.Errorf("unknown condition %q", r.Condition)
	}
}

func mustCaller(ctx context.Context) string {
	if idn, ok := appctx.IdentityFrom(ctx); ok {
		return idn.ID
	}
	return ""
}

// ListRules exposes the rule set for administration endpoints.
func (s *Service) ListRules(ctx context.Context, tenantID string, page pagination.PageRequest) ([]dpolicy.Rule, int64, error) {
	rules, err := s.repo.ListRules(ctx, tenantID)
	if err != nil {
		return nil, 0, err
	}
	n := page.Normalize()
	total := int64(len(rules))
	if n.Offset > len(rules) {
		rules = nil
	} else {
		rules = rules[n.Offset:]
	}
	if len(rules) > n.Limit {
		rules = rules[:n.Limit]
	}
	if rules == nil {
		rules = []dpolicy.Rule{}
	}
	return rules, total, nil
}

func ruleApplies(r dpolicy.Rule, action, resourceType string) bool {
	if len(r.Actions) > 0 && !contains(r.Actions, action) && !contains(r.Actions, "*") {
		return false
	}
	if r.ResourceType != "" && r.ResourceType != resourceType {
		return false
	}
	return true
}

func hasPermission(perms []string, action string) bool {
	for _, p := range perms {
		if p == action || p == "*" {
			return true
		}
	}
	return false
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func toStringSlice(v any) ([]string, bool) {
	switch t := v.(type) {
	case []string:
		return t, true
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out, true
	default:
		return nil, false
	}
}

func fmtAny(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprintf("%v", t)
	}
}

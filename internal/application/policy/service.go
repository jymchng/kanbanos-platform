// Package policy implements the hybrid authorization engine (PRD 17):
// RBAC via configurable roles, ABAC via declarative rules, resource scoping
// via memberships and hierarchy inheritance, with explainable decisions.
package policy

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// MembershipRow is a flat membership view used for scope resolution.
// WorkspaceID is the workspace the membership's scope lies in.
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
	Placement(ctx context.Context, tenantID string, ref PlaceRef) (Placement, error)
	ProfileCapabilities(ctx context.Context, tenantID, identityID string) ([]string, error)
	// LimitsReading reports tenants.limit_reading.
	LimitsReading(ctx context.Context, tenantID string) (bool, error)
	// NodesAndBoardsBelow returns the given nodes with every node below them,
	// and the boards those nodes own.
	NodesAndBoardsBelow(ctx context.Context, tenantID string, nodeIDs []string) (nodes, boards []string, err error)
}

// Enforcer is the authorization boundary used by all application services.
type Enforcer interface {
	Authorize(ctx context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision
}

// Service is the concrete policy engine.
type Service struct {
	repo   Repository
	limits ReadLimits
}

// Option configures NewService.
type Option func(*Service)

func NewService(repo Repository, opts ...Option) *Service {
	s := &Service{repo: memoRepository{repo}}
	for _, opt := range opts {
		opt(s)
	}
	return s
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

// ScopeInfo summarizes the memberships an identity holds.
type ScopeInfo struct {
	Memberships []MembershipRow
	// AllNodes is set by a tenant-scoped membership.
	AllNodes bool
	// RoleKeys is every role held anywhere. A role counts for a resource only
	// when its membership covers that resource, see MembershipRow.covers.
	RoleKeys []string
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
	info := ScopeInfo{Memberships: rows}
	for _, m := range rows {
		info.RoleKeys = append(info.RoleKeys, m.RoleKeys...)
		if m.tenantWide() {
			info.AllNodes = true
			info.TenantRoleKeys = append(info.TenantRoleKeys, m.RoleKeys...)
		}
	}
	return info, nil
}

// Authorize evaluates an authorization request (PRD 17.1). Decisions are
// explainable: the matched roles and rules are returned (PRD 17.4). Only roles
// from memberships that cover the resource count.
func (s *Service) Authorize(ctx context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision {
	dec := s.decide(ctx, action, resourceType, res, false)
	if dec.Err != nil && ctx.Err() == nil {
		// The caller only gets the reason.
		slog.Error("authorization could not be decided", "request_id", appctx.RequestIDFrom(ctx), "action", action, "error", dec.Err)
	}
	return dec
}

// decide implements Authorize. With pooled set it answers as releases before
// scoped role resolution did, when every role counted wherever the caller had
// access at all; only the access report asks for that.
func (s *Service) decide(ctx context.Context, action, resourceType string, res dpolicy.Resource, pooled bool) dpolicy.Decision {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok || idn.Type == appctx.ActorSystem {
		return dpolicy.Decision{Allowed: true, Reason: "system actor"}
	}

	scope, err := s.scopeForIdentity(ctx, res.TenantID, idn.ID)
	if err != nil {
		return dpolicy.Decision{Allowed: false, Reason: "failed to resolve scope", Err: err}
	}
	if len(scope.RoleKeys) == 0 && !scope.AllNodes {
		return dpolicy.Decision{Allowed: false, Reason: "caller has no membership in this tenant"}
	}
	at, err := s.place(ctx, action, res, scope)
	if err != nil {
		return dpolicy.Decision{Allowed: false, Reason: "failed to locate the resource", Err: err}
	}

	// 1. Membership scope check: the resource must be inside the subject scope.
	if !inScope(res, scope, at) {
		return dpolicy.Decision{Allowed: false, Reason: "resource is outside the caller's membership scope"}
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
		applies, err := s.evalCondition(ctx, res, r, scope, at)
		if err != nil {
			return dpolicy.Decision{Allowed: false, Reason: "failed to evaluate rule " + r.Key, Err: err}
		}
		if applies {
			return dpolicy.Decision{Allowed: false, Reason: "denied by rule " + r.Key, MatchedRules: []string{r.Key}}
		}
	}

	// 3. RBAC: role permission sets from the memberships that cover the resource.
	roles, elsewhere, err := s.rolesOn(ctx, action, res, scope, at, pooled)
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

	// 4. ABAC allow rules. One that cannot be evaluated grants nothing.
	var ruleErr error
	for _, r := range rules {
		if r.Effect != "allow" || !ruleApplies(r, action, resourceType) {
			continue
		}
		ok, err := s.evalCondition(ctx, res, r, scope, at)
		if err != nil {
			ruleErr = err
		} else if ok {
			return dpolicy.Decision{Allowed: true, Reason: "granted by rule " + r.Key, MatchedRules: []string{r.Key}}
		}
	}

	reason := fmt.Sprintf("no role or rule grants %q on %s", action, resourceType)
	if slices.ContainsFunc(elsewhere, func(r dpolicy.Role) bool { return hasPermission(r.Permissions, action) }) {
		reason += "; a role held on another scope does not apply here"
	}
	return dpolicy.Decision{Allowed: false, Reason: reason, Err: ruleErr}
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

func (s *Service) evalCondition(ctx context.Context, res dpolicy.Resource, r dpolicy.Rule, scope ScopeInfo, at Placement) (bool, error) {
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
		return res.NodeID != nil && scope.nodeMembershipOn(at.NodePath), nil
	case dpolicy.CondInNodeSubtree:
		return res.NodeID != nil && (scope.AllNodes || scope.nodeMembershipOn(at.NodePath)), nil
	case dpolicy.CondIdentityTypeIs:
		idn, _ := appctx.IdentityFrom(ctx)
		var want string
		_ = json.Unmarshal(r.ConditionValue, &want)
		return want == "" || want == string(idn.Type), nil
	case dpolicy.CondHasCapability:
		var want string
		_ = json.Unmarshal(r.ConditionValue, &want)
		caps, err := s.repo.ProfileCapabilities(ctx, res.TenantID, mustCaller(ctx))
		if err != nil {
			return false, err
		}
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
		return false, nil // a rule with an unknown condition never applies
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

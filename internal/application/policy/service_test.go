package policy_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

type fakePolicyRepo struct {
	memberships map[string][]apppolicy.MembershipRow // identityID -> rows
	roles       map[string]dpolicy.Role              // role key -> role
	rules       []dpolicy.Rule
	subtrees    map[string][]string // nodeID -> subtree node ids
	ancestors   map[string][]string // nodeID -> ancestor ids
	caps        map[string][]string // identityID -> capabilities
}

func (f *fakePolicyRepo) RolesByKeys(_ context.Context, _ string, keys []string) ([]dpolicy.Role, error) {
	out := []dpolicy.Role{}
	for _, k := range keys {
		if r, ok := f.roles[k]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}
func (f *fakePolicyRepo) ListRules(_ context.Context, _ string) ([]dpolicy.Rule, error) {
	return f.rules, nil
}
func (f *fakePolicyRepo) MembershipsForIdentity(_ context.Context, _ string, identityID string) ([]apppolicy.MembershipRow, error) {
	return f.memberships[identityID], nil
}
func (f *fakePolicyRepo) AncestorIDs(_ context.Context, _ string, nodeID string) ([]string, error) {
	return f.ancestors[nodeID], nil
}
func (f *fakePolicyRepo) SubtreeIDs(_ context.Context, _ string, rootID string, _ int) ([]string, error) {
	return f.subtrees[rootID], nil
}
func (f *fakePolicyRepo) ProfileCapabilities(_ context.Context, _ string, identityID string) ([]string, error) {
	return f.caps[identityID], nil
}

func humanCtx(identityID string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: identityID, TenantID: "t1", Type: appctx.ActorHuman,
	})
}

func roleMember() dpolicy.Role {
	return dpolicy.Role{Key: "member", Permissions: []string{"view", "edit", "comment", "transition"}}
}

func tenantMembership(roles ...string) apppolicy.MembershipRow {
	return apppolicy.MembershipRow{ResourceType: "tenant", ResourceID: "t1", RoleKeys: roles}
}

func taskResource() dpolicy.Resource {
	return dpolicy.Resource{Type: "task", ID: "task-1", TenantID: "t1"}
}

func TestSystemActorAllowedWithoutIdentity(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{})
	dec := svc.Authorize(context.Background(), dpolicy.ActionDelete, "task", taskResource())
	if !dec.Allowed {
		t.Fatalf("unauthenticated context (background worker/system actor) must be allowed, got %+v", dec)
	}
}

func TestExplicitSystemActorAllowed(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{})
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "svc-1", TenantID: "t1", Type: appctx.ActorSystem,
	})
	dec := svc.Authorize(ctx, dpolicy.ActionConfigure, "board", taskResource())
	if !dec.Allowed || dec.Reason != "system actor" {
		t.Fatalf("system actor decision = %+v", dec)
	}
}

func TestNoMembershipDenied(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{roles: map[string]dpolicy.Role{"member": roleMember()}})
	dec := svc.Authorize(humanCtx("stranger"), dpolicy.ActionView, "task", taskResource())
	if dec.Allowed {
		t.Fatalf("identity without membership must be denied, got %+v", dec)
	}
	if !contains(dec.Reason, "no membership in this tenant") {
		t.Errorf("reason should explain the missing membership: %q", dec.Reason)
	}
}

func TestTenantMembershipGrantsRolePermission(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{
			"u1": {tenantMembership("member")},
		},
		roles: map[string]dpolicy.Role{"member": roleMember()},
	})
	dec := svc.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task", taskResource())
	if !dec.Allowed {
		t.Fatalf("member role must grant edit, got %+v", dec)
	}
	if len(dec.MatchedRules) == 0 {
		t.Fatalf("decision must be explainable (MatchedRules non-empty), got %+v", dec)
	}
	found := false
	for _, m := range dec.MatchedRules {
		if m == "role:member" {
			found = true
		}
	}
	if !found {
		t.Errorf("matched rules should include role:member, got %v", dec.MatchedRules)
	}

	// Same role must not grant an unlisted permission.
	dec = svc.Authorize(humanCtx("u1"), dpolicy.ActionManagePerms, "task", taskResource())
	if dec.Allowed {
		t.Fatalf("member role must not grant manage_permissions, got %+v", dec)
	}
}

func TestWildcardRolePermission(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{
			"admin1": {tenantMembership("tenant_admin")},
		},
		roles: map[string]dpolicy.Role{
			"tenant_admin": {Key: "tenant_admin", Permissions: []string{"*"}},
		},
	})
	dec := svc.Authorize(humanCtx("admin1"), dpolicy.ActionDelete, "task", taskResource())
	if !dec.Allowed {
		t.Fatalf("wildcard permission must grant delete, got %+v", dec)
	}
}

func TestNodeScopedMembershipGrantsWithinSubtree(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{
			"u1": {{ResourceType: "hierarchy_node", ResourceID: "n1", RoleKeys: []string{"member"}}},
		},
		roles:    map[string]dpolicy.Role{"member": roleMember()},
		subtrees: map[string][]string{"n1": {"n1", "n2", "n3"}},
	})

	node := func(id string) dpolicy.Resource {
		n := id
		return dpolicy.Resource{Type: "task", ID: "task-1", TenantID: "t1", NodeID: &n}
	}
	if dec := svc.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task", node("n2")); !dec.Allowed {
		t.Fatalf("edit inside the membership subtree must be allowed, got %+v", dec)
	}
	if dec := svc.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task", node("n3")); !dec.Allowed {
		t.Fatalf("edit on a deeper subtree node must be allowed, got %+v", dec)
	}
}

func TestNodeScopedMembershipDeniesUnrelatedNode(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{
			"u1": {{ResourceType: "hierarchy_node", ResourceID: "n1", RoleKeys: []string{"member"}}},
		},
		roles: map[string]dpolicy.Role{"member": roleMember()},
		subtrees: map[string][]string{
			"n1": {"n1", "n2"},
			"n9": {"n9"},
		},
		ancestors: map[string][]string{"n9": {}},
	})
	n9 := "n9"
	dec := svc.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task",
		dpolicy.Resource{Type: "task", ID: "task-9", TenantID: "t1", NodeID: &n9})
	if dec.Allowed {
		t.Fatalf("unrelated node must be denied, got %+v", dec)
	}
	if !contains(dec.Reason, "outside the caller's membership scope") {
		t.Errorf("reason should mention scope, got %q", dec.Reason)
	}

	// Ancestor inheritance: n9's ancestor chain includes the membership node.
	svc2 := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{
			"u1": {{ResourceType: "hierarchy_node", ResourceID: "n1", RoleKeys: []string{"member"}}},
		},
		roles: map[string]dpolicy.Role{"member": roleMember()},
		subtrees: map[string][]string{
			"n1": {"n1", "n2"},
			"n9": {"n9"},
		},
		ancestors: map[string][]string{"n9": {"n1"}},
	})
	dec = svc2.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task",
		dpolicy.Resource{Type: "task", ID: "task-9", TenantID: "t1", NodeID: &n9})
	if !dec.Allowed {
		t.Fatalf("membership on an ancestor node must cover descendants, got %+v", dec)
	}
}

func TestDenyRulePrecedenceOverRole(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{
			"u1": {tenantMembership("member")},
		},
		roles: map[string]dpolicy.Role{"member": roleMember()},
		rules: []dpolicy.Rule{{
			Key:            "deny_high_priority_edit",
			Effect:         "deny",
			Actions:        []string{"edit"},
			ResourceType:   "task",
			Condition:      dpolicy.CondAttributeEquals,
			ConditionField: "priority",
			ConditionValue: json.RawMessage(`"high"`),
		}},
	})
	res := taskResource()
	res.Attributes = map[string]any{"priority": "high"}

	dec := svc.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task", res)
	if dec.Allowed {
		t.Fatalf("deny rule must take precedence over role grant, got %+v", dec)
	}
	if !contains(dec.Reason, "denied by rule deny_high_priority_edit") {
		t.Errorf("reason should name the deny rule: %q", dec.Reason)
	}
	if len(dec.MatchedRules) != 1 || dec.MatchedRules[0] != "deny_high_priority_edit" {
		t.Errorf("matched rules should name the deny rule, got %v", dec.MatchedRules)
	}

	// With the condition not matching, the role grant applies.
	res.Attributes = map[string]any{"priority": "low"}
	if dec := svc.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task", res); !dec.Allowed {
		t.Fatalf("role grant must apply when the deny condition does not match, got %+v", dec)
	}
}

func TestDenyRuleSkippedForOtherActions(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{"u1": {tenantMembership("member")}},
		roles:       map[string]dpolicy.Role{"member": roleMember()},
		rules: []dpolicy.Rule{{
			Key:       "deny_archive",
			Effect:    "deny",
			Actions:   []string{"archive"},
			Condition: dpolicy.CondIsCreator,
		}},
	})
	dec := svc.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task", taskResource())
	if !dec.Allowed {
		t.Fatalf("deny rule scoped to archive must not affect edit, got %+v", dec)
	}
}

func TestABACAllowRuleWhenRoleLacksPermission(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{
			"u1": {tenantMembership("viewer")},
		},
		roles: map[string]dpolicy.Role{
			"viewer": {Key: "viewer", Permissions: []string{"view"}},
		},
		rules: []dpolicy.Rule{{
			Key:       "creator_can_edit",
			Effect:    "allow",
			Actions:   []string{"edit"},
			Condition: dpolicy.CondIsCreator,
		}},
	})

	creatorRes := taskResource()
	creatorRes.Attributes = map[string]any{"creator_id": "u1"}
	dec := svc.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task", creatorRes)
	if !dec.Allowed {
		t.Fatalf("is_creator allow rule must grant edit for the creator, got %+v", dec)
	}
	if !contains(dec.Reason, "granted by rule creator_can_edit") {
		t.Errorf("reason should name the granting rule: %q", dec.Reason)
	}
	if len(dec.MatchedRules) != 1 || dec.MatchedRules[0] != "creator_can_edit" {
		t.Errorf("matched rules should name the ABAC rule, got %v", dec.MatchedRules)
	}

	// A different creator: role lacks edit and the ABAC rule does not apply.
	otherRes := taskResource()
	otherRes.Attributes = map[string]any{"creator_id": "u2"}
	if dec := svc.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task", otherRes); dec.Allowed {
		t.Fatalf("non-creator must not be granted edit by the rule, got %+v", dec)
	}
}

func TestDenyBeatsABACAllow(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{"u1": {tenantMembership("viewer")}},
		roles:       map[string]dpolicy.Role{"viewer": {Key: "viewer", Permissions: []string{"view"}}},
		rules: []dpolicy.Rule{
			{
				Key:       "allow_creator",
				Effect:    "allow",
				Actions:   []string{"edit"},
				Condition: dpolicy.CondIsCreator,
			},
			{
				Key:            "deny_pinned",
				Effect:         "deny",
				Actions:        []string{"edit"},
				Condition:      dpolicy.CondAttributeEquals,
				ConditionField: "pinned",
				ConditionValue: json.RawMessage(`true`),
			},
		},
	})
	res := taskResource()
	res.Attributes = map[string]any{"creator_id": "u1", "pinned": true}
	dec := svc.Authorize(humanCtx("u1"), dpolicy.ActionEdit, "task", res)
	if dec.Allowed {
		t.Fatalf("deny rule must win over ABAC allow, got %+v", dec)
	}
	if !contains(dec.Reason, "deny_pinned") {
		t.Errorf("reason should name the deny rule: %q", dec.Reason)
	}
}

func TestDenyErrorConversion(t *testing.T) {
	if err := apppolicy.DenyError(dpolicy.Decision{Allowed: true}); err != nil {
		t.Fatalf("allowed decision must not produce an error, got %v", err)
	}
	err := apppolicy.DenyError(dpolicy.Decision{Allowed: false, Reason: "because"})
	if err == nil {
		t.Fatalf("denied decision must produce an error")
	}
	if !contains(err.Error(), "because") {
		t.Errorf("error should carry the decision reason: %v", err)
	}
}

func TestListRulesPaginates(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		rules: []dpolicy.Rule{
			{Key: "r1"}, {Key: "r2"}, {Key: "r3"},
		},
	})
	page, total, err := svc.ListRules(context.Background(), "t1", pagination.PageRequest{Limit: 2, Offset: 1})
	if err != nil {
		t.Fatalf("ListRules failed: %v", err)
	}
	if total != 3 {
		t.Fatalf("total = %d, want 3", total)
	}
	if len(page) != 2 || page[0].Key != "r2" {
		t.Fatalf("unexpected page: %+v", page)
	}
}

func agentCtx(identityID string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: identityID, TenantID: "t1", Type: appctx.ActorAgent,
	})
}

// Agent identities are authorized exactly like humans: by membership roles,
// not by identity type. An agent holding an admin role may configure boards.
func TestAgentIdentityWithAdminRoleAllowed(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{
			"agent-1": {tenantMembership("tenant_admin")},
		},
		roles: map[string]dpolicy.Role{
			"tenant_admin": {Key: "tenant_admin", Permissions: []string{"view", "create", "configure"}},
		},
	})
	dec := svc.Authorize(agentCtx("agent-1"), dpolicy.ActionConfigure, "board", dpolicy.Resource{Type: "board", TenantID: "t1"})
	if !dec.Allowed {
		t.Fatalf("agent with tenant_admin role must be allowed to configure boards, got %+v", dec)
	}
}

func TestAgentIdentityWithoutAdminRoleDenied(t *testing.T) {
	svc := apppolicy.NewService(&fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{
			"agent-2": {tenantMembership("agent_worker")},
		},
		roles: map[string]dpolicy.Role{
			"agent_worker": {Key: "agent_worker", Permissions: []string{"view", "claim", "transition"}},
		},
	})
	dec := svc.Authorize(agentCtx("agent-2"), dpolicy.ActionConfigure, "board", dpolicy.Resource{Type: "board", TenantID: "t1"})
	if dec.Allowed {
		t.Fatalf("agent without an admin role must not configure boards, got %+v", dec)
	}
}

func contains(s, sub string) bool {
	return strings.Contains(s, sub)
}

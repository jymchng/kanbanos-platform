package identity_test

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	appidentity "github.com/kanbanos/platform/internal/application/identity"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	didentity "github.com/kanbanos/platform/internal/domain/identity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/hash"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

const tenantID = "t1"

// memRepo is an in-memory identity repository that counts writes.
type memRepo struct {
	identities  map[string]*didentity.Identity
	credentials map[string]*didentity.Credential
	memberships map[string]*didentity.Membership
	writes      int
}

func (*memRepo) InTx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (r *memRepo) CreateIdentity(_ context.Context, i *didentity.Identity) error {
	r.writes++
	r.identities[i.ID] = i
	return nil
}
func (r *memRepo) GetIdentity(_ context.Context, tenant, id string) (*didentity.Identity, error) {
	if i, ok := r.identities[id]; ok && i.TenantID == tenant {
		c := *i
		return &c, nil
	}
	return nil, apperrors.NotFound("identity not found")
}
func (r *memRepo) GetIdentityByUsername(_ context.Context, tenant, username string) (*didentity.Identity, error) {
	for _, i := range r.identities {
		if i.TenantID == tenant && i.Username == username {
			return i, nil
		}
	}
	return nil, apperrors.NotFound("identity not found")
}
func (r *memRepo) ListIdentities(_ context.Context, tenant string, _ *didentity.IdentityType, _ string, _ pagination.PageRequest) ([]didentity.Identity, int64, error) {
	var out []didentity.Identity
	for _, i := range r.identities {
		if i.TenantID == tenant {
			out = append(out, *i)
		}
	}
	return out, int64(len(out)), nil
}
func (r *memRepo) ListIdentitiesByIDs(_ context.Context, tenant string, ids []string) ([]didentity.Identity, error) {
	wanted := map[string]bool{}
	for _, id := range ids {
		wanted[id] = true
	}
	out := []didentity.Identity{}
	for _, i := range r.identities {
		if i.TenantID == tenant && wanted[i.ID] {
			out = append(out, *i)
		}
	}
	return out, nil
}
func (r *memRepo) ListIdentitiesPage(_ context.Context, tenant string, identityType *didentity.IdentityType, search string, req pagination.CursorRequest) (pagination.CursorPage[didentity.Identity], error) {
	req = req.Normalize()
	needle := strings.ToLower(search)
	var all []didentity.Identity
	for _, i := range r.identities {
		if i.TenantID != tenant {
			continue
		}
		if identityType != nil && i.Type != *identityType {
			continue
		}
		if needle != "" && !strings.Contains(strings.ToLower(i.Username), needle) &&
			!strings.Contains(strings.ToLower(i.DisplayName), needle) {
			continue
		}
		all = append(all, *i)
	}
	sort.Slice(all, func(a, b int) bool {
		if all[a].CreatedAt.Equal(all[b].CreatedAt) {
			return all[a].ID < all[b].ID
		}
		return all[a].CreatedAt.Before(all[b].CreatedAt)
	})
	start := 0
	if c := req.Cursor; c != nil {
		for start < len(all) &&
			!all[start].CreatedAt.After(c.At) &&
			!(all[start].CreatedAt.Equal(c.At) && all[start].ID > c.ID) {
			start++
		}
	}
	end := start + req.Limit
	if end > len(all) {
		end = len(all)
	}
	items := all[start:end]
	hasMore := end < len(all)
	var next *pagination.Cursor
	if hasMore && len(items) > 0 {
		last := items[len(items)-1]
		next = &pagination.Cursor{At: last.CreatedAt, ID: last.ID}
	}
	return pagination.NewCursorPage(items, hasMore, next, req.Limit), nil
}

func (r *memRepo) UpdateIdentity(_ context.Context, i *didentity.Identity) error {
	r.writes++
	r.identities[i.ID] = i
	return nil
}
func (r *memRepo) CreateCredential(_ context.Context, c *didentity.Credential) error {
	r.writes++
	r.credentials[c.ID] = c
	return nil
}
func (r *memRepo) GetCredential(_ context.Context, id string) (*didentity.Credential, error) {
	if c, ok := r.credentials[id]; ok {
		return c, nil
	}
	return nil, apperrors.NotFound("credential not found")
}
func (r *memRepo) GetCredentialByPrefix(context.Context, string) (*didentity.Credential, error) {
	return nil, apperrors.NotFound("credential not found")
}
func (r *memRepo) ListCredentials(_ context.Context, tenant, identityID string) ([]didentity.Credential, int64, error) {
	var out []didentity.Credential
	for _, c := range r.credentials {
		if c.TenantID == tenant && c.IdentityID == identityID {
			out = append(out, *c)
		}
	}
	return out, int64(len(out)), nil
}
func (r *memRepo) RevokeCredential(_ context.Context, _, id string, _ time.Time) error {
	r.writes++
	r.credentials[id].Status = didentity.StatusRevoked
	return nil
}
func (r *memRepo) TouchCredential(context.Context, string, time.Time) error { return nil }
func (r *memRepo) CreateMembership(_ context.Context, m *didentity.Membership) error {
	r.writes++
	r.memberships[m.ID] = m
	return nil
}
func (r *memRepo) GetMembership(_ context.Context, _, id string) (*didentity.Membership, error) {
	if m, ok := r.memberships[id]; ok {
		return m, nil
	}
	return nil, apperrors.NotFound("membership not found")
}
func (r *memRepo) DeleteMembership(_ context.Context, _, id string) error {
	if _, ok := r.memberships[id]; !ok {
		return apperrors.NotFound("membership not found")
	}
	r.writes++
	delete(r.memberships, id)
	return nil
}
func (r *memRepo) ListMembershipsForIdentity(_ context.Context, tenant, identityID string) ([]didentity.Membership, error) {
	var out []didentity.Membership
	for _, m := range r.memberships {
		if m.TenantID == tenant && m.IdentityID == identityID {
			out = append(out, *m)
		}
	}
	return out, nil
}
func (r *memRepo) ListMembershipsForTenant(ctx context.Context, tenant string, identityID *string, _ dpolicy.ReadScope, _ pagination.PageRequest) ([]didentity.Membership, int64, error) {
	if identityID != nil {
		out, err := r.ListMembershipsForIdentity(ctx, tenant, *identityID)
		return out, int64(len(out)), err
	}
	return nil, int64(len(r.memberships)), nil
}

// policyRepo resolves the real policy engine's lookups from the same
// memberships the identity repository holds, so grants take effect.
type policyRepo struct {
	apppolicy.Repository // the remaining lookups are not reached here
	ids                  *memRepo
}

var rolePermissions = map[string][]string{
	"tenant_admin": {"view", "create", "edit", "configure", "manage_permissions", "execute_automation"},
	"people_admin": {"view", "manage_permissions"},
	"member":       {"view", "create", "edit"},
	"viewer":       {"view"},
}

func (p policyRepo) RolesByKeys(_ context.Context, _ string, keys []string) ([]dpolicy.Role, error) {
	var out []dpolicy.Role
	for _, k := range keys {
		if perms, ok := rolePermissions[k]; ok {
			out = append(out, dpolicy.Role{Key: k, Permissions: perms})
		}
	}
	return out, nil
}
func (p policyRepo) ListRules(context.Context, string) ([]dpolicy.Rule, error) { return nil, nil }
func (p policyRepo) Placement(_ context.Context, _ string, ref apppolicy.PlaceRef) (apppolicy.Placement, error) {
	return apppolicy.Placement{NodePath: []string{ref.NodeID}, BoardID: ref.BoardID}, nil
}
func (p policyRepo) MembershipsForIdentity(ctx context.Context, tenant, identityID string) ([]apppolicy.MembershipRow, error) {
	list, err := p.ids.ListMembershipsForIdentity(ctx, tenant, identityID)
	var out []apppolicy.MembershipRow
	for _, m := range list {
		row := apppolicy.MembershipRow{ResourceType: m.ResourceType, RoleKeys: m.RoleKeys}
		if m.ResourceID != nil {
			row.ResourceID = *m.ResourceID
		}
		out = append(out, row)
	}
	return out, err
}

func fixture(t *testing.T) (*appidentity.Service, *memRepo, *apppolicy.Service) {
	t.Helper()
	repo := &memRepo{
		identities:  map[string]*didentity.Identity{},
		credentials: map[string]*didentity.Credential{},
		memberships: map[string]*didentity.Membership{},
	}
	node := "n1"
	add := func(id, resourceType string, resourceID *string, roles ...string) {
		repo.identities[id] = &didentity.Identity{ID: id, TenantID: tenantID, Username: id, DisplayName: id, Status: didentity.StatusActive}
		repo.memberships["m-"+id+"-"+resourceType] = &didentity.Membership{
			ID: "m-" + id + "-" + resourceType, TenantID: tenantID, IdentityID: id,
			ResourceType: resourceType, ResourceID: resourceID, RoleKeys: roles,
		}
		repo.credentials["c-"+id] = &didentity.Credential{
			ID: "c-" + id, TenantID: tenantID, IdentityID: id, Type: didentity.CredentialAPIKey, Status: didentity.StatusActive,
		}
	}
	add("admin", didentity.ResourceTenant, nil, "tenant_admin")
	add("people", didentity.ResourceTenant, nil, "people_admin")
	add("member", didentity.ResourceTenant, nil, "member")
	add("viewer", didentity.ResourceTenant, nil, "viewer")
	add("target", didentity.ResourceTenant, nil, "viewer")
	// Tenant admin on one node only, and additionally a tenant-wide viewer.
	add("nodeadmin", didentity.ResourceHierarchyNode, &node, "tenant_admin")
	add("nodeadmin", didentity.ResourceTenant, nil, "viewer")
	repo.credentials["c-other-tenant"] = &didentity.Credential{ID: "c-other-tenant", TenantID: "t2", IdentityID: "x"}

	policy := apppolicy.NewService(policyRepo{ids: repo})
	return appidentity.NewService(repo, policy), repo, policy
}

func as(id string) context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: id, TenantID: tenantID, Type: appctx.ActorHuman})
}

func grant(id string, roles ...string) appidentity.GrantMembershipInput {
	return appidentity.GrantMembershipInput{IdentityID: id, ResourceType: didentity.ResourceTenant, RoleKeys: roles}
}

// adminOnly lists every operation on somebody else that needs
// manage_permissions; write marks those that change data.
var adminOnly = []struct {
	name  string
	write bool
	call  func(ctx context.Context, s *appidentity.Service) error
}{
	{"RegisterUser", true, func(ctx context.Context, s *appidentity.Service) error {
		_, err := s.RegisterUser(ctx, tenantID, appidentity.RegisterUserInput{Username: "new-user", DisplayName: "New", Password: "long-enough"})
		return err
	}},
	{"CreateAgentIdentity", true, func(ctx context.Context, s *appidentity.Service) error {
		_, err := s.CreateAgentIdentity(ctx, tenantID, appidentity.RegisterUserInput{Username: "new-agent", DisplayName: "New"})
		return err
	}},
	{"UpdateIdentity", true, func(ctx context.Context, s *appidentity.Service) error {
		_, err := s.UpdateIdentity(ctx, tenantID, "target", appidentity.RegisterUserInput{Email: "x@example.com"})
		return err
	}},
	{"CreateCredential", true, func(ctx context.Context, s *appidentity.Service) error {
		_, err := s.CreateCredential(ctx, tenantID, "target", didentity.CredentialAPIKey, "key", nil)
		return err
	}},
	{"RevokeCredential", true, func(ctx context.Context, s *appidentity.Service) error {
		return s.RevokeCredential(ctx, tenantID, "c-target")
	}},
	{"GrantMembership", true, func(ctx context.Context, s *appidentity.Service) error {
		_, err := s.GrantMembership(ctx, tenantID, grant("target", "viewer"))
		return err
	}},
	{"RevokeMembership", true, func(ctx context.Context, s *appidentity.Service) error {
		return s.RevokeMembership(ctx, tenantID, "m-target-tenant")
	}},
	{"ListCredentials", false, func(ctx context.Context, s *appidentity.Service) error {
		_, err := s.ListCredentials(ctx, tenantID, "target", pagination.PageRequest{})
		return err
	}},
	{"ListMemberships", false, func(ctx context.Context, s *appidentity.Service) error {
		_, err := s.ListMemberships(ctx, tenantID, "target")
		return err
	}},
	{"ListTenantMemberships", false, func(ctx context.Context, s *appidentity.Service) error {
		_, err := s.ListTenantMemberships(ctx, tenantID, nil, pagination.PageRequest{})
		return err
	}},
	{"ListTenantMemberships of another", false, func(ctx context.Context, s *appidentity.Service) error {
		other := "target"
		_, err := s.ListTenantMemberships(ctx, tenantID, &other, pagination.PageRequest{})
		return err
	}},
}

func TestAdministrationNeedsManagePermissions(t *testing.T) {
	for _, op := range adminOnly {
		for _, who := range []string{"viewer", "member", "nodeadmin"} {
			svc, repo, _ := fixture(t)
			if err := op.call(as(who), svc); !apperrors.Is(err, apperrors.CodeForbidden) {
				t.Errorf("%s as %s: err = %v, want forbidden", op.name, who, err)
			}
			if repo.writes != 0 {
				t.Errorf("%s as %s: wrote despite the denial", op.name, who)
			}
		}
		// A context without identity is the platform itself (worker, seeding).
		for name, ctx := range map[string]context.Context{"admin": as("admin"), "system": context.Background()} {
			svc, repo, _ := fixture(t)
			if err := op.call(ctx, svc); err != nil {
				t.Errorf("%s as %s: %v", op.name, name, err)
			}
			if op.write && repo.writes == 0 {
				t.Errorf("%s as %s: nothing was written", op.name, name)
			}
		}
	}
}

func TestSelfService(t *testing.T) {
	svc, repo, _ := fixture(t)
	ctx, self := as("viewer"), "viewer"

	if _, err := svc.GetIdentity(ctx, tenantID, self); err != nil {
		t.Errorf("read own identity: %v", err)
	}
	if list, err := svc.ListMemberships(ctx, tenantID, self); err != nil || len(list) != 1 {
		t.Errorf("read own memberships: %v (n=%d)", err, len(list))
	}
	if page, err := svc.ListTenantMemberships(ctx, tenantID, &self, pagination.PageRequest{}); err != nil || len(page.Items) != 1 {
		t.Errorf("read own memberships through the tenant listing: %v", err)
	}
	if page, err := svc.ListCredentials(ctx, tenantID, self, pagination.PageRequest{}); err != nil || len(page.Items) != 1 {
		t.Errorf("read own credentials: %v", err)
	}
	got, err := svc.UpdateIdentity(ctx, tenantID, self, appidentity.RegisterUserInput{
		Username: "renamed", DisplayName: "Me", Email: "me@example.com", Description: "d", Metadata: map[string]any{"k": "v"},
	})
	if err != nil {
		t.Fatalf("edit own profile: %v", err)
	}
	if got.DisplayName != "Me" || got.Email != "me@example.com" || got.Description != "d" || got.Metadata["k"] != "v" {
		t.Errorf("own profile not updated: %+v", got)
	}
	if got.Username != "viewer" {
		t.Errorf("username must not be editable, got %q", got.Username)
	}
	if err := svc.RevokeCredential(ctx, tenantID, "c-viewer"); err != nil {
		t.Errorf("revoke own credential: %v", err)
	}
	if repo.credentials["c-viewer"].Status != didentity.StatusRevoked {
		t.Error("own credential was not revoked")
	}

	// Self-service stops short of handing yourself new rights.
	if _, err := svc.GrantMembership(ctx, tenantID, grant(self, "tenant_admin")); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("self-grant: err = %v, want forbidden", err)
	}
	if _, err := svc.CreateCredential(ctx, tenantID, self, didentity.CredentialAPIKey, "k", nil); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("own credential creation: err = %v, want forbidden", err)
	}
	// The directory stays readable for assignee pickers.
	if page, err := svc.ListIdentities(ctx, tenantID, nil, "", pagination.PageRequest{}); err != nil || len(page.Items) == 0 {
		t.Errorf("list identities as viewer: %v", err)
	}
}

func TestNoGrantingAboveYourself(t *testing.T) {
	svc, repo, policy := fixture(t)
	agents := appagent.NewService(nil, nil, nil, svc, policy, nil, nil)
	board := "b1"
	onBoard := grant("target", "tenant_admin")
	onBoard.ResourceType, onBoard.ResourceID = didentity.ResourceBoard, &board

	type granter func(context.Context, string, appidentity.GrantMembershipInput) (*didentity.Membership, error)
	for name, fn := range map[string]granter{"identity service": svc.GrantMembership, "agent service": agents.GrantMembership} {
		before := repo.writes
		for _, in := range []appidentity.GrantMembershipInput{
			grant("people", "tenant_admin"), grant("target", "viewer", "member"), onBoard,
		} {
			if _, err := fn(as("people"), tenantID, in); !apperrors.Is(err, apperrors.CodeForbidden) {
				t.Errorf("%s: grant %v on %s: err = %v, want forbidden", name, in.RoleKeys, in.ResourceType, err)
			}
		}
		if _, err := fn(as("admin"), tenantID, grant("target", "no_such_role")); !apperrors.Is(err, apperrors.CodeValidation) {
			t.Errorf("%s: unknown role: err = %v, want validation error", name, err)
		}
		if repo.writes != before {
			t.Errorf("%s: a refused grant was written", name)
		}
		if _, err := fn(as("people"), tenantID, grant("target", "viewer")); err != nil {
			t.Errorf("%s: granting a subset of the caller's permissions: %v", name, err)
		}
	}
}

func TestRevokeCredentialOfAnotherTenantIsNotFound(t *testing.T) {
	svc, repo, _ := fixture(t)
	if err := svc.RevokeCredential(as("admin"), tenantID, "c-other-tenant"); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("err = %v, want not found", err)
	}
	if repo.writes != 0 {
		t.Error("another tenant's credential was written")
	}
}

// Login, credential checks and mention lookups run without an identity, or
// with an unrelated one when a client sends a stale token along.
func TestUnauthenticatedFlowsKeepWorking(t *testing.T) {
	svc, repo, _ := fixture(t)
	secret, err := hash.HashSecret("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	repo.credentials["pw-member"] = &didentity.Credential{
		ID: "pw-member", TenantID: tenantID, IdentityID: "member",
		Type: didentity.CredentialPassword, Status: didentity.StatusActive, SecretHash: secret,
	}
	for name, ctx := range map[string]context.Context{"no identity": context.Background(), "other identity": as("viewer")} {
		idn, credID, err := svc.Login(ctx, tenantID, "member", "correct horse")
		if err != nil || idn.ID != "member" || credID != "pw-member" {
			t.Errorf("login with %s: identity %v, credential %q, err %v", name, idn, credID, err)
		}
		if _, _, err := svc.Login(ctx, tenantID, "member", "wrong"); !apperrors.Is(err, apperrors.CodeUnauthorized) {
			t.Errorf("wrong password with %s: err = %v", name, err)
		}
		if err := svc.CheckCredentialActive(ctx, "pw-member"); err != nil {
			t.Errorf("credential check with %s: %v", name, err)
		}
		if ids, err := svc.ResolveUsernames(ctx, tenantID, []string{"admin", "ghost"}); err != nil || len(ids) != 1 {
			t.Errorf("mention resolution with %s: %v %v", name, ids, err)
		}
	}
}

type profileRepo struct {
	appagent.Repository
	saved *dagent.Profile
}

func (p *profileRepo) UpsertProfile(_ context.Context, prof *dagent.Profile) error {
	p.saved = prof
	return nil
}

func TestRegisterAgent(t *testing.T) {
	svc, repo, policy := fixture(t)
	profiles := &profileRepo{}
	agents := appagent.NewService(profiles, nil, nil, svc, policy, nil, repo)
	register := func(ctx context.Context, username string) (*appagent.RegisterResult, error) {
		return agents.RegisterAgent(ctx, tenantID,
			appagent.RegisterInput{Username: username, DisplayName: "Bot", Capabilities: []string{"code"}},
			func(ctx context.Context, identityID string) (string, error) {
				res, err := svc.CreateCredential(ctx, tenantID, identityID, didentity.CredentialAgentToken, "agent token", nil)
				if err != nil {
					return "", err
				}
				return res.Secret, nil
			})
	}
	res, err := register(as("admin"), "bot-1")
	if err != nil || res.Token == "" || profiles.saved == nil {
		t.Fatalf("tenant admin registers an agent: %+v, %v", res, err)
	}
	writes := repo.writes
	for _, who := range []string{"member", "nodeadmin", "people"} {
		if _, err := register(as(who), "bot-2"); !apperrors.Is(err, apperrors.CodeForbidden) {
			t.Errorf("register as %s: err = %v, want forbidden", who, err)
		}
	}
	if repo.writes != writes {
		t.Error("a refused registration was written")
	}
}

func (policyRepo) LimitsReading(context.Context, string) (bool, error) { return false, nil }

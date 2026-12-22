package policy_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

type countingRepo struct {
	*fakePolicyRepo
	mu                        sync.Mutex
	memberships, rules, roles int
	membershipErr             error
}

func (r *countingRepo) MembershipsForIdentity(ctx context.Context, tenantID, identityID string) ([]apppolicy.MembershipRow, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.memberships++
	if r.membershipErr != nil {
		return nil, r.membershipErr
	}
	return r.fakePolicyRepo.MembershipsForIdentity(ctx, tenantID, identityID)
}

func (r *countingRepo) ListRules(ctx context.Context, tenantID string) ([]dpolicy.Rule, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rules++
	return r.fakePolicyRepo.ListRules(ctx, tenantID)
}

func (r *countingRepo) RolesByKeys(ctx context.Context, tenantID string, keys []string) ([]dpolicy.Role, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.roles++
	return r.fakePolicyRepo.RolesByKeys(ctx, tenantID, keys)
}

func (r *countingRepo) want(t *testing.T, memberships, rules, roles int) {
	t.Helper()
	if r.memberships != memberships || r.rules != rules || r.roles != roles {
		t.Errorf("loads: memberships %d, rules %d, roles %d; want %d, %d, %d",
			r.memberships, r.rules, r.roles, memberships, rules, roles)
	}
}

func newCountingRepo() *countingRepo {
	return &countingRepo{fakePolicyRepo: &fakePolicyRepo{
		memberships: map[string][]apppolicy.MembershipRow{"u1": {tenantMembership("member")}},
		roles:       map[string]dpolicy.Role{"member": roleMember()},
	}}
}

func TestAuthorizeLoadsPolicyRowsOncePerRequest(t *testing.T) {
	repo := newCountingRepo()
	svc := apppolicy.NewService(repo)

	request := apppolicy.WithRequestMemo(humanCtx("u1"))
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			if dec := svc.Authorize(request, dpolicy.ActionView, "task", taskResource()); !dec.Allowed {
				t.Errorf("view denied: %s", dec.Reason)
			}
		})
	}
	wg.Wait()
	repo.want(t, 1, 1, 1)

	// The request that is under way keeps its view, the next one does not.
	delete(repo.fakePolicyRepo.memberships, "u1")
	if dec := svc.Authorize(apppolicy.WithRequestMemo(humanCtx("u1")), dpolicy.ActionView, "task", taskResource()); dec.Allowed {
		t.Error("a new request must see the revoked membership")
	}
	if repo.memberships != 2 {
		t.Errorf("membership loads = %d, want 2", repo.memberships)
	}
}

func TestMemoSeparatesIdentitiesAndTenants(t *testing.T) {
	repo := newCountingRepo()
	svc := apppolicy.NewService(repo)
	request := apppolicy.WithRequestMemo(context.Background())
	if dec := svc.Authorize(request, dpolicy.ActionView, "task", taskResource()); !dec.Allowed {
		t.Fatalf("system actor denied: %s", dec.Reason)
	}
	if _, err := svc.ScopeFor(request, "t1"); err == nil {
		t.Fatal("ScopeFor without an identity must fail")
	}
	member := apppolicy.WithRequestMemo(humanCtx("u1"))
	for _, tenant := range []string{"t1", "t2", "t1"} {
		if _, err := svc.ScopeFor(member, tenant); err != nil {
			t.Fatal(err)
		}
	}
	if repo.memberships != 2 {
		t.Errorf("membership loads = %d, want one per tenant", repo.memberships)
	}
}

func TestMemoDoesNotKeepErrors(t *testing.T) {
	repo := newCountingRepo()
	repo.membershipErr = errors.New("database down")
	svc := apppolicy.NewService(repo)
	request := apppolicy.WithRequestMemo(humanCtx("u1"))
	if dec := svc.Authorize(request, dpolicy.ActionView, "task", taskResource()); dec.Allowed {
		t.Fatal("a failed membership load must deny")
	}
	repo.membershipErr = nil
	if dec := svc.Authorize(request, dpolicy.ActionView, "task", taskResource()); !dec.Allowed {
		t.Fatalf("denied after recovery: %s", dec.Reason)
	}
}

func TestAuthorizeWithoutMemoAlwaysReadsTheRepository(t *testing.T) {
	repo := newCountingRepo()
	svc := apppolicy.NewService(repo)
	for range 3 {
		svc.Authorize(humanCtx("u1"), dpolicy.ActionView, "task", taskResource())
	}
	repo.want(t, 3, 3, 3)
}

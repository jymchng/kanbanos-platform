package featureflag_test

import (
	"context"
	"testing"
	"time"

	appfeatureflag "github.com/kanbanos/platform/internal/application/featureflag"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dff "github.com/kanbanos/platform/internal/domain/featureflag"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type fakeRepo struct {
	flags   map[string]dff.Flag
	gets    int
	upserts int
}

func repoKey(tenantID, key string) string { return tenantID + "/" + key }

func newFakeRepo() *fakeRepo { return &fakeRepo{flags: map[string]dff.Flag{}} }

func (f *fakeRepo) List(_ context.Context, tenantID string) ([]dff.Flag, error) {
	out := []dff.Flag{}
	for _, flag := range f.flags {
		if flag.TenantID == tenantID {
			out = append(out, flag)
		}
	}
	return out, nil
}

func (f *fakeRepo) Get(_ context.Context, tenantID, key string) (*dff.Flag, error) {
	f.gets++
	flag, ok := f.flags[repoKey(tenantID, key)]
	if !ok {
		return nil, apperrors.NotFound("flag")
	}
	return &flag, nil
}

func (f *fakeRepo) Upsert(_ context.Context, flag *dff.Flag) (*dff.Flag, error) {
	f.upserts++
	stored := *flag
	stored.UpdatedAt = time.Now().UTC()
	f.flags[repoKey(flag.TenantID, flag.Key)] = stored
	return &stored, nil
}

func (f *fakeRepo) Delete(_ context.Context, tenantID, key string) error {
	delete(f.flags, repoKey(tenantID, key))
	return nil
}

func identityCtx() context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "u1", TenantID: "t1", Type: appctx.ActorHuman,
	})
}

func TestDefaultsAndCacheInvalidation(t *testing.T) {
	repo := newFakeRepo()
	svc := appfeatureflag.NewService(repo, policytest.AllowAll{})
	ctx := context.Background()

	enabled, err := svc.IsEnabled(ctx, "t1", "board_swimlanes")
	if err != nil || !enabled {
		t.Fatalf("default = %v, %v; want true (catalogue default)", enabled, err)
	}
	if _, err := svc.IsEnabled(ctx, "t1", "board_swimlanes"); err != nil {
		t.Fatal(err)
	}
	if repo.gets != 1 {
		t.Errorf("repository reads = %d, want 1 (second call cached)", repo.gets)
	}

	if _, err := svc.Set(identityCtx(), "t1", "board_swimlanes", appfeatureflag.Input{Mode: dff.ModeOff}); err != nil {
		t.Fatalf("Set: %v", err)
	}
	enabled, err = svc.IsEnabled(ctx, "t1", "board_swimlanes")
	if err != nil || enabled {
		t.Fatalf("after off = %v, %v; want false", enabled, err)
	}
	if repo.gets != 2 {
		t.Errorf("repository reads = %d, want 2 after invalidation", repo.gets)
	}
}

func TestListMergesCatalogueAndOverrides(t *testing.T) {
	repo := newFakeRepo()
	repo.flags[repoKey("t1", "custom.flag")] = dff.Flag{
		ID: "f1", TenantID: "t1", Key: "custom.flag", Mode: dff.ModeRollout, Percentage: 50,
	}
	svc := appfeatureflag.NewService(repo, policytest.AllowAll{})

	views, err := svc.List(context.Background(), "t1")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	byKey := map[string]appfeatureflag.View{}
	for _, view := range views {
		byKey[view.Key] = view
	}
	if !byKey["board_swimlanes"].Default || !byKey["board_swimlanes"].Enabled {
		t.Errorf("board_swimlanes = %+v, want default true", byKey["board_swimlanes"])
	}
	if byKey["board_swimlanes"].Configured {
		t.Errorf("board_swimlanes = %+v, want Configured false without an override", byKey["board_swimlanes"])
	}
	custom := byKey["custom.flag"]
	if custom.Mode != "rollout" || custom.Percentage != 50 || custom.Configured != true {
		t.Errorf("custom.flag = %+v", custom)
	}
}

func TestSetValidatesModeAndPercentage(t *testing.T) {
	svc := appfeatureflag.NewService(newFakeRepo(), policytest.AllowAll{})
	if _, err := svc.Set(identityCtx(), "t1", "board_swimlanes", appfeatureflag.Input{Mode: "sideways"}); err == nil {
		t.Error("invalid mode must fail")
	}
	if _, err := svc.Set(identityCtx(), "t1", "board_swimlanes", appfeatureflag.Input{Mode: dff.ModeRollout, Percentage: 101}); err == nil {
		t.Error("percentage over 100 must fail")
	}
}

func TestNegativeCacheExpires(t *testing.T) {
	repo := newFakeRepo()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	svc := appfeatureflag.NewService(repo, policytest.AllowAll{},
		appfeatureflag.WithCacheTTL(time.Minute),
		appfeatureflag.WithClock(func() time.Time { return now }),
	)
	ctx := context.Background()
	if _, err := svc.IsEnabled(ctx, "t1", "missing.flag"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.IsEnabled(ctx, "t1", "missing.flag"); err != nil {
		t.Fatal(err)
	}
	if repo.gets != 1 {
		t.Fatalf("repository reads = %d, want the miss cached", repo.gets)
	}
	now = now.Add(2 * time.Minute)
	if _, err := svc.IsEnabled(ctx, "t1", "missing.flag"); err != nil {
		t.Fatal(err)
	}
	if repo.gets != 2 {
		t.Fatalf("repository reads = %d, want the expired miss re-read", repo.gets)
	}
}

func TestWriteRequiresOwnTenant(t *testing.T) {
	svc := appfeatureflag.NewService(newFakeRepo(), policytest.AllowAll{})
	if _, err := svc.Set(identityCtx(), "t2", "board_swimlanes", appfeatureflag.Input{Mode: dff.ModeOn}); err == nil {
		t.Error("Set for another tenant must fail")
	}
	if err := svc.Delete(identityCtx(), "t2", "board_swimlanes"); err == nil {
		t.Error("Delete for another tenant must fail")
	}
}

func TestListSeedsTheResolverCache(t *testing.T) {
	repo := newFakeRepo()
	repo.flags[repoKey("t1", "custom.flag")] = dff.Flag{
		ID: "f1", TenantID: "t1", Key: "custom.flag", Mode: dff.ModeOn,
	}
	svc := appfeatureflag.NewService(repo, policytest.AllowAll{})
	ctx := context.Background()

	if _, err := svc.List(ctx, "t1"); err != nil {
		t.Fatalf("List: %v", err)
	}
	if enabled, err := svc.IsEnabled(ctx, "t1", "board_swimlanes"); err != nil || !enabled {
		t.Errorf("cached default = %v, %v; want true", enabled, err)
	}
	if enabled, err := svc.IsEnabled(ctx, "t1", "custom.flag"); err != nil || !enabled {
		t.Errorf("cached override = %v, %v; want true", enabled, err)
	}
	if repo.gets != 0 {
		t.Errorf("repository reads = %d after List; want 0 (cache seeded)", repo.gets)
	}
}

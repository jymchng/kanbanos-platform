package featureflag

import (
	"context"
	"sync"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dff "github.com/kanbanos/platform/internal/domain/featureflag"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// CatalogEntry registers a known flag and the value used in "default" mode.
type CatalogEntry struct {
	Key         string
	Description string
	Default     bool
}

// Catalog is the platform's known flags. Unknown tenant keys still work; they
// simply default to off.
var Catalog = []CatalogEntry{
	{Key: "board_swimlanes", Description: "Swimlane grouping on the kanban board", Default: true},
	{Key: "admin_feature_flags", Description: "Tenant feature-flags administration page", Default: true},
}

func catalogEntry(key string) (CatalogEntry, bool) {
	for _, entry := range Catalog {
		if entry.Key == key {
			return entry, true
		}
	}
	return CatalogEntry{Key: key}, false
}

func defaultFor(key string) bool {
	entry, _ := catalogEntry(key)
	return entry.Default
}

// Repository abstracts flag persistence.
type Repository interface {
	List(ctx context.Context, tenantID string) ([]dff.Flag, error)
	Get(ctx context.Context, tenantID, key string) (*dff.Flag, error)
	Upsert(ctx context.Context, f *dff.Flag) (*dff.Flag, error)
	Delete(ctx context.Context, tenantID, key string) error
}

// View is one row of the admin listing: the catalogue entry merged with the
// tenant override and the resolved value for this tenant.
type View struct {
	Key         string     `json:"key"`
	Description string     `json:"description"`
	Mode        string     `json:"mode"`
	Percentage  int        `json:"percentage"`
	Enabled     bool       `json:"enabled"`
	Default     bool       `json:"default"`
	Configured  bool       `json:"configured"`
	UpdatedAt   *time.Time `json:"updated_at,omitempty"`
}

// Input is the validated admin write.
type Input struct {
	Mode        dff.Mode `json:"mode"`
	Percentage  int      `json:"percentage"`
	Description string   `json:"description"`
}

const defaultCacheTTL = 30 * time.Second

// Option tunes cache behavior, mainly for tests.
type Option func(*Service)

// WithCacheTTL bounds how long a resolved flag (including a missing override)
// is trusted in this process.
func WithCacheTTL(ttl time.Duration) Option { return func(s *Service) { s.ttl = ttl } }

// WithClock overrides time.Now.
func WithClock(now func() time.Time) Option { return func(s *Service) { s.now = now } }

type cacheEntry struct {
	flag    dff.Flag
	found   bool
	expires time.Time
}

// Service caches resolved flags per tenant/key until an admin write invalidates
// them. The cache is process-local and rebuilt from the repository on a miss.
type Service struct {
	repo     Repository
	enforcer apppolicy.Enforcer
	ttl      time.Duration
	now      func() time.Time

	mu    sync.RWMutex
	cache map[string]cacheEntry
}

func NewService(repo Repository, enforcer apppolicy.Enforcer, opts ...Option) *Service {
	s := &Service{
		repo: repo, enforcer: enforcer,
		ttl: defaultCacheTTL, now: time.Now, cache: map[string]cacheEntry{},
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func cacheKey(tenantID, key string) string { return tenantID + "\x00" + key }

func (s *Service) invalidate(tenantID, key string) {
	s.mu.Lock()
	delete(s.cache, cacheKey(tenantID, key))
	s.mu.Unlock()
}

// IsEnabled resolves one flag, reading the repository at most once per
// tenant/key until it changes.
func (s *Service) IsEnabled(ctx context.Context, tenantID, key string) (bool, error) {
	ck := cacheKey(tenantID, key)
	s.mu.RLock()
	entry, ok := s.cache[ck]
	s.mu.RUnlock()
	if ok && !s.now().Before(entry.expires) {
		// A missing override is cached too; expire it so another instance's
		// write becomes visible without a restart.
		s.mu.Lock()
		delete(s.cache, ck)
		s.mu.Unlock()
		ok = false
	}
	if !ok {
		flag, err := s.repo.Get(ctx, tenantID, key)
		if err != nil {
			if !apperrors.Is(err, apperrors.CodeNotFound) {
				return false, err
			}
			flag = &dff.Flag{TenantID: tenantID, Key: key, Mode: dff.ModeDefault}
			entry = cacheEntry{flag: *flag, found: false}
		} else {
			entry = cacheEntry{flag: *flag, found: true}
		}
		entry.expires = s.now().Add(s.ttl)
		s.mu.Lock()
		s.cache[ck] = entry
		s.mu.Unlock()
	}
	return entry.flag.Enabled(tenantID, defaultFor(key)), nil
}

// List merges the catalogue with the tenant's overrides and any extra keys.
func (s *Service) List(ctx context.Context, tenantID string) ([]View, error) {
	rows, err := s.repo.List(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	byKey := map[string]dff.Flag{}
	for _, flag := range rows {
		byKey[flag.Key] = flag
	}
	// The listing already paid for these rows; seed the resolver cache so a
	// subsequent board hook does not re-read each flag.
	s.mu.Lock()
	expires := s.now().Add(s.ttl)
	for _, entry := range Catalog {
		flag, ok := byKey[entry.Key]
		if !ok {
			flag = dff.Flag{TenantID: tenantID, Key: entry.Key, Mode: dff.ModeDefault}
		}
		s.cache[cacheKey(tenantID, entry.Key)] = cacheEntry{flag: flag, found: ok, expires: expires}
	}
	for key, flag := range byKey {
		s.cache[cacheKey(tenantID, key)] = cacheEntry{flag: flag, found: true, expires: expires}
	}
	s.mu.Unlock()
	views := []View{}
	for _, entry := range Catalog {
		// configured reflects a real tenant override, not catalogue presence.
		views = append(views, viewOf(entry.Key, entry.Description, byKey[entry.Key], false, tenantID))
		delete(byKey, entry.Key)
	}
	for key, flag := range byKey {
		views = append(views, viewOf(key, flag.Description, flag, false, tenantID))
	}
	return views, nil
}

func viewOf(key, description string, flag dff.Flag, configured bool, tenantID string) View {
	entry, _ := catalogEntry(key)
	if description == "" {
		description = entry.Description
	}
	mode := flag.Mode
	if mode == "" {
		mode = dff.ModeDefault
	}
	var updated *time.Time
	if !flag.UpdatedAt.IsZero() {
		at := flag.UpdatedAt
		updated = &at
	}
	return View{
		Key: key, Description: description, Mode: string(mode), Percentage: flag.Percentage,
		Enabled: flag.Enabled(tenantID, defaultFor(key)),
		Default: entry.Default, Configured: configured || flag.ID != "",
		UpdatedAt: updated,
	}
}

func (s *Service) requireConfigure(ctx context.Context, tenantID string) error {
	return apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "feature_flag", tenantID)
}

// Set creates or updates a tenant override and drops its cache entry.
func (s *Service) Set(ctx context.Context, tenantID, key string, in Input) (*View, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if tenantID != idn.TenantID {
		return nil, apperrors.TenantMismatch("tenant %q does not match the authenticated tenant", tenantID)
	}
	if err := s.requireConfigure(ctx, idn.TenantID); err != nil {
		return nil, err
	}
	if err := validate.StableKey("key", key); err != nil {
		return nil, err
	}
	if !in.Mode.Valid() {
		return nil, apperrors.Validation("mode must be default, off, on or rollout")
	}
	if in.Percentage < 0 || in.Percentage > 100 {
		return nil, apperrors.Validation("percentage must be between 0 and 100")
	}
	if in.Mode != dff.ModeRollout {
		in.Percentage = 0
	}
	flag, err := s.repo.Upsert(ctx, &dff.Flag{
		ID: appid.NewID(), TenantID: tenantID, Key: key, Description: in.Description,
		Mode: in.Mode, Percentage: in.Percentage,
	})
	if err != nil {
		return nil, err
	}
	s.invalidate(tenantID, key)
	view := viewOf(key, flag.Description, *flag, true, tenantID)
	return &view, nil
}

// Delete removes the override (the flag falls back to its catalogue default).
func (s *Service) Delete(ctx context.Context, tenantID, key string) error {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return apperrors.Unauthorized("authentication required")
	}
	if tenantID != idn.TenantID {
		return apperrors.TenantMismatch("tenant %q does not match the authenticated tenant", tenantID)
	}
	if err := s.requireConfigure(ctx, idn.TenantID); err != nil {
		return err
	}
	if err := s.repo.Delete(ctx, tenantID, key); err != nil {
		return err
	}
	s.invalidate(tenantID, key)
	return nil
}

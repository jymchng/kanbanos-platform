package tenant

import (
	"context"
	"encoding/json"

	"github.com/kanbanos/platform/internal/application/common"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	daudit "github.com/kanbanos/platform/internal/domain/audit"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// ReadingRepository keeps the setting that limits reading to roles, and counts
// what it would hide.
type ReadingRepository interface {
	apppolicy.SnapshotSource
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
	GetLimitReading(ctx context.Context, tenantID string) (bool, error)
	// SetLimitReading reports whether it changed the setting.
	SetLimitReading(ctx context.Context, tenantID string, on bool) (changed bool, err error)
}

// Reading is the tenant setting that limits which cards, boards and nodes
// somebody can read to what their roles cover (policy.Service.ReadScope).
//
// None of its methods looks at the caller's own ReadScope: whoever may turn the
// setting on can always turn it off again.
type Reading struct {
	repo   ReadingRepository
	policy *apppolicy.Service
	audit  common.AuditRecorder
}

func NewReading(repo ReadingRepository, policy *apppolicy.Service, audit common.AuditRecorder) *Reading {
	return &Reading{repo: repo, policy: policy, audit: audit}
}

// ReadingSetting is the setting with what it hides, or would hide.
type ReadingSetting struct {
	LimitReading bool                      `json:"limit_reading"`
	Preview      *apppolicy.ReadingPreview `json:"preview"`
}

// Get returns the setting and the preview.
func (s *Reading) Get(ctx context.Context, tenantID string) (*ReadingSetting, error) {
	if err := requireConfigure(ctx, s.policy, tenantID, "tenant"); err != nil {
		return nil, err
	}
	on, err := s.repo.GetLimitReading(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	preview, err := s.policy.PreviewReading(ctx, s.repo, tenantID)
	if err != nil {
		return nil, err
	}
	return &ReadingSetting{LimitReading: on, Preview: preview}, nil
}

// Set changes the setting and records who did it. Every process follows within
// seconds, see postgres.ReadLimits.
func (s *Reading) Set(ctx context.Context, tenantID string, on bool) error {
	if err := requireConfigure(ctx, s.policy, tenantID, "tenant"); err != nil {
		return err
	}
	if on {
		if err := apppolicy.CheckReadPaths([]string{tenantID}); err != nil {
			return apperrors.Conflict("reading cannot be limited in this version: not every way to read cards applies the limit yet")
		}
	}
	return s.repo.InTx(ctx, func(ctx context.Context) error {
		changed, err := s.repo.SetLimitReading(ctx, tenantID, on)
		if err != nil || !changed {
			return err
		}
		state := func(on bool) json.RawMessage {
			raw, _ := json.Marshal(map[string]bool{"limit_reading": on})
			return raw
		}
		return s.audit.Record(ctx, daudit.Event{
			TenantID: tenantID, Action: "update", ResourceType: "tenant", ResourceID: tenantID,
			Before: state(!on), After: state(on), Source: "rest",
		})
	})
}

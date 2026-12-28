package tenant_test

import (
	"context"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptenant "github.com/kanbanos/platform/internal/application/tenant"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type readingRepo struct {
	apptenant.ReadingRepository
	set int
}

func (r *readingRepo) InTx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
func (r *readingRepo) SetLimitReading(context.Context, string, bool) (bool, error) {
	r.set++
	return false, nil
}

// While a read path does not apply the limit, it cannot be turned on. Turning
// it off always works.
func TestReadingStaysOpenWhileReadPathsArePending(t *testing.T) {
	repo := &readingRepo{}
	svc := apptenant.NewReading(repo, apppolicy.NewService(policyRepo{}), nil)
	pending := apppolicy.PendingReadPaths
	t.Cleanup(func() { apppolicy.PendingReadPaths = pending })

	apppolicy.PendingReadPaths = []string{"GET /new"}
	if err := svc.Set(as("admin"), "t1", true); !apperrors.Is(err, apperrors.CodeConflict) || repo.set != 0 {
		t.Errorf("turning on: err = %v, %d writes", err, repo.set)
	}
	if err := svc.Set(as("admin"), "t1", false); err != nil || repo.set != 1 {
		t.Errorf("turning off: err = %v, %d writes", err, repo.set)
	}
	apppolicy.PendingReadPaths = nil
	if err := svc.Set(as("admin"), "t1", true); err != nil || repo.set != 2 {
		t.Errorf("turning on without pending paths: err = %v, %d writes", err, repo.set)
	}
	for _, who := range []string{"viewer", "nodeadmin"} {
		if err := svc.Set(as(who), "t1", true); !apperrors.Is(err, apperrors.CodeForbidden) {
			t.Errorf("as %s: err = %v", who, err)
		}
	}
	if err := svc.Set(as("admin"), "t2", true); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("another tenant: err = %v", err)
	}
}

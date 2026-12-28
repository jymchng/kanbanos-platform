package policy_test

import (
	"context"
	"reflect"
	"testing"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type limitedTenant string

func (l limitedTenant) Limited(tenantID string) (bool, error) { return tenantID == string(l), nil }

// A read that lost its caller must not pass for the system.
func TestReadScopeWithoutAnIdentity(t *testing.T) {
	system := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "automation", Type: appctx.ActorSystem})
	nobody := appctx.WithIdentity(context.Background(), appctx.IdentityContext{})
	svc := apppolicy.NewService(&fakePolicyRepo{}, apppolicy.WithReadLimits(limitedTenant("t1")))
	for name, tc := range map[string]struct {
		ctx    context.Context
		tenant string
		want   dpolicy.ReadScope
		code   apperrors.Code
	}{
		"limited, no identity":    {context.Background(), "t1", dpolicy.ReadScope{}, apperrors.CodeUnauthorized},
		"limited, empty identity": {nobody, "t1", dpolicy.ReadScope{}, ""},
		"limited, system":         {system, "t1", dpolicy.ReadScope{All: true}, ""},
		"open, no identity":       {context.Background(), "t2", dpolicy.ReadScope{All: true}, ""},
	} {
		got, err := svc.ReadScope(tc.ctx, tc.tenant)
		if !reflect.DeepEqual(got, tc.want) || (err != nil) != (tc.code != "") || err != nil && !apperrors.Is(err, tc.code) {
			t.Errorf("%s: %+v, %v, want %+v, %q", name, got, err, tc.want, tc.code)
		}
	}
}

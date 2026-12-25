package policy

import (
	"context"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// ResolveSubject returns the caller as seen from res: the roles that count
// there, exactly those Authorize counts for a transition, and the caller's
// capabilities. A role held somewhere else is not reported. Everything is read
// in res's tenant. An error means the subject is unknown, and callers must deny.
func (s *Service) ResolveSubject(ctx context.Context, res dpolicy.Resource) (dpolicy.Subject, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return dpolicy.Subject{}, apperrors.Unauthorized("authentication required")
	}
	scope, err := s.scopeForIdentity(ctx, res.TenantID, idn.ID)
	if err != nil {
		return dpolicy.Subject{}, err
	}
	at, err := s.place(ctx, dpolicy.ActionTransition, res, scope)
	if err != nil {
		return dpolicy.Subject{}, err
	}
	// Memberships may still name a deleted role; only existing roles count.
	roles, _, err := s.rolesOn(ctx, dpolicy.ActionTransition, res, scope, at, false)
	if err != nil {
		return dpolicy.Subject{}, err
	}
	caps, err := s.repo.ProfileCapabilities(ctx, res.TenantID, idn.ID)
	if err != nil {
		return dpolicy.Subject{}, err
	}
	subject := dpolicy.Subject{ID: idn.ID, Type: string(idn.Type), TenantID: res.TenantID, Capabilities: caps}
	for _, role := range roles {
		subject.RoleKeys = append(subject.RoleKeys, role.Key)
	}
	return subject, nil
}

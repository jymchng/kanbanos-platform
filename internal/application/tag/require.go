package tag

import (
	"context"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// RequireTag checks that the tenant has the tag.
func (s *Service) RequireTag(ctx context.Context, tenantID, tagKey string) error {
	_, err := s.repo.GetTag(ctx, tenantID, tagKey)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return apperrors.Validation("tag %q does not exist", tagKey)
	}
	return err
}

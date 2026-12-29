package task

import (
	"context"
	"slices"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// tagAttempts is how often a tag is tried again on a card that changed meanwhile.
const tagAttempts = 3

// AddTag adds one tag to a card and keeps the others. It needs the permission to
// edit the card and does nothing if the card has the tag.
func (s *Service) AddTag(ctx context.Context, tenantID, taskID, tag string) error {
	_, err := s.changeTags(ctx, tenantID, taskID, func(tags []string) []string {
		if slices.Contains(tags, tag) {
			return tags
		}
		return append(slices.Clone(tags), tag)
	})
	return err
}

// RemoveTag removes one tag from a card and reports whether the card had it.
func (s *Service) RemoveTag(ctx context.Context, tenantID, taskID, tag string) (bool, error) {
	return s.changeTags(ctx, tenantID, taskID, func(tags []string) []string {
		return slices.DeleteFunc(slices.Clone(tags), func(other string) bool { return other == tag })
	})
}

// changeTags is an edit of the card like Update. The caller names one tag, not
// the version it saw, so a card that changes meanwhile is read again.
func (s *Service) changeTags(ctx context.Context, tenantID, taskID string, change func([]string) []string) (bool, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return false, apperrors.Unauthorized("authentication required")
	}
	for attempt := 1; ; attempt++ {
		t, err := s.card(ctx, tenantID, taskID)
		if err != nil {
			return false, err
		}
		if err := s.require(ctx, dpolicy.ActionEdit, taskResource(t)); err != nil {
			return false, err
		}
		tags := change(t.Tags)
		if len(tags) == len(t.Tags) {
			return false, nil
		}
		before := *t
		t.Tags, t.Version, t.UpdatedAt = tags, t.Version+1, clock.Now()
		err = s.tx.InTx(ctx, func(tx context.Context) error {
			if err := s.repo.Update(tx, t, before.Version); err != nil {
				return err
			}
			return s.publishEdited(tx, idn, &before, t)
		})
		if apperrors.Is(err, apperrors.CodeConcurrencyConflict) && attempt < tagAttempts {
			continue
		}
		return err == nil, err
	}
}

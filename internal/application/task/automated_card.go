package task

import (
	"context"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// AutomatedCard is a card that an automation rule creates.
type AutomatedCard struct {
	TenantID string
	// WorkspaceID is the rule's workspace. The board must be in it, if set.
	WorkspaceID *string
	// Input has no workspace; the board decides it. Its ID identifies the card
	// across retries.
	Input CreateInput
}

// activeBoardReader finds the workspace of a board that is not archived.
type activeBoardReader interface {
	ActiveBoardWorkspace(ctx context.Context, tenantID, boardID string) (string, error)
}

// CheckAutomatedCard reports why the caller could not create the card now.
func (s *Service) CheckAutomatedCard(ctx context.Context, card AutomatedCard) error {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return apperrors.Unauthorized("authentication required")
	}
	if err := s.placeAutomatedCard(ctx, &card); err != nil {
		return err
	}
	_, _, err := s.checkCreate(ctx, idn, &card.Input)
	return err
}

// CreateAutomatedCard creates the card through Create. If the card with this ID
// exists, because the action is repeated, it returns that one.
func (s *Service) CreateAutomatedCard(ctx context.Context, card AutomatedCard) (*dtask.Task, error) {
	existing, err := s.repo.Get(ctx, card.TenantID, card.Input.ID)
	if !apperrors.Is(err, apperrors.CodeNotFound) {
		return existing, err
	}
	if err := s.placeAutomatedCard(ctx, &card); err != nil {
		return nil, err
	}
	created, err := s.Create(ctx, card.Input)
	if apperrors.Is(err, apperrors.CodeConflict) {
		// Somebody else repeated the action at the same time.
		if existing, getErr := s.repo.Get(ctx, card.TenantID, card.Input.ID); getErr == nil {
			return existing, nil
		}
	}
	return created, err
}

// placeAutomatedCard fills in the board of the template and the workspace of
// the board.
func (s *Service) placeAutomatedCard(ctx context.Context, card *AutomatedCard) error {
	in := &card.Input
	if in.BoardID == nil && in.TemplateID != "" {
		repo, err := s.templateRepo()
		if err != nil {
			return err
		}
		tmpl, err := repo.GetTemplate(ctx, card.TenantID, in.TemplateID)
		if apperrors.Is(err, apperrors.CodeNotFound) {
			return apperrors.Validation("template_id does not reference a card template in this tenant")
		}
		if err != nil {
			return err
		}
		in.BoardID = tmpl.BoardID
	}
	if !named(in.BoardID) {
		return apperrors.Validation("board_id is required, because the template names no board")
	}
	boards, ok := s.repo.(activeBoardReader)
	if !ok {
		return apperrors.Internal("boards are not configured")
	}
	workspaceID, err := boards.ActiveBoardWorkspace(ctx, card.TenantID, *in.BoardID)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return apperrors.Validation("board_id does not reference a board in this tenant that is not archived")
	}
	if err != nil {
		return err
	}
	if named(card.WorkspaceID) && *card.WorkspaceID != workspaceID {
		return apperrors.Validation("board_id references a board outside the rule's workspace")
	}
	in.WorkspaceID = workspaceID
	return nil
}

package agent

import (
	"context"
	"strings"
	"unicode/utf8"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// FiledCardView is a filed card's provenance together with the task it
// created. The task carries the normal fields (state, board, parent, ...).
type FiledCardView struct {
	dagent.FiledCard
	Task *dtask.Task `json:"task,omitempty"`
}

// FileTaskInput is the agent-facing request to file a card for outstanding
// work. Tenant and workspace are never part of it: they come from the token,
// the origin task or the board.
type FileTaskInput struct {
	Title         string           `json:"title"`
	Description   string           `json:"description"`
	TypeKey       string           `json:"type_key"`
	Priority      dtask.Priority   `json:"priority"`
	BoardID       *string          `json:"board_id"`
	ParentID      *string          `json:"parent_id"`
	Tags          []string         `json:"tags"`
	Kind          dagent.FiledKind `json:"kind"`
	BlockedReason string           `json:"blocked_reason"`
}

// FileTask files a card on behalf of the calling agent: the agent identity is
// the reporter and creator, the card is linked to its origin, and the normal
// task.created event is emitted by the task engine. The caller needs create on
// tasks (checked by the task engine) and must be able to see the board.
func (s *Service) FileTask(ctx context.Context, in FileTaskInput) (*FiledCardView, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if s.filer == nil {
		return nil, apperrors.Internal("agent card filing is not configured")
	}
	title := strings.TrimSpace(in.Title)
	if n := utf8.RuneCountInString(title); n < 2 || n > 300 {
		return nil, apperrors.Validation("title must be 2-300 characters")
	}
	if strings.TrimSpace(in.TypeKey) == "" {
		return nil, apperrors.Validation("type_key is required")
	}
	if !in.Kind.Valid() {
		return nil, apperrors.Validation("kind must be one of follow_up, blocker, cleanup, investigation")
	}
	if !in.Priority.Valid() {
		return nil, apperrors.Validation("invalid priority %q", string(in.Priority))
	}
	blockedReason := strings.TrimSpace(in.BlockedReason)
	if utf8.RuneCountInString(blockedReason) > 2000 {
		return nil, apperrors.Validation("blocked_reason must be at most 2000 characters")
	}

	// Workspace: the origin task wins, then the board; never the request body.
	var originID, boardID *string
	if in.ParentID != nil && *in.ParentID != "" {
		originID = in.ParentID
	}
	if in.BoardID != nil && *in.BoardID != "" {
		boardID = in.BoardID
	}
	workspaceID := ""
	if originID != nil {
		origin, err := s.tasks.Get(ctx, idn.TenantID, *originID)
		if err != nil {
			return nil, err
		}
		workspaceID = origin.WorkspaceID
	}
	if boardID != nil {
		if s.boards == nil {
			return nil, apperrors.Internal("board lookup is not configured")
		}
		board, err := s.boards.Get(ctx, idn.TenantID, *boardID)
		if err != nil {
			return nil, err
		}
		if err := s.requireBoardVisible(ctx, idn.TenantID, board); err != nil {
			return nil, err
		}
		if workspaceID != "" && workspaceID != board.WorkspaceID {
			return nil, apperrors.Validation("parent task and board belong to different workspaces")
		}
		workspaceID = board.WorkspaceID
	}
	if workspaceID == "" {
		workspaceID = appctx.WorkspaceIDFrom(ctx)
	}
	if workspaceID == "" {
		return nil, apperrors.Validation("workspace could not be derived: pass board_id or parent_id, or select a workspace")
	}

	filed := &dagent.FiledCard{
		ID:            id.NewID(),
		TenantID:      idn.TenantID,
		AgentID:       idn.ID,
		OriginTaskID:  originID,
		BoardID:       boardID,
		Kind:          in.Kind,
		BlockedReason: blockedReason,
		CreatedAt:     clock.Now(),
	}
	var created *dtask.Task
	err := s.tx.InTx(ctx, func(tx context.Context) error {
		t, err := s.filer.Create(tx, apptask.CreateInput{
			WorkspaceID: workspaceID,
			TypeKey:     in.TypeKey,
			Title:       title,
			Description: in.Description,
			Priority:    in.Priority,
			ReporterID:  idn.ID,
			BoardID:     boardID,
			ParentID:    originID,
			Tags:        in.Tags,
		})
		if err != nil {
			return err
		}
		created = t
		filed.TaskID = t.ID
		if originID != nil {
			if _, err := s.filer.LinkAsOrigin(tx, idn.TenantID, t.ID, *originID, dtask.RelReferences); err != nil {
				return err
			}
		}
		return s.repo.CreateFiledCard(tx, filed)
	})
	if err != nil {
		return nil, err
	}
	return &FiledCardView{FiledCard: *filed, Task: created}, nil
}

// ListFiled returns the cards the calling agent filed, newest first.
func (s *Service) ListFiled(ctx context.Context, page pagination.PageRequest) (pagination.Page[FiledCardView], error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return pagination.Page[FiledCardView]{}, apperrors.Unauthorized("authentication required")
	}
	req := page.Normalize()
	scope, err := s.enforcer.ReadScope(ctx, idn.TenantID)
	if err != nil {
		return pagination.Page[FiledCardView]{}, err
	}
	items, total, err := s.repo.ListFiledCards(ctx, idn.TenantID, idn.ID, scope, req)
	if err != nil {
		return pagination.Page[FiledCardView]{}, err
	}
	return pagination.NewPage(items, total, req), nil
}

// requireBoardVisible checks the caller's scope reaches this board. The board
// service lookup already checked a tenant-level view; this second decision
// carries the board id so node/board/workspace memberships are honoured.
func (s *Service) requireBoardVisible(ctx context.Context, tenantID string, board *dboard.BoardDefinition) error {
	dec := s.enforcer.Authorize(ctx, dpolicy.ActionView, "board", dpolicy.Resource{
		Type:          "board",
		ID:            board.ID,
		TenantID:      tenantID,
		BoardID:       &board.ID,
		NodeID:        board.OwnerNodeID,
		Attributes:    map[string]any{"workspace_id": board.WorkspaceID},
		AnyMembership: true,
	})
	if !dec.Allowed {
		return apperrors.Forbidden("forbidden: %s", dec.Reason)
	}
	return nil
}

package task

import (
	"context"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// boardOwnerReader is the optional lookup of the node that owns a board.
// Without it only memberships that cover the board itself open it.
type boardOwnerReader interface {
	BoardOwnerNode(ctx context.Context, tenantID, boardID string) (*string, error)
}

func named(id *string) bool { return id != nil && *id != "" }

// requireDestination authorizes putting the card res on a board and a node: it
// needs create on each of them, so a role at one is no permission at the other.
// The board's own node counts as the board. Call validatePlacement first.
func (s *Service) requireDestination(ctx context.Context, res dpolicy.Resource, nodeID, boardID *string) error {
	var owner *string
	if named(boardID) {
		if reader, ok := s.repo.(boardOwnerReader); ok {
			var err error
			if owner, err = reader.BoardOwnerNode(ctx, res.TenantID, *boardID); err != nil {
				return err
			}
		}
		res.NodeID, res.BoardID = owner, boardID
		if err := s.require(ctx, dpolicy.ActionCreate, res); err != nil {
			return err
		}
	}
	if !named(nodeID) || owner != nil && *owner == *nodeID {
		return nil
	}
	res.NodeID, res.BoardID = nodeID, nil
	return s.require(ctx, dpolicy.ActionCreate, res)
}

// requireParent returns the card a child is put under. It must exist in the
// tenant, and the caller needs create where it is.
func (s *Service) requireParent(ctx context.Context, tenantID, parentID string) (*dtask.Task, error) {
	if !id.IsValid(parentID) {
		return nil, apperrors.Validation("parent_id %q is not a valid task id", parentID)
	}
	parent, err := s.repo.Get(ctx, tenantID, parentID)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, apperrors.Validation("parent task %q does not exist", parentID)
	}
	if err != nil {
		return nil, err
	}
	return parent, s.require(ctx, dpolicy.ActionCreate, taskResource(parent))
}

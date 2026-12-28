package task

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// card loads a card that the caller names. One outside the caller's read scope
// is not found, exactly like one that does not exist, whatever the caller wants
// to do with it. The scope is resolved first, so both answers take the same
// steps. Use repo.Get only for cards the service itself follows or has changed.
func (s *Service) card(ctx context.Context, tenantID, taskID string) (*dtask.Task, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	t, err := s.repo.Get(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	if !scope.Card(t.WorkspaceID, valueOf(t.NodeID), valueOf(t.BoardID)) {
		return nil, apperrors.NotFound("task not found")
	}
	return t, nil
}

// noteWithoutAccess names the assignees who cannot read the card, as a warning.
// It never fails what the caller asked for. While the tenant does not limit
// reading, everybody's scope is known without a query.
func (s *Service) noteWithoutAccess(ctx context.Context, t *dtask.Task) {
	t.AssigneesWithoutAccess = nil
	for _, assignee := range t.AssigneeIDs {
		scope, err := s.enforcer.ReadScope(apppolicy.AsRecipient(ctx, t.TenantID, assignee), t.TenantID)
		if err != nil {
			slog.Warn("could not check whether an assignee can read the card", "request_id", appctx.RequestIDFrom(ctx), "task_id", t.ID, "error", err)
			return
		}
		if !scope.Card(t.WorkspaceID, valueOf(t.NodeID), valueOf(t.BoardID)) {
			t.AssigneesWithoutAccess = append(t.AssigneesWithoutAccess, assignee)
		}
	}
}

// RequireReadable is for reads about a card that do not load it. While the
// tenant does not limit reading it costs nothing, and an unknown card is no
// error; otherwise unknown and hidden cards are both not found.
func (s *Service) RequireReadable(ctx context.Context, tenantID, taskID string) error {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil || scope.All {
		return err
	}
	_, err = s.card(ctx, tenantID, taskID)
	return err
}

// limited narrows a list to the caller's read scope. A list of one board or
// workspace that the scope covers as a whole needs no condition, which keeps
// its query as it is without the limit.
func (s *Service) limited(ctx context.Context, tenantID string, f dtask.Filter) (dtask.Filter, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return f, err
	}
	whole := scope.All || slices.Contains(scope.Workspaces, f.WorkspaceID) ||
		f.BoardID != nil && slices.Contains(scope.Boards, *f.BoardID)
	if !whole {
		f.Readable = &scope
	}
	return f, nil
}

// hideLinkedCards removes the ids of cards outside the scope from the links of
// taskID. The link and its type stay, so that nobody wonders why a card is blocked.
func (s *Service) hideLinkedCards(ctx context.Context, tenantID string, scope dpolicy.ReadScope, taskID string, rels []dtask.TaskRelationship) ([]dtask.TaskRelationship, error) {
	if len(rels) == 0 {
		return rels, nil
	}
	ids := make([]string, 0, len(rels))
	for _, r := range rels {
		if r.FromTaskID != taskID {
			ids = append(ids, r.FromTaskID)
		} else {
			ids = append(ids, r.ToTaskID)
		}
	}
	readable, err := s.repo.ReadableTasks(ctx, tenantID, scope, ids)
	if err != nil {
		return nil, err
	}
	for i := range rels {
		for _, end := range []*string{&rels[i].FromTaskID, &rels[i].ToTaskID} {
			if *end != taskID && !slices.Contains(readable, *end) {
				*end, rels[i].Hidden = "", true
			}
		}
	}
	return rels, nil
}

// hideTimelineLinks does the same for the link entries of a card's timeline.
func (s *Service) hideTimelineLinks(ctx context.Context, tenantID string, entries []dtask.TimelineEntry) error {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil || scope.All {
		return err
	}
	var ids []string
	for _, e := range entries {
		if e.Kind == "link" {
			ids = append(ids, e.Detail) // the other card's id
		}
	}
	if len(ids) == 0 {
		return nil
	}
	readable, err := s.repo.ReadableTasks(ctx, tenantID, scope, ids)
	if err != nil {
		return err
	}
	for i := range entries {
		if entries[i].Kind == "link" && !slices.Contains(readable, entries[i].Detail) {
			entries[i].Detail, entries[i].Meta = "", json.RawMessage(`{"hidden":true}`)
		}
	}
	return nil
}

func valueOf(id *string) string {
	if id == nil {
		return ""
	}
	return *id
}

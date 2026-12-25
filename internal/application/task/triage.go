package task

import (
	"context"
	"log/slog"
	"strings"
	"unicode/utf8"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// TriageInput is one inbox decision, applied to one card or a bulk selection.
type TriageInput struct {
	Action            dtask.TriageAction `json:"action"`
	TaskIDs           []string           `json:"task_ids"`
	AssigneeIDs       []string           `json:"assignee_ids,omitempty"`
	DuplicateOfTaskID string             `json:"duplicate_of_task_id,omitempty"`
	Note              string             `json:"note,omitempty"`
	ExpectedVersion   int                `json:"expected_version,omitempty"`
}

// TriageItemResult is the outcome for one card. A bulk request is
// best-effort: one card's failure does not roll back the others.
type TriageItemResult struct {
	TaskID string      `json:"task_id"`
	Task   *dtask.Task `json:"task,omitempty"`
	Code   string      `json:"code,omitempty"`
	Error  string      `json:"error,omitempty"`
}

// TriageBatch summarizes a triage request.
type TriageBatch struct {
	Results   []TriageItemResult `json:"results"`
	Succeeded int                `json:"succeeded"`
	Failed    int                `json:"failed"`
}

const (
	maxTriageBatch = 200
	maxTriageNote  = 2000
)

// Triage accepts, assigns, duplicates or declines cards waiting in the
// inbox. Every card is changed in its own transaction, so a bulk action
// keeps the successful decisions even when one card conflicts.
func (s *Service) Triage(ctx context.Context, tenantID string, in TriageInput) (TriageBatch, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return TriageBatch{}, apperrors.Unauthorized("authentication required")
	}
	if !in.Action.Valid() {
		return TriageBatch{}, apperrors.Validation("action must be one of accept, assign, duplicate, decline")
	}
	ids := uniqueStrings(in.TaskIDs)
	if len(ids) == 0 {
		return TriageBatch{}, apperrors.Validation("task_ids is required")
	}
	if len(ids) > maxTriageBatch {
		return TriageBatch{}, apperrors.Validation("at most %d cards can be triaged at once", maxTriageBatch)
	}
	switch in.Action {
	case dtask.TriageActionAssign:
		if len(in.AssigneeIDs) == 0 {
			return TriageBatch{}, apperrors.Validation("assignee_ids is required to assign")
		}
	case dtask.TriageActionDuplicate:
		if strings.TrimSpace(in.DuplicateOfTaskID) == "" {
			return TriageBatch{}, apperrors.Validation("duplicate_of_task_id is required to mark a duplicate")
		}
	case dtask.TriageActionDecline:
		note := strings.TrimSpace(in.Note)
		if utf8.RuneCountInString(note) < 3 {
			return TriageBatch{}, apperrors.Validation("a decline needs a note of at least 3 characters")
		}
	}
	if utf8.RuneCountInString(in.Note) > maxTriageNote {
		return TriageBatch{}, apperrors.Validation("note must be at most %d characters", maxTriageNote)
	}

	batch := TriageBatch{Results: make([]TriageItemResult, 0, len(ids))}
	for _, taskID := range ids {
		t, err := s.triageOne(ctx, idn, tenantID, taskID, in)
		result := TriageItemResult{TaskID: taskID, Task: t}
		if err != nil {
			result.Task = nil
			result.Code = string(apperrors.CodeOf(err))
			result.Error = apperrors.PublicMessage(err)
			if apperrors.CodeOf(err) == apperrors.CodeInternal {
				slog.Error("triage failed for a card", "request_id", appctx.RequestIDFrom(ctx), "task_id", taskID, "error", err)
			}
			batch.Failed++
		} else {
			batch.Succeeded++
		}
		batch.Results = append(batch.Results, result)
	}
	return batch, nil
}

func (s *Service) triageOne(ctx context.Context, idn appctx.IdentityContext, tenantID, taskID string, in TriageInput) (*dtask.Task, error) {
	t, err := s.card(ctx, tenantID, taskID)
	if err != nil {
		return nil, err
	}
	action := dpolicy.ActionEdit
	if in.Action == dtask.TriageActionAssign {
		action = dpolicy.ActionAssign
	}
	if err := s.require(ctx, action, taskResource(t)); err != nil {
		return nil, err
	}
	if !t.AwaitingTriage() {
		return nil, apperrors.Conflict("task %s is not awaiting triage (state %s)", t.ID, t.TriageState)
	}
	if in.ExpectedVersion > 0 && t.Version != in.ExpectedVersion {
		return nil, apperrors.ConcurrencyConflict(
			"task was modified concurrently (expected version %d, current version %d)", in.ExpectedVersion, t.Version,
		)
	}

	var duplicateOf *dtask.Task
	switch in.Action {
	case dtask.TriageActionAccept:
		t.TriageState = dtask.TriageAccepted
	case dtask.TriageActionAssign:
		t.AssigneeIDs = uniqueStrings(in.AssigneeIDs)
		t.TriageState = dtask.TriageAssigned
	case dtask.TriageActionDuplicate:
		duplicateOf, err = s.card(ctx, tenantID, in.DuplicateOfTaskID)
		if err != nil {
			return nil, err
		}
		if duplicateOf.ID == t.ID {
			return nil, apperrors.Validation("a card cannot be a duplicate of itself")
		}
		if err := s.require(ctx, dpolicy.ActionView, taskResource(duplicateOf)); err != nil {
			return nil, err
		}
		duplicateID := duplicateOf.ID
		t.DuplicateOfTaskID = &duplicateID
		t.TriageState = dtask.TriageDuplicate
	case dtask.TriageActionDecline:
		t.TriageState = dtask.TriageDeclined
	}

	now := clock.Now()
	t.TriagedAt = &now
	t.TriagedBy = idn.ID
	t.TriageNote = strings.TrimSpace(in.Note)
	t.Version++
	t.UpdatedAt = now
	expectedVersion := t.Version - 1

	err = s.tx.InTx(ctx, func(tx context.Context) error {
		if err := s.repo.Update(tx, t, expectedVersion); err != nil {
			return err
		}
		if err := s.publishUpdated(tx, idn, t, []string{"triage_state"}); err != nil {
			return err
		}
		payload := map[string]any{
			"action":       in.Action,
			"triage_state": t.TriageState,
			"note":         t.TriageNote,
		}
		if len(t.AssigneeIDs) > 0 {
			payload["assignee_ids"] = t.AssigneeIDs
		}
		if t.DuplicateOfTaskID != nil {
			payload["duplicate_of_task_id"] = *t.DuplicateOfTaskID
		}
		if err := s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskTriaged, "task", t.ID,
			string(idn.Type), idn.ID, mustJSON(payload))); err != nil {
			return err
		}
		if in.Action == dtask.TriageActionAssign {
			return s.events.Publish(tx, devent.New(tenantID, devent.TypeTaskAssigned, "task", t.ID,
				string(idn.Type), idn.ID, mustJSON(map[string]any{"assignee_ids": t.AssigneeIDs})))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return t, nil
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// CountHiddenPending reports how many pending-triage cards the implicit board
// default removed from the listing f describes. It is 0, without a query, when
// the caller chose the triage states or the listing is not a board listing.
func (s *Service) CountHiddenPending(ctx context.Context, tenantID string, f dtask.Filter) (int64, error) {
	hidden, ok := f.HiddenPendingFilter()
	if !ok {
		return 0, nil
	}
	hidden, err := s.limited(ctx, tenantID, hidden)
	if err != nil {
		return 0, err
	}
	return s.repo.Count(ctx, tenantID, hidden)
}

package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	appboard "github.com/kanbanos/platform/internal/application/board"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
)

// wipEvent starts the trigger_event of wip_limit_exceeded runs; the board and
// the column follow.
const wipEvent = "wip_limit_exceeded:"

// BoardLoads tells how full board columns are.
type BoardLoads interface {
	Card(ctx context.Context, tenantID, taskID string) (*dtask.Task, error)
	Board(ctx context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error)
	Boards(ctx context.Context, tenantID, workspaceID string) ([]dboard.BoardDefinition, error)
	Loads(ctx context.Context, b *dboard.BoardDefinition) ([]appboard.ColumnLoad, error)
}

// WithBoardLoads enables wip_limit_exceeded rules. Without it they do not run.
func (s *Service) WithBoardLoads(loads BoardLoads) *Service {
	s.loads = loads
	return s
}

// changesColumns says that an event may change how many cards a column holds,
// and whether the card may have come from another board.
func changesColumns(evt devent.Event) (changes, leftBoard bool) {
	if evt.AggregateType != "task" || !appid.IsValid(evt.AggregateID) {
		return false, false
	}
	switch evt.Type {
	case devent.TypeTaskCreated, devent.TypeTaskTransitioned, devent.TypeTaskReverted, devent.TypeTaskCancelled,
		devent.TypeTaskRestored, devent.TypeTaskReopened, devent.TypeTaskTriaged, devent.TypeTaskArchived:
		return true, false
	case devent.TypeTaskUpdated:
		var payload struct {
			Fields []string `json:"changed_fields"`
		}
		_ = json.Unmarshal(evt.Payload, &payload)
		leftBoard = slices.Contains(payload.Fields, "board_id")
		return leftBoard || slices.Contains(payload.Fields, "state_key"), leftBoard
	}
	return false, false
}

// exceeded returns the events that a wip_limit_exceeded rule reacts to: one for
// each column that the event's card has put over its limit. It judges the
// columns as they are now, in the worker, so moving a card costs nothing extra.
func (s *Service) exceeded(ctx context.Context, def *dautomation.Definition, evt devent.Event) ([]devent.Event, error) {
	changes, leftBoard := changesColumns(evt)
	config, err := def.Trigger.WIPConfig()
	if s.loads == nil || !changes || err != nil {
		return nil, nil // a rule with bad config shows its problem and cannot be saved
	}
	card, err := s.loads.Card(ctx, evt.TenantID, evt.AggregateID)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	boardIDs := []string{}
	if card.BoardID != nil && *card.BoardID != "" {
		boardIDs = append(boardIDs, *card.BoardID)
	}
	if leftBoard {
		// The event does not name the board that the card left.
		noted, err := s.repo.ListWIPOver(ctx, evt.TenantID, def.ID)
		if err != nil {
			return nil, err
		}
		for _, column := range noted {
			if !slices.Contains(boardIDs, column.BoardID) {
				boardIDs = append(boardIDs, column.BoardID)
			}
		}
	}
	var events []devent.Event
	for _, boardID := range boardIDs {
		if config.BoardID != "" && config.BoardID != boardID {
			continue
		}
		board, err := s.loads.Board(ctx, evt.TenantID, boardID)
		if apperrors.Is(err, apperrors.CodeNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		loads, err := s.watched(ctx, def, config, board)
		if err != nil {
			return nil, err
		}
		over := []string{""} // keeps the note about a problem
		for _, load := range loads {
			if load.Over() {
				over = append(over, load.Column.Key)
			}
		}
		if err := s.repo.ClearWIPOver(ctx, evt.TenantID, def.ID, boardID, over); err != nil {
			return nil, err
		}
		for _, load := range loads {
			// A column that is over because of another card is that card's event.
			if !load.Over() || !holds(board, load.Column, card) {
				continue
			}
			first, err := s.repo.MarkWIPOver(ctx, evt.TenantID, def.ID, dautomation.WIPColumn{BoardID: boardID, ColumnKey: load.Column.Key})
			if err != nil {
				return nil, err
			}
			if first {
				events = append(events, exceededEvent(evt, card, boardID, load))
			}
		}
	}
	return events, nil
}

// watched returns the columns with a limit that the rule is about.
func (s *Service) watched(ctx context.Context, def *dautomation.Definition, config dautomation.WIPTriggerConfig, board *dboard.BoardDefinition) ([]appboard.ColumnLoad, error) {
	if board.ArchivedAt != nil || def.WorkspaceID != nil && *def.WorkspaceID != board.WorkspaceID {
		return nil, nil
	}
	loads, err := s.loads.Loads(ctx, board)
	return slices.DeleteFunc(loads, func(l appboard.ColumnLoad) bool {
		return config.ColumnKey != "" && l.Column.Key != config.ColumnKey
	}), err
}

// holds says that the card counts towards the column's limit.
func holds(board *dboard.BoardDefinition, column dboard.Column, card *dtask.Task) bool {
	return card.BoardID != nil && *card.BoardID == board.ID && card.ArchivedAt == nil && !card.IsCancelled() &&
		slices.Contains(dtask.BoardTriageStates(), string(card.TriageState)) && slices.Contains(column.StateKeys, card.StateKey)
}

// exceededEvent keeps the actor and the automation cause of the event that put
// the column over its limit, so loop protection sees through it.
func exceededEvent(evt devent.Event, card *dtask.Task, boardID string, load appboard.ColumnLoad) devent.Event {
	payload := map[string]any{}
	_ = json.Unmarshal(evt.Payload, &payload)
	maps.Copy(payload, map[string]any{
		"task_id": card.ID, "title": card.Title, "type_key": card.TypeKey, "priority": card.Priority,
		"state_key": card.StateKey, "assignee_ids": card.AssigneeIDs, "tags": card.Tags,
		"board_id": boardID, "column_key": load.Column.Key, "wip_count": load.Usage, "wip_limit": *load.Column.WIPLimit,
	})
	evt.Type = wipEvent + boardID + ":" + load.Column.Key
	evt.Payload = mustJSON(payload)
	return evt
}

// overNow returns the watched columns that are over their limit now.
func (s *Service) overNow(ctx context.Context, def *dautomation.Definition) ([]dautomation.WIPColumn, error) {
	var over []dautomation.WIPColumn
	err := s.eachWatched(ctx, def, func(board *dboard.BoardDefinition, load appboard.ColumnLoad) {
		if load.Over() {
			over = append(over, dautomation.WIPColumn{BoardID: board.ID, ColumnKey: load.Column.Key})
		}
	})
	return over, err
}

func (s *Service) eachWatched(ctx context.Context, def *dautomation.Definition, visit func(*dboard.BoardDefinition, appboard.ColumnLoad)) error {
	config, err := def.Trigger.WIPConfig()
	if err != nil {
		return apperrors.Validation("trigger wip_limit_exceeded: %s", err)
	}
	if s.loads == nil {
		return apperrors.Internal("board loads are not configured")
	}
	var boards []dboard.BoardDefinition
	if config.BoardID != "" {
		board, err := s.loads.Board(ctx, def.TenantID, config.BoardID)
		if apperrors.Is(err, apperrors.CodeNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		boards = append(boards, *board)
	} else {
		workspaceID := ""
		if def.WorkspaceID != nil {
			workspaceID = *def.WorkspaceID
		}
		if boards, err = s.loads.Boards(ctx, def.TenantID, workspaceID); err != nil {
			return err
		}
	}
	for i := range boards {
		loads, err := s.watched(ctx, def, config, &boards[i])
		if err != nil {
			return err
		}
		for _, load := range loads {
			visit(&boards[i], load)
		}
	}
	return nil
}

// saveRule stores the rule. A wip_limit_exceeded rule that starts, or starts to
// watch other columns, does not run for columns that are over already.
func (s *Service) saveRule(ctx context.Context, def, stored *dautomation.Definition, save func(ctx context.Context) error) error {
	starts := def.Enabled && def.Trigger.Type == dautomation.TriggerWIPLimitExceeded &&
		(stored == nil || !stored.Enabled || stored.Trigger.Type != def.Trigger.Type || !sameWIPConfig(stored, def))
	if !starts || s.loads == nil {
		return save(ctx)
	}
	over, err := s.overNow(ctx, def)
	if err != nil {
		return err
	}
	return s.repo.ReplaceWIPOver(ctx, def.TenantID, def.ID, over, save)
}

func sameWIPConfig(a, b *dautomation.Definition) bool {
	x, errX := a.Trigger.WIPConfig()
	y, errY := b.Trigger.WIPConfig()
	return errX == nil && errY == nil && x == y
}

// wipProblem says why the board that the rule names can never exceed a limit,
// or returns "".
func (s *Service) wipProblem(ctx context.Context, def *dautomation.Definition) (string, error) {
	config, err := def.Trigger.WIPConfig()
	if def.Trigger.Type != dautomation.TriggerWIPLimitExceeded || err != nil || config.BoardID == "" || s.loads == nil {
		return "", nil
	}
	problem := func(format string, args ...any) (string, error) {
		return "trigger wip_limit_exceeded: " + fmt.Sprintf(format, args...), nil
	}
	scope, err := s.enforcer.ReadScope(ctx, def.TenantID)
	if err != nil {
		return "", err
	}
	board, err := s.loads.Board(ctx, def.TenantID, config.BoardID)
	switch {
	case apperrors.Is(err, apperrors.CodeNotFound), err == nil && !scope.Board(board.WorkspaceID, board.ID):
		return problem("the board does not exist")
	case err != nil:
		return "", err
	case board.ArchivedAt != nil:
		return problem("board %q is archived", board.Name)
	case def.WorkspaceID != nil && *def.WorkspaceID != board.WorkspaceID:
		return problem("board %q is outside the rule's workspace", board.Name)
	}
	for _, column := range board.Columns {
		if column.WIPLimit != nil && (config.ColumnKey == "" || column.Key == config.ColumnKey) {
			return "", nil
		}
		if column.Key == config.ColumnKey {
			return problem("column %q of board %q has no WIP limit", column.Label, board.Name)
		}
	}
	if config.ColumnKey != "" {
		return problem("board %q has no column %q", board.Name, config.ColumnKey)
	}
	return problem("no column of board %q has a WIP limit", board.Name)
}

// problemFinder is an executor that knows why an action would fail for any card.
type problemFinder interface {
	Problem(ctx context.Context, def *dautomation.Definition, action dautomation.Action) (string, error)
}

// findUnmet fills in the problems that only the tenant's data shows.
func (s *Service) findUnmet(ctx context.Context, def *dautomation.Definition) error {
	def.Unmet = nil
	problem, err := s.wipProblem(ctx, def)
	if err != nil {
		return err
	}
	if problem != "" {
		def.Unmet = append(def.Unmet, problem)
	}
	finder, ok := s.executor.(problemFinder)
	if !ok {
		return nil
	}
	for i, action := range def.Actions {
		if action.Problem() != "" {
			continue // listed already
		}
		problem, err := finder.Problem(ctx, def, action)
		if err != nil {
			return err
		}
		if problem != "" {
			def.Unmet = append(def.Unmet, fmt.Sprintf("actions[%d]: %s", i, problem))
		}
	}
	return nil
}

// ScanWIPRules records a failed run, once, for each enabled rule whose board can
// no longer exceed a limit. No event would ever show that.
func (s *Service) ScanWIPRules(ctx context.Context, now time.Time, inTx func(context.Context, func(context.Context) error) error) error {
	defs, err := s.repo.ListEnabledByTrigger(ctx, string(dautomation.TriggerWIPLimitExceeded))
	if err != nil {
		return err
	}
	var errs []error
	for i := range defs {
		def := &defs[i]
		if err := inTx(ctx, func(ctx context.Context) error { return s.scanWIPRule(ctx, def, now) }); err != nil {
			errs = append(errs, fmt.Errorf("automation %q: %w", def.Key, err))
			if ctx.Err() != nil {
				break
			}
		}
	}
	return errors.Join(errs...)
}

func (s *Service) scanWIPRule(ctx context.Context, def *dautomation.Definition, now time.Time) error {
	config, err := def.Trigger.WIPConfig()
	if err != nil || config.BoardID == "" {
		return nil
	}
	problem, err := s.wipProblem(ctx, def)
	if err != nil {
		return err
	}
	noted, err := s.repo.ListWIPOver(ctx, def.TenantID, def.ID)
	if err != nil {
		return err
	}
	note := dautomation.WIPColumn{BoardID: config.BoardID}
	if problem == "" {
		if !slices.Contains(noted, note) {
			return nil
		}
		columns := []string{}
		for _, column := range noted {
			if column.ColumnKey != "" {
				columns = append(columns, column.ColumnKey)
			}
		}
		return s.repo.ClearWIPOver(ctx, def.TenantID, def.ID, config.BoardID, columns)
	}
	if slices.Contains(noted, note) {
		return nil
	}
	first, err := s.repo.MarkWIPOver(ctx, def.TenantID, def.ID, note)
	if err != nil || !first {
		return err
	}
	return s.recordStopped(ctx, def, devent.Event{
		ID: appid.NewID(), TenantID: def.TenantID, Type: wipEvent + config.BoardID,
		AggregateType: "automation", AggregateID: def.ID, ActorType: "system", ActorID: "system", OccurredAt: now,
	}, problem)
}

// maxPreviewColumns bounds the columns that a dry run lists.
const maxPreviewColumns = 100

// WIPMatch is one column that a wip_limit_exceeded rule watches.
type WIPMatch struct {
	BoardID     string `json:"board_id"`
	BoardName   string `json:"board_name"`
	ColumnKey   string `json:"column_key"`
	ColumnLabel string `json:"column_label"`
	Count       int    `json:"count"`
	Limit       int    `json:"limit"`
	Over        bool   `json:"over"`
}

// WIPPreview is the dry-run result of a wip_limit_exceeded rule. No action is
// executed and no run recorded, since the rule acts on the card that exceeds a
// limit and there is none yet.
type WIPPreview struct {
	AutomationID string `json:"automation_id"`
	// Total counts the watched columns, Over those above their limit. The rule
	// runs for these again only once they were back within it.
	Total int `json:"total"`
	Over  int `json:"over"`
	// Columns lists the columns over their limit first, then the fullest.
	Columns   []WIPMatch `json:"columns"`
	Truncated bool       `json:"truncated"`
}

// DryRun reports what a task_stale or wip_limit_exceeded rule would react to
// now, as *StalePreview or *WIPPreview.
func (s *Service) DryRun(ctx context.Context, tenantID, automationID string, now time.Time) (any, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	def, err := s.repo.GetDefinition(ctx, tenantID, automationID)
	if err != nil {
		return nil, err
	}
	if def.Trigger.Type != dautomation.TriggerWIPLimitExceeded {
		return s.DryRunStale(ctx, tenantID, automationID, now)
	}
	if problem, err := s.wipProblem(ctx, def); err != nil {
		return nil, err
	} else if problem != "" {
		return nil, apperrors.Validation("%s", problem)
	}
	preview := &WIPPreview{AutomationID: def.ID, Columns: []WIPMatch{}}
	err = s.eachWatched(ctx, def, func(board *dboard.BoardDefinition, load appboard.ColumnLoad) {
		preview.Total++
		if load.Over() {
			preview.Over++
		}
		preview.Columns = append(preview.Columns, WIPMatch{BoardID: board.ID, BoardName: board.Name, ColumnKey: load.Column.Key,
			ColumnLabel: load.Column.Label, Count: load.Usage, Limit: *load.Column.WIPLimit, Over: load.Over()})
	})
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(preview.Columns, func(a, b WIPMatch) int { return (b.Count - b.Limit) - (a.Count - a.Limit) })
	if len(preview.Columns) > maxPreviewColumns {
		preview.Columns, preview.Truncated = preview.Columns[:maxPreviewColumns], true
	}
	return preview, nil
}

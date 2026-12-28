package board

import (
	"context"

	dboard "github.com/kanbanos/platform/internal/domain/board"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// ColumnLoad is how full a column with a WIP limit is.
type ColumnLoad struct {
	Column dboard.Column
	Usage  int
}

// Over says that the column holds more cards than its limit.
func (l ColumnLoad) Over() bool { return l.Usage > *l.Column.WIPLimit }

// loadBoards reads board definitions, archived ones included in GetDefinition only.
type loadBoards interface {
	GetDefinition(ctx context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error)
	ListDefinitions(ctx context.Context, tenantID, workspaceID, query string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dboard.BoardDefinition, int64, error)
}

type loadCards interface {
	Get(ctx context.Context, tenantID, taskID string) (*dtask.Task, error)
	CountPerState(ctx context.Context, tenantID string, f dtask.Filter) (map[string]dtask.StateCount, error)
}

// LoadReader reads how full columns are, counted like Snapshot does. It checks
// no permissions: it is for the automation engine, not for requests.
type LoadReader struct {
	boards loadBoards
	cards  loadCards
}

func NewLoadReader(boards loadBoards, cards loadCards) *LoadReader {
	return &LoadReader{boards: boards, cards: cards}
}

// Card returns a card, also an archived one.
func (r *LoadReader) Card(ctx context.Context, tenantID, taskID string) (*dtask.Task, error) {
	return r.cards.Get(ctx, tenantID, taskID)
}

// Board returns a board, also an archived one.
func (r *LoadReader) Board(ctx context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error) {
	return r.boards.GetDefinition(ctx, tenantID, boardID)
}

// Boards returns the boards of the tenant, or of one workspace, that are not archived.
func (r *LoadReader) Boards(ctx context.Context, tenantID, workspaceID string) ([]dboard.BoardDefinition, error) {
	var all []dboard.BoardDefinition
	for {
		page := pagination.PageRequest{Limit: pagination.MaxLimit, Offset: len(all)}
		items, total, err := r.boards.ListDefinitions(ctx, tenantID, workspaceID, "", dpolicy.ReadScope{All: true}, page)
		all = append(all, items...)
		if err != nil || len(items) == 0 || int64(len(all)) >= total {
			return all, err
		}
	}
}

// Loads returns the columns of a board that have a WIP limit. It counts nothing
// when there are none.
func (r *LoadReader) Loads(ctx context.Context, b *dboard.BoardDefinition) ([]ColumnLoad, error) {
	var loads []ColumnLoad
	for _, column := range b.Columns {
		if column.WIPLimit != nil {
			loads = append(loads, ColumnLoad{Column: column})
		}
	}
	if len(loads) == 0 {
		return nil, nil
	}
	scope := dtask.Filter{BoardID: &b.ID, WorkspaceID: b.WorkspaceID}
	scope.ApplyBoardTriageDefault()
	counts, err := r.cards.CountPerState(ctx, b.TenantID, scope)
	if err != nil {
		return nil, err
	}
	for i := range loads {
		for _, state := range loads[i].Column.StateKeys {
			loads[i].Usage += counts[state].Active
		}
	}
	return loads, nil
}

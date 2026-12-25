package integration

import (
	"context"
	"testing"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

const (
	snapshotCards     = pagination.MaxLimit + 50
	snapshotReview    = 30 // the oldest cards, in review
	snapshotCancelled = 5  // of those, cancelled
	snapshotPending   = 7  // more cards, the newest, awaiting triage
)

// snapshotFixture is a board with more cards than one public task page.
func snapshotFixture(t *testing.T) (context.Context, *postgres.Store, *appboard.Service, string) {
	t.Helper()
	ctx, store := requireDatabase(t)
	boardID, taskIDs := fixtureBoard(t, ctx, store, snapshotCards+snapshotPending)
	mustExec(ctx, t, store, `UPDATE board_definitions SET columns = '[
		{"key":"backlog","label":"Backlog","state_keys":["backlog"]},
		{"key":"review","label":"Review","state_keys":["review"],"wip_limit":10}]' WHERE id = $1`, boardID)
	mustExec(ctx, t, store, `UPDATE tasks SET state_key = 'review' WHERE id = ANY($1::uuid[])`, taskIDs[:snapshotReview])
	mustExec(ctx, t, store, `UPDATE tasks SET cancelled_at = now() WHERE id = ANY($1::uuid[])`, taskIDs[:snapshotCancelled])
	mustExec(ctx, t, store, `UPDATE tasks SET triage_state = 'pending' WHERE id = ANY($1::uuid[])`, taskIDs[snapshotCards:])
	tasks := apptask.NewService(postgres.NewTaskRepo(store), nil, nil, allowBoardEnforcer{}, nil, nil, nil)
	return ctx, store, appboard.NewService(postgres.NewBoardRepo(store), tasks, nil, allowBoardEnforcer{}), boardID
}

func snapshotColumn(t *testing.T, s *dboard.BoardSnapshot, key string) dboard.ColumnWithCards {
	t.Helper()
	for _, c := range s.Columns {
		if c.Column.Key == key {
			return c
		}
	}
	t.Fatalf("no column %q", key)
	return dboard.ColumnWithCards{}
}

// TestBoardSnapshotReturnsMoreThanOnePage: the public page limit must not
// silently drop cards from the board.
func TestBoardSnapshotReturnsMoreThanOnePage(t *testing.T) {
	ctx, _, boards, boardID := snapshotFixture(t)
	s, err := boards.Snapshot(ctx, seedTenantID, appboard.SnapshotOptions{BoardID: boardID})
	if err != nil {
		t.Fatal(err)
	}
	backlog, review := snapshotColumn(t, s, "backlog"), snapshotColumn(t, s, "review")
	if got := len(backlog.Cards) + len(review.Cards); got != snapshotCards || s.Total != snapshotCards {
		t.Errorf("cards = %d, total = %d, want %d of each", got, s.Total, snapshotCards)
	}
	if want := snapshotReview - snapshotCancelled; review.WIPUsage != want || !review.OverLimit {
		t.Errorf("review wip = %d, over = %v, want %d, true", review.WIPUsage, review.OverLimit, want)
	}
}

// TestBoardSnapshotSaysItIsTruncated: over its limit the snapshot keeps the
// newest cards, while totals and WIP still cover the ones left out. Cards
// awaiting triage are reported separately, truncated or not.
func TestBoardSnapshotSaysItIsTruncated(t *testing.T) {
	ctx, _, boards, boardID := snapshotFixture(t)
	for _, tc := range []struct {
		limit, cards int
		truncated    bool
	}{
		{snapshotCards - 1, snapshotCards - 1, true},
		{snapshotCards, snapshotCards, false},
		{100, 100, true}, // leaves out every review card
	} {
		s, err := boards.Snapshot(ctx, seedTenantID, appboard.SnapshotOptions{BoardID: boardID, Limit: tc.limit})
		if err != nil {
			t.Fatal(err)
		}
		backlog, review := snapshotColumn(t, s, "backlog"), snapshotColumn(t, s, "review")
		if got := len(backlog.Cards) + len(review.Cards); got != tc.cards || s.Truncated != tc.truncated || s.Limit != tc.limit {
			t.Errorf("limit %d: cards = %d, truncated = %v, limit = %d; want %d, %v", tc.limit, got, s.Truncated, s.Limit, tc.cards, tc.truncated)
		}
		if s.HiddenPendingTriage != snapshotPending {
			t.Errorf("limit %d: hidden pending = %d, want %d", tc.limit, s.HiddenPendingTriage, snapshotPending)
		}
		if s.Total != snapshotCards || backlog.CardCount != snapshotCards-snapshotReview || review.CardCount != snapshotReview {
			t.Errorf("limit %d: total = %d, backlog = %d, review = %d", tc.limit, s.Total, backlog.CardCount, review.CardCount)
		}
		if want := snapshotReview - snapshotCancelled; review.WIPUsage != want || !review.OverLimit {
			t.Errorf("limit %d: review wip = %d, over = %v, want %d, true", tc.limit, review.WIPUsage, review.OverLimit, want)
		}
	}
}

// TestPublicTaskListKeepsPageLimit guards the limit the snapshot bypasses.
func TestPublicTaskListKeepsPageLimit(t *testing.T) {
	ctx, store, _, boardID := snapshotFixture(t)
	items, _, err := postgres.NewTaskRepo(store).List(ctx, seedTenantID, dtask.Filter{BoardID: &boardID}, pagination.PageRequest{Limit: 1000})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != pagination.MaxLimit {
		t.Errorf("page = %d cards, want %d", len(items), pagination.MaxLimit)
	}
}

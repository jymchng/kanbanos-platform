package activity_test

import (
	"context"
	"testing"

	appactivity "github.com/kanbanos/platform/internal/application/activity"
	dactivity "github.com/kanbanos/platform/internal/domain/activity"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

type fakeActivityRepo struct {
	entries []dactivity.Entry
	total   int64
	page    pagination.PageRequest
	boardID string
}

func (f *fakeActivityRepo) BoardFeed(_ context.Context, _, boardID string, page pagination.PageRequest) ([]dactivity.Entry, int64, error) {
	f.boardID = boardID
	f.page = page
	return f.entries, f.total, nil
}

func TestBoardFeedNormalizesPagination(t *testing.T) {
	repo := &fakeActivityRepo{
		entries: []dactivity.Entry{{ID: "e1", Kind: dactivity.KindComment}},
		total:   1,
	}
	svc := appactivity.NewService(repo)
	page, err := svc.BoardFeed(context.Background(), "t1", "b1", pagination.PageRequest{Limit: 500, Offset: -2})
	if err != nil {
		t.Fatalf("BoardFeed: %v", err)
	}
	if repo.boardID != "b1" {
		t.Errorf("board id not forwarded: %q", repo.boardID)
	}
	if repo.page.Limit != pagination.MaxLimit || repo.page.Offset != 0 {
		t.Errorf("pagination not normalized: %+v", repo.page)
	}
	if page.Total != 1 || page.Limit != pagination.MaxLimit || len(page.Items) != 1 {
		t.Errorf("unexpected page: %+v", page)
	}
}

func TestBoardFeedEmptyIsAnEmptySlice(t *testing.T) {
	svc := appactivity.NewService(&fakeActivityRepo{})
	page, err := svc.BoardFeed(context.Background(), "t1", "b1", pagination.PageRequest{})
	if err != nil {
		t.Fatalf("BoardFeed: %v", err)
	}
	if page.Items == nil {
		t.Fatalf("items must be an empty slice, not nil")
	}
}

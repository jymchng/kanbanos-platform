package activity_test

import (
	"context"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	"testing"

	appactivity "github.com/kanbanos/platform/internal/application/activity"
	dactivity "github.com/kanbanos/platform/internal/domain/activity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

type fakeActivityRepo struct {
	entries   []dactivity.Entry
	total     int64
	page      pagination.PageRequest
	boardID   string
	skipCount bool
}

func (f *fakeActivityRepo) BoardFeed(_ context.Context, _, boardID string, _ dpolicy.ReadScope, page pagination.PageRequest, skipCount bool) ([]dactivity.Entry, int64, error) {
	f.boardID = boardID
	f.page = page
	f.skipCount = skipCount
	return f.entries, f.total, nil
}

func TestBoardFeedNormalizesPagination(t *testing.T) {
	repo := &fakeActivityRepo{
		entries: []dactivity.Entry{{ID: "e1", Kind: dactivity.KindComment}},
		total:   1,
	}
	svc := appactivity.NewService(repo, policytest.AllowAll{})
	page, err := svc.BoardFeed(context.Background(), "t1", "b1", pagination.PageRequest{Limit: 500, Offset: -2}, true)
	if err != nil {
		t.Fatalf("BoardFeed: %v", err)
	}
	if repo.boardID != "b1" {
		t.Errorf("board id not forwarded: %q", repo.boardID)
	}
	if repo.page.Limit != pagination.MaxLimit || repo.page.Offset != 0 {
		t.Errorf("pagination not normalized: %+v", repo.page)
	}
	if !repo.skipCount {
		t.Error("skipCount was not forwarded to the repository")
	}
	if page.Total != 1 || page.Limit != pagination.MaxLimit || len(page.Items) != 1 {
		t.Errorf("unexpected page: %+v", page)
	}
}

func TestBoardFeedEmptyIsAnEmptySlice(t *testing.T) {
	svc := appactivity.NewService(&fakeActivityRepo{}, policytest.AllowAll{})
	page, err := svc.BoardFeed(context.Background(), "t1", "b1", pagination.PageRequest{}, false)
	if err != nil {
		t.Fatalf("BoardFeed: %v", err)
	}
	if page.Items == nil {
		t.Fatalf("items must be an empty slice, not nil")
	}
}

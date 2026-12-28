// Package activity implements the merged board activity feed.
package activity

import (
	"context"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dactivity "github.com/kanbanos/platform/internal/domain/activity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Repository abstracts the read-only activity feed query.
type Repository interface {
	// BoardFeed returns what happened on a board that the caller may read. The
	// scope is for the cards of other boards that agents on it are busy with.
	BoardFeed(ctx context.Context, tenantID, boardID string, scope dpolicy.ReadScope, page pagination.PageRequest, skipCount bool) ([]dactivity.Entry, int64, error)
}

// Service exposes the board activity stream.
type Service struct {
	repo     Repository
	enforcer apppolicy.Reader
}

func NewService(repo Repository, enforcer apppolicy.Reader) *Service {
	return &Service{repo: repo, enforcer: enforcer}
}

// BoardFeed returns one page of the merged, newest-first activity stream for
// a board. When skipCount is set the exact COUNT(*) is skipped and total is a
// lower bound: the rows already passed plus the page itself, and one more when
// the page is full so offset pagination can continue.
func (s *Service) BoardFeed(ctx context.Context, tenantID, boardID string, page pagination.PageRequest, skipCount bool) (pagination.Page[dactivity.Entry], error) {
	req := page.Normalize()
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return pagination.Page[dactivity.Entry]{}, err
	}
	items, total, err := s.repo.BoardFeed(ctx, tenantID, boardID, scope, req, skipCount)
	if err != nil {
		return pagination.Page[dactivity.Entry]{}, err
	}
	return pagination.NewPage(items, total, req), nil
}

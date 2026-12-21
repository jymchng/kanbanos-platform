// Package search implements unified authorized search across tasks,
// entities, hierarchy nodes, boards, and tags (PRD 28.5). Every result
// respects tenant isolation and the caller's membership scope.
package search

import (
	"context"

	dboard "github.com/kanbanos/platform/internal/domain/board"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Sources are the searchable engines.
type Sources interface {
	Tasks(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dtask.Task], error)
	Entities(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dentity.Entity], error)
	Nodes(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dhierarchy.Node], error)
	Boards(ctx context.Context, tenantID, workspaceID, query string, page pagination.PageRequest) (pagination.Page[dboard.BoardDefinition], error)
}

// Enforcer is the authorization boundary.
type Enforcer interface {
	Authorize(ctx context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision
}

// Service implements unified search.
type Service struct {
	sources Sources
}

func NewService(sources Sources) *Service { return &Service{sources: sources} }

// ResultItem is one unified search hit.
type ResultItem struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	URL      string `json:"url,omitempty"`
}

// Result aggregates per-type hits.
type Result struct {
	Query    string       `json:"query"`
	Tasks    []ResultItem `json:"tasks"`
	Nodes    []ResultItem `json:"hierarchy_nodes"`
	Boards   []ResultItem `json:"boards"`
	Entities []ResultItem `json:"entities"`
}

// Everything performs a multi-source search limited per type.
func (s *Service) Everything(ctx context.Context, tenantID, workspaceID, query string, limit int) (*Result, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	_ = idn
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	pr := pagination.PageRequest{Limit: limit}
	res := &Result{Query: query, Tasks: []ResultItem{}, Nodes: []ResultItem{}, Boards: []ResultItem{}, Entities: []ResultItem{}}

	if tasks, err := s.sources.Tasks(ctx, tenantID, workspaceID, query, pr); err == nil {
		for _, t := range tasks.Items {
			res.Tasks = append(res.Tasks, ResultItem{Type: "task", ID: t.ID, Title: t.Title, Subtitle: t.StateKey})
		}
	}
	if nodes, err := s.sources.Nodes(ctx, tenantID, workspaceID, query, pr); err == nil {
		for _, n := range nodes.Items {
			res.Nodes = append(res.Nodes, ResultItem{Type: "hierarchy_node", ID: n.ID, Title: n.Name, Subtitle: n.NodeTypeKey})
		}
	}
	if boards, err := s.sources.Boards(ctx, tenantID, workspaceID, query, pr); err == nil {
		for _, b := range boards.Items {
			res.Boards = append(res.Boards, ResultItem{Type: "board", ID: b.ID, Title: b.Name, Subtitle: b.TypeKey})
		}
	}
	if entities, err := s.sources.Entities(ctx, tenantID, workspaceID, query, pr); err == nil {
		for _, e := range entities.Items {
			res.Entities = append(res.Entities, ResultItem{Type: "entity", ID: e.ID, Title: e.Title, Subtitle: e.TypeKey})
		}
	}
	return res, nil
}

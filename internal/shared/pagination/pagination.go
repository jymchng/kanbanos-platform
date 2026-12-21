// Package pagination provides shared pagination primitives for list endpoints.
package pagination

import apperrors "github.com/kanbanos/platform/internal/shared/errors"

const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// PageRequest describes a single page of results.
type PageRequest struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

// Normalize clamps the request to sane bounds.
func (p PageRequest) Normalize() PageRequest {
	if p.Limit <= 0 {
		p.Limit = DefaultLimit
	}
	if p.Limit > MaxLimit {
		p.Limit = MaxLimit
	}
	if p.Offset < 0 {
		p.Offset = 0
	}
	return p
}

// Page is a generic result page. Generics are deliberately limited to this
// container; domain models remain non-generic per the Go conventions.
type Page[T any] struct {
	Items  []T   `json:"items"`
	Total  int64 `json:"total"`
	Limit  int   `json:"limit"`
	Offset int   `json:"offset"`
}

func NewPage[T any](items []T, total int64, req PageRequest) Page[T] {
	n := req.Normalize()
	if items == nil {
		items = []T{}
	}
	return Page[T]{Items: items, Total: total, Limit: n.Limit, Offset: n.Offset}
}

// SortDirection for ordered listings.
type SortDirection string

const (
	Asc  SortDirection = "asc"
	Desc SortDirection = "desc"
)

func (s SortDirection) Validate() error {
	switch s {
	case Asc, Desc, "":
		return nil
	default:
		return apperrors.Validation("invalid sort direction %q, must be asc or desc", string(s))
	}
}

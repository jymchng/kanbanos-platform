// Package audit implements the immutable activity/configuration history
// (PRD 24). Records are append-only; the actor (human, agent, service
// account, or system) is identified on every event.
package audit

import (
	"context"

	daudit "github.com/kanbanos/platform/internal/domain/audit"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	appid "github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Repository abstracts audit persistence (append-only).
type Repository interface {
	Append(ctx context.Context, e *daudit.Event) error
	List(ctx context.Context, tenantID string, f Filter, page pagination.PageRequest) ([]daudit.Event, int64, error)
}

// Filter narrows audit listings.
type Filter struct {
	ActorID      string `json:"actor_id"`
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
	Action       string `json:"action"`
	Source       string `json:"source"`
}

// Service records and lists audit events.
type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service { return &Service{repo: repo} }

// Record appends an audit event. The actor is derived from the request
// context when available; background jobs record with an explicit actor.
func (s *Service) Record(ctx context.Context, evt daudit.Event) error {
	idn, ok := appctx.IdentityFrom(ctx)
	if ok {
		evt.ActorID = idn.ID
		evt.ActorType = daudit.ActorType(idn.Type)
	}
	if evt.ActorType == "" {
		evt.ActorType = daudit.ActorSystem
	}
	if evt.ActorID == "" {
		evt.ActorID = "system"
	}
	evt.ID = appid.NewID()
	evt.CorrelationID = appctx.CorrelationIDFrom(ctx)
	evt.Source = orDefault(appctx.RequestIDFrom(ctx), evt.Source)
	evt.At = clock.Now()
	return s.repo.Append(ctx, &evt)
}

// RecordAction is a convenience for explicit audit calls from workers.
func (s *Service) RecordAction(ctx context.Context, tenantID, actorType, actorID, action, resourceType, resourceID string, before, after interface{ MarshalJSON() ([]byte, error) }) error {
	_ = before
	_ = after
	return s.Record(ctx, daudit.Event{
		TenantID:     tenantID,
		ActorType:    daudit.ActorType(actorType),
		ActorID:      actorID,
		Action:       action,
		ResourceType: resourceType,
		ResourceID:   resourceID,
	})
}

func (s *Service) List(ctx context.Context, tenantID string, f Filter, page pagination.PageRequest) (pagination.Page[daudit.Event], error) {
	items, total, err := s.repo.List(ctx, tenantID, f, page.Normalize())
	if err != nil {
		return pagination.Page[daudit.Event]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

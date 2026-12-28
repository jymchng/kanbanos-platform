// Package agentevents implements agent-scoped event subscriptions: identity-
// scoped filters over the domain event outbox, cursor-based replay, delivery
// acknowledgement, expiry and the fan-out dispatcher used by the outbox
// consumer.
package agentevents

import (
	"context"
	"log/slog"
	"regexp"
	"strings"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Tunables for subscription lifetime, poll size and delivery retention.
const (
	DefaultExpiry = 7 * 24 * time.Hour
	MaxExpiry     = 30 * 24 * time.Hour

	DefaultPollLimit = 50
	MaxPollLimit     = 200

	DefaultRetention             = 7 * 24 * time.Hour
	MaxDeliveriesPerSubscription = 2000

	MaxEventTypes = 50
)

// ResourceType is the policy resource these subscriptions authorize against.
const ResourceType = "agent_event_subscription"

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Repository abstracts subscription and delivery persistence. Every method
// is tenant-scoped; identity checks are part of the query contract.
type Repository interface {
	CreateSubscription(ctx context.Context, sub *devent.Subscription, scope dpolicy.ReadScope) error
	GetSubscription(ctx context.Context, tenantID, subscriptionID string) (*devent.Subscription, error)
	ListSubscriptions(ctx context.Context, tenantID, identityID string, page pagination.PageRequest) ([]devent.Subscription, int64, error)
	// UpdateSubscription saves the filters, status and expiry. The cursor and
	// the push target are written only when change says so, because the pusher
	// updates them concurrently.
	UpdateSubscription(ctx context.Context, sub *devent.Subscription, change SubscriptionChange, scope dpolicy.ReadScope) error
	CountPushTargets(ctx context.Context, tenantID, identityID, exceptID string) (int, error)
	DeleteSubscription(ctx context.Context, tenantID, subscriptionID, identityID string) error

	LatestEventSeq(ctx context.Context, tenantID string) (int64, error)
	// Events about cards, boards and nodes outside the scope are left out and
	// not counted, and cannot be acknowledged.
	ListDeliveries(ctx context.Context, tenantID, subscriptionID string, cursor int64, scope dpolicy.ReadScope, limit int) ([]devent.Delivery, error)
	AckDelivery(ctx context.Context, tenantID, identityID, deliveryID string, scope dpolicy.ReadScope) (*devent.Delivery, error)
	SubscriptionStats(ctx context.Context, tenantID, subscriptionID string, scope dpolicy.ReadScope) (pending, lag int64, err error)
}

// SubscriptionChange names the optional parts of an update.
type SubscriptionChange struct {
	Cursor   bool
	Delivery bool
	Board    bool
	Task     bool
}

// FanOutStore is the dispatcher side: matching subscriptions receive
// persisted deliveries, expired subscriptions and old deliveries are pruned.
type FanOutStore interface {
	FanOut(ctx context.Context, evt devent.Event) (int, error)
	PruneExpiredSubscriptions(ctx context.Context) (int64, error)
	PruneDeliveries(ctx context.Context, retain time.Duration, maxPerSubscription int) (int64, error)
}

// Enforcer is the authorization boundary (implemented by application/policy).
type Enforcer interface {
	Authorize(ctx context.Context, action, resourceType string, res dpolicy.Resource) dpolicy.Decision
	ReadScope(ctx context.Context, tenantID string) (dpolicy.ReadScope, error)
}

// Service implements subscription use cases for the agent-facing API.
type Service struct {
	repo     Repository
	enforcer Enforcer
	now      func() time.Time
	sockets  *SocketDelivery
}

// NewService constructs the subscription service.
func NewService(repo Repository, enforcer Enforcer) *Service {
	return &Service{repo: repo, enforcer: enforcer, now: clock.Now}
}

// EnableSocketDelivery lets subscriptions name a Unix domain socket. Without
// it such requests are refused.
func (s *Service) EnableSocketDelivery(d SocketDelivery) { s.sockets = &d }

// CreateInput registers a subscription for the caller.
type CreateInput struct {
	Name       string     `json:"name"`
	EventTypes []string   `json:"event_types"`
	BoardID    string     `json:"board_id"`
	TaskID     string     `json:"task_id"`
	Status     string     `json:"status"`
	ExpiresAt  *time.Time `json:"expires_at"`

	Delivery *DeliveryInput `json:"delivery"`
}

// UpdateInput patches a subscription. Pointer fields are only applied when
// present; BoardID/TaskID with an empty string clear the filter, and
// ClearExpiry removes the expiry timestamp.
type UpdateInput struct {
	Name        *string    `json:"name"`
	EventTypes  *[]string  `json:"event_types"`
	BoardID     *string    `json:"board_id"`
	TaskID      *string    `json:"task_id"`
	Status      *string    `json:"status"`
	ExpiresAt   *time.Time `json:"expires_at"`
	ClearExpiry bool       `json:"clear_expires_at"`
	Cursor      *int64     `json:"cursor"`

	Delivery DeliveryPatch `json:"delivery"`
}

// EventPage is one poll/replay slice of deliveries.
type EventPage struct {
	SubscriptionID string            `json:"subscription_id"`
	Events         []devent.Delivery `json:"events"`
	NextCursor     int64             `json:"next_cursor"`
	HasMore        bool              `json:"has_more"`
}

// Create registers a subscription owned by the authenticated identity.
// The cursor starts at the tenant's latest event so lag is meaningful; only
// events consumed from now on are delivered (there is no historical backfill).
func (s *Service) Create(ctx context.Context, tenantID string, in CreateInput) (*devent.Subscription, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := s.authorize(ctx, tenantID, dpolicy.ActionExecute, dpolicy.ActionCreate); err != nil {
		return nil, err
	}
	types, err := normalizeEventTypes(in.EventTypes)
	if err != nil {
		return nil, err
	}
	status := devent.SubscriptionActive
	if in.Status != "" {
		status = devent.SubscriptionStatus(in.Status)
		if !status.Valid() {
			return nil, apperrors.Validation("invalid subscription status %q", in.Status)
		}
	}
	since, err := s.repo.LatestEventSeq(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	expires, err := s.resolveExpiry(now, in.ExpiresAt)
	if err != nil {
		return nil, err
	}
	subID := id.NewID()
	target, err := s.pushTarget(ctx, tenantID, idn.ID, subID, in.Delivery)
	if err != nil {
		return nil, err
	}
	sub := &devent.Subscription{
		ID:         subID,
		TenantID:   tenantID,
		IdentityID: idn.ID,
		Name:       strings.TrimSpace(in.Name),
		EventTypes: types,
		BoardID:    optionalID(in.BoardID),
		TaskID:     optionalID(in.TaskID),
		Cursor:     since,
		Status:     status,
		CreatedAt:  now,
		UpdatedAt:  now,
		ExpiresAt:  expires,
		Delivery:   target,
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if err := s.repo.CreateSubscription(ctx, sub, scope); err != nil {
		return nil, err
	}
	created, err := s.repo.GetSubscription(ctx, tenantID, sub.ID)
	if err != nil {
		return nil, err
	}
	s.revealSecret(created, sub.Delivery)
	return created, nil
}

// List returns the caller's subscriptions with delivery lag/pending counts.
func (s *Service) List(ctx context.Context, tenantID string, page pagination.PageRequest) (pagination.Page[devent.Subscription], error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return pagination.Page[devent.Subscription]{}, apperrors.Unauthorized("authentication required")
	}
	if err := s.authorize(ctx, tenantID, dpolicy.ActionView); err != nil {
		return pagination.Page[devent.Subscription]{}, err
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return pagination.Page[devent.Subscription]{}, err
	}
	req := page.Normalize()
	items, total, err := s.repo.ListSubscriptions(ctx, tenantID, idn.ID, req)
	if err != nil {
		return pagination.Page[devent.Subscription]{}, err
	}
	for i := range items {
		items[i].PendingDeliveries, items[i].LagEvents, _ = s.repo.SubscriptionStats(ctx, tenantID, items[i].ID, scope)
	}
	return pagination.NewPage(items, total, req), nil
}

// Get returns one of the caller's subscriptions.
func (s *Service) Get(ctx context.Context, tenantID, subscriptionID string) (*devent.Subscription, error) {
	if err := s.authorize(ctx, tenantID, dpolicy.ActionView); err != nil {
		return nil, err
	}
	sub, err := s.owned(ctx, tenantID, subscriptionID)
	if err != nil {
		return nil, err
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	sub.PendingDeliveries, sub.LagEvents, _ = s.repo.SubscriptionStats(ctx, tenantID, sub.ID, scope)
	return sub, nil
}

// Update patches one of the caller's subscriptions.
func (s *Service) Update(ctx context.Context, tenantID, subscriptionID string, in UpdateInput) (*devent.Subscription, error) {
	if err := s.authorize(ctx, tenantID, dpolicy.ActionExecute, dpolicy.ActionEdit); err != nil {
		return nil, err
	}
	sub, err := s.owned(ctx, tenantID, subscriptionID)
	if err != nil {
		return nil, err
	}
	now := s.now()
	if in.Name != nil {
		sub.Name = strings.TrimSpace(*in.Name)
	}
	if in.EventTypes != nil {
		types, err := normalizeEventTypes(*in.EventTypes)
		if err != nil {
			return nil, err
		}
		sub.EventTypes = types
	}
	if in.BoardID != nil {
		sub.BoardID = optionalID(*in.BoardID)
	}
	if in.TaskID != nil {
		sub.TaskID = optionalID(*in.TaskID)
	}
	if in.Status != nil {
		status := devent.SubscriptionStatus(*in.Status)
		if !status.Valid() {
			return nil, apperrors.Validation("invalid subscription status %q", *in.Status)
		}
		sub.Status = status
	}
	if in.ClearExpiry {
		sub.ExpiresAt = nil
	} else if in.ExpiresAt != nil {
		expires, err := s.resolveExpiry(now, in.ExpiresAt)
		if err != nil {
			return nil, err
		}
		sub.ExpiresAt = expires
	}
	if in.Cursor != nil {
		if *in.Cursor < 0 {
			return nil, apperrors.Validation("cursor cannot be negative")
		}
		sub.Cursor = *in.Cursor
	}
	if in.Delivery.Set {
		if sub.Delivery, err = s.pushTarget(ctx, tenantID, sub.IdentityID, sub.ID, in.Delivery.Target); err != nil {
			return nil, err
		}
	}
	sub.UpdatedAt = now
	change := SubscriptionChange{Cursor: in.Cursor != nil, Delivery: in.Delivery.Set, Board: in.BoardID != nil, Task: in.TaskID != nil}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	if err := s.repo.UpdateSubscription(ctx, sub, change, scope); err != nil {
		return nil, err
	}
	updated, err := s.repo.GetSubscription(ctx, tenantID, sub.ID)
	if err != nil {
		return nil, err
	}
	if in.Delivery.Set {
		s.revealSecret(updated, sub.Delivery)
	}
	updated.PendingDeliveries, updated.LagEvents, _ = s.repo.SubscriptionStats(ctx, tenantID, sub.ID, scope)
	return updated, nil
}

// Delete removes one of the caller's subscriptions (deliveries cascade).
func (s *Service) Delete(ctx context.Context, tenantID, subscriptionID string) error {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return apperrors.Unauthorized("authentication required")
	}
	if err := s.authorize(ctx, tenantID, dpolicy.ActionExecute, dpolicy.ActionDelete); err != nil {
		return err
	}
	if err := s.repo.DeleteSubscription(ctx, tenantID, subscriptionID, idn.ID); err != nil {
		return err
	}
	return nil
}

// Events returns deliveries after a cursor (poll fallback with replay).
// cursor < 0 means "from the subscription's stored cursor".
func (s *Service) Events(ctx context.Context, tenantID, subscriptionID string, cursor int64, limit int) (*EventPage, error) {
	if err := s.authorize(ctx, tenantID, dpolicy.ActionView); err != nil {
		return nil, err
	}
	sub, err := s.owned(ctx, tenantID, subscriptionID)
	if err != nil {
		return nil, err
	}
	if cursor < 0 {
		cursor = sub.Cursor
	}
	if limit <= 0 {
		limit = DefaultPollLimit
	}
	if limit > MaxPollLimit {
		limit = MaxPollLimit
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	items, err := s.repo.ListDeliveries(ctx, tenantID, sub.ID, cursor, scope, limit+1)
	if err != nil {
		return nil, err
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	next := cursor
	if len(items) > 0 {
		next = items[len(items)-1].EventSeq
	}
	return &EventPage{SubscriptionID: sub.ID, Events: items, NextCursor: next, HasMore: hasMore}, nil
}

// Ack marks a delivery processed and advances the subscription cursor.
func (s *Service) Ack(ctx context.Context, tenantID, deliveryID string) (*devent.Delivery, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := s.authorize(ctx, tenantID, dpolicy.ActionExecute, dpolicy.ActionEdit); err != nil {
		return nil, err
	}
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return s.repo.AckDelivery(ctx, tenantID, idn.ID, deliveryID, scope)
}

// owned loads a subscription and enforces identity isolation: another
// identity's subscription is reported as not found, never as forbidden.
func (s *Service) owned(ctx context.Context, tenantID, subscriptionID string) (*devent.Subscription, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	sub, err := s.repo.GetSubscription(ctx, tenantID, subscriptionID)
	if err != nil {
		return nil, err
	}
	if sub.IdentityID != idn.ID {
		return nil, apperrors.NotFound("subscription not found")
	}
	return sub, nil
}

func (s *Service) authorize(ctx context.Context, tenantID string, actions ...string) error {
	reason := "no matching role permission"
	for _, action := range actions {
		dec := s.enforcer.Authorize(ctx, action, ResourceType, dpolicy.Resource{
			Type: ResourceType, TenantID: tenantID,
			AnyMembership: true, // subscriptions belong to the caller, not to the tenant
		})
		if dec.Allowed {
			return nil
		}
		reason = dec.Reason
	}
	return apperrors.Forbidden("forbidden: %s", reason)
}

func (s *Service) resolveExpiry(now time.Time, requested *time.Time) (*time.Time, error) {
	if requested == nil {
		expires := now.Add(DefaultExpiry)
		return &expires, nil
	}
	if !requested.After(now) {
		return nil, apperrors.Validation("expires_at must be in the future")
	}
	if requested.Sub(now) > MaxExpiry {
		return nil, apperrors.Validation("expires_at cannot be more than %d days ahead", int(MaxExpiry.Hours()/24))
	}
	expires := requested.UTC()
	return &expires, nil
}

func normalizeEventTypes(in []string) ([]string, error) {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, raw := range in {
		t := strings.TrimSpace(raw)
		if t == "" {
			return nil, apperrors.Validation("event_types cannot contain empty values")
		}
		if len(t) > 120 {
			return nil, apperrors.Validation("event type %q is too long", t)
		}
		if seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > MaxEventTypes {
		return nil, apperrors.Validation("at most %d event types are allowed", MaxEventTypes)
	}
	return out, nil
}

func optionalID(v string) *string {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil
	}
	out := v
	return &out
}

// ValidateBoardOrTaskID is exported for the transport to fail fast with a
// precise message before a database cast error.
func ValidateBoardOrTaskID(field, value string) error {
	if value == "" {
		return nil
	}
	if !uuidPattern.MatchString(value) {
		return apperrors.Validation("%s must be a UUID", field)
	}
	return nil
}

// Dispatcher fans consumed outbox events out to matching subscriptions (Emit,
// for the outbox consumer) and keeps storage bounded (Prune, a periodic job).
type Dispatcher struct {
	store     FanOutStore
	logger    *slog.Logger
	retain    time.Duration
	maxPerSub int
}

// DispatcherOptions configures retention.
type DispatcherOptions struct {
	Retention          time.Duration
	MaxPerSubscription int
}

// NewDispatcher constructs the outbox-to-subscription fan-out.
func NewDispatcher(store FanOutStore, logger *slog.Logger, opts DispatcherOptions) *Dispatcher {
	if opts.Retention <= 0 {
		opts.Retention = DefaultRetention
	}
	if opts.MaxPerSubscription <= 0 {
		opts.MaxPerSubscription = MaxDeliveriesPerSubscription
	}
	return &Dispatcher{
		store: store, logger: logger, retain: opts.Retention,
		maxPerSub: opts.MaxPerSubscription,
	}
}

// Emit delivers one domain event to every matching subscription. Errors do
// not stop the outbox: the worker logs them and goes on.
func (d *Dispatcher) Emit(ctx context.Context, evt devent.Event) error {
	n, err := d.store.FanOut(ctx, evt)
	if err != nil {
		return err
	}
	if n > 0 && d.logger != nil {
		d.logger.Debug("agent event delivered", "event", evt.Type, "seq", evt.Seq, "subscriptions", n)
	}
	return nil
}

// Prune drops expired subscriptions and old deliveries. It scans whole tables,
// so it must not run in an event's transaction.
func (d *Dispatcher) Prune(ctx context.Context) {
	if n, err := d.store.PruneExpiredSubscriptions(ctx); err != nil {
		if d.logger != nil {
			d.logger.Warn("prune expired agent subscriptions failed", "error", err)
		}
	} else if n > 0 && d.logger != nil {
		d.logger.Info("dropped expired agent subscriptions", "count", n)
	}
	if n, err := d.store.PruneDeliveries(ctx, d.retain, d.maxPerSub); err != nil {
		if d.logger != nil {
			d.logger.Warn("prune agent event deliveries failed", "error", err)
		}
	} else if n > 0 && d.logger != nil {
		d.logger.Debug("pruned agent event deliveries", "count", n)
	}
}

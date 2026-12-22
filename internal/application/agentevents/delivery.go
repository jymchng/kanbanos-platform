package agentevents

import (
	"bytes"
	"context"
	"encoding/json"

	devent "github.com/kanbanos/platform/internal/domain/event"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/udswire"
)

// MaxPushTargetsPerIdentity keeps one identity from using up the worker's
// connections.
const MaxPushTargetsPerIdentity = 10

// SocketDelivery is what the API needs to accept socket targets.
type SocketDelivery struct {
	// Check reports why a path may not be used. The worker checks again at
	// every connect; this one only gives the caller an early answer.
	Check func(path string) error
	// MasterSecret (AUTH_SECRET) is what handshake secrets are derived from.
	MasterSecret string
}

// DeliveryInput asks for events to be pushed.
type DeliveryInput struct {
	Type string `json:"type"`
	Path string `json:"path"`
}

// DeliveryPatch tells an absent field (keep) from null (stop pushing) and an
// object (set or replace the target, with a new secret).
type DeliveryPatch struct {
	Set    bool
	Target *DeliveryInput
}

// UnmarshalJSON is only called when the field is present, including for null.
func (p *DeliveryPatch) UnmarshalJSON(raw []byte) error {
	*p = DeliveryPatch{Set: true}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil
	}
	p.Target = &DeliveryInput{}
	return json.Unmarshal(raw, p.Target)
}

func (s *Service) pushTarget(ctx context.Context, tenantID, identityID, subscriptionID string, in *DeliveryInput) (*devent.DeliveryTarget, error) {
	if in == nil {
		return nil, nil
	}
	if in.Type != devent.DeliveryUDS {
		return nil, apperrors.Validation("delivery.type must be %q", devent.DeliveryUDS)
	}
	if s.sockets == nil {
		return nil, apperrors.Validation("socket delivery is not enabled on this KanbanOS server")
	}
	if err := s.sockets.Check(in.Path); err != nil {
		return nil, apperrors.Validation("delivery.path: %v", err)
	}
	n, err := s.repo.CountPushTargets(ctx, tenantID, identityID, subscriptionID)
	if err != nil {
		return nil, err
	}
	if n >= MaxPushTargetsPerIdentity {
		return nil, apperrors.Validation("at most %d subscriptions per identity can push to a socket", MaxPushTargetsPerIdentity)
	}
	return &devent.DeliveryTarget{Type: in.Type, Path: in.Path}, nil
}

// revealSecret adds the handshake secret to the one response that set the
// target. saved carries the generation the repository assigned.
func (s *Service) revealSecret(out *devent.Subscription, saved *devent.DeliveryTarget) {
	if out.Delivery != nil && saved != nil && out.Delivery.Generation == saved.Generation {
		out.Delivery.Secret = udswire.DeriveSecret(s.sockets.MasterSecret, udswire.ChannelEvents, out.ID, saved.Generation)
	}
}

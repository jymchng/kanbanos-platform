package agent

import (
	"context"

	dagent "github.com/kanbanos/platform/internal/domain/agent"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

type profileReader interface {
	GetProfile(ctx context.Context, tenantID, agentID string) (*dagent.Profile, error)
}

// AssignCheck tells whether a card may be assigned to an agent.
type AssignCheck struct {
	profiles profileReader
	types    TaskTypeReader
}

func NewAssignCheck(profiles profileReader, types TaskTypeReader) *AssignCheck {
	return &AssignCheck{profiles: profiles, types: types}
}

// CheckAssignable refuses an agent that lacks a capability which the card type
// requires, as claiming the card does. The agent's concurrency limits apply to
// claims and executions, not to assigned cards.
func (c *AssignCheck) CheckAssignable(ctx context.Context, tenantID, agentID, typeKey string) error {
	var capabilities []string
	profile, err := c.profiles.GetProfile(ctx, tenantID, agentID)
	switch {
	case err == nil:
		capabilities = profile.Capabilities
	case !apperrors.Is(err, apperrors.CodeNotFound):
		return err
	}
	ok, err := capabilityMatch(ctx, c.types, tenantID, typeKey, capabilities)
	if err == nil && !ok {
		err = apperrors.Validation("agent %s lacks required capabilities for task type %q", agentID, typeKey)
	}
	return err
}

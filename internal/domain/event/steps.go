package event

import (
	"context"
	"time"
)

// The steps in which the worker handles an event.
const (
	StepAutomation   = "automation"
	StepNotification = "notification"
	StepWebhook      = "webhook"
	StepAgentEvents  = "agent_events"
)

// PartRunner runs the parts of a step on their own, see Part.
type PartRunner func(ctx context.Context, part string, fn func(ctx context.Context) error) error

type partRunnerKey struct{}

// WithPartRunner returns a context in which Part uses run; nil for none.
func WithPartRunner(ctx context.Context, run PartRunner) context.Context {
	return context.WithValue(ctx, partRunnerKey{}, run)
}

// Part runs one part of handling an event, such as one automation rule or one
// recipient. In the worker a part that fails is undone, kept and tried again on
// its own, and Part returns nil so that the others go on. Elsewhere, and within
// another part, it only calls fn.
//
// A retry calls the whole step again but runs only the parts it is about, so
// what a step does outside of its parts must not write and must come first.
func Part(ctx context.Context, part string, fn func(ctx context.Context) error) error {
	if run, _ := ctx.Value(partRunnerKey{}).(PartRunner); run != nil {
		return run(ctx, part, fn)
	}
	return fn(ctx)
}

// StepFailure is one part of an event that failed and is due again.
type StepFailure struct {
	ID       string
	Event    Event
	Step     string
	Part     string // empty for the whole step
	Attempts int    // failed so far
}

// StepFailures sums up what failed, for administrators.
type StepFailures struct {
	Step      string `json:"step"`
	EventType string `json:"event_type"`
	// GivenUp counts the parts that are not tried again by themselves,
	// Retrying those that are.
	GivenUp   int       `json:"given_up"`
	Retrying  int       `json:"retrying"`
	LastError string    `json:"last_error"`
	FirstAt   time.Time `json:"first_at"`
	LastAt    time.Time `json:"last_at"`
}

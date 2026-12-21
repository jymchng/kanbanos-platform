// Package ctx carries request-scoped values (identity, tenant, workspace,
// request id, actor type) through the call chain. Transport adapters set these
// values after authentication; application services read them.
package ctx

import (
	"context"
)

type ctxKey int

const (
	keyIdentity ctxKey = iota + 1
	keyWorkspace
	keyRequestID
	keyCorrelationID
	keyActorType
)

// ActorType mirrors authx.ActorType without importing it here to avoid cycles.
type ActorType string

const (
	ActorHuman   ActorType = "human"
	ActorAgent   ActorType = "agent"
	ActorService ActorType = "service"
	ActorSystem  ActorType = "system"
)

// IdentityContext describes the authenticated caller.
type IdentityContext struct {
	ID       string
	TenantID string
	Type     ActorType
	Email    string
}

func WithIdentity(parent context.Context, idn IdentityContext) context.Context {
	return context.WithValue(parent, keyIdentity, idn)
}

func IdentityFrom(ctx context.Context) (IdentityContext, bool) {
	idn, ok := ctx.Value(keyIdentity).(IdentityContext)
	return idn, ok
}

// IsSystem reports whether ctx belongs to the platform itself: a background
// job, or a call made before authentication such as login. Authorization
// treats such callers as trusted, so every authenticated route must install
// an identity first.
func IsSystem(ctx context.Context) bool {
	idn, ok := IdentityFrom(ctx)
	return !ok || idn.Type == ActorSystem
}

func WithWorkspaceID(parent context.Context, workspaceID string) context.Context {
	return context.WithValue(parent, keyWorkspace, workspaceID)
}

func WorkspaceIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(keyWorkspace).(string)
	return v
}

func WithRequestID(parent context.Context, requestID string) context.Context {
	return context.WithValue(parent, keyRequestID, requestID)
}

func RequestIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(keyRequestID).(string)
	return v
}

func WithCorrelationID(parent context.Context, correlationID string) context.Context {
	return context.WithValue(parent, keyCorrelationID, correlationID)
}

func CorrelationIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(keyCorrelationID).(string)
	return v
}

func WithActorType(parent context.Context, actorType ActorType) context.Context {
	return context.WithValue(parent, keyActorType, actorType)
}

func ActorTypeFrom(ctx context.Context) ActorType {
	if idn, ok := IdentityFrom(ctx); ok {
		return idn.Type
	}
	v, _ := ctx.Value(keyActorType).(ActorType)
	if v == "" {
		return ActorSystem
	}
	return v
}

// ActorID returns the acting identity ID, or "system" when unauthenticated
// (e.g. background jobs acting on behalf of the platform).
func ActorID(ctx context.Context) string {
	if idn, ok := IdentityFrom(ctx); ok && idn.ID != "" {
		return idn.ID
	}
	return "system"
}

// Package common defines cross-cutting application contracts: transaction
// execution, event publication, and audit recording. Infrastructure
// implements these interfaces; domain and application code depend only on
// the interfaces (dependency direction rule, PRD 5.3).
package common

import (
	"context"

	"github.com/kanbanos/platform/internal/domain/audit"
	"github.com/kanbanos/platform/internal/domain/event"
)

// TxRunner executes fn within a database transaction. The transaction is
// carried via the context so repositories and the event publisher
// participate in the same transaction automatically.
type TxRunner interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// EventPublisher persists domain events (transactional outbox, PRD 21.3).
type EventPublisher interface {
	Publish(ctx context.Context, evt event.Event) error
}

// AuditRecorder appends immutable audit records (PRD 24).
type AuditRecorder interface {
	Record(ctx context.Context, evt audit.Event) error
}

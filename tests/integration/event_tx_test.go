package integration

import (
	"context"
	"testing"

	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/shared/id"
)

func TestEventHandlerStatementsFailAlone(t *testing.T) {
	ctx, store := requireDatabase(t)
	mustExec(ctx, t, store, `UPDATE domain_events SET published_at=now() WHERE published_at IS NULL`)
	mustExec(ctx, t, store, `CREATE TABLE IF NOT EXISTS event_tx_probe (name TEXT PRIMARY KEY)`)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DROP TABLE event_tx_probe`) })
	insert := func(ctx context.Context, name string) error {
		_, err := store.Exec(ctx, `INSERT INTO event_tx_probe VALUES ($1)`, name)
		return err
	}
	evt := assignment(ctx, t, store, id.NewID(), "probe")
	_, ok, err := store.ConsumeNext(ctx, func(ctx context.Context, got devent.Event) {
		if got.ID != evt.ID {
			t.Errorf("event = %s, want %s", got.ID, evt.ID)
		}
		if err := insert(ctx, "first"); err != nil {
			t.Error(err)
		}
		if err := insert(ctx, "first"); err == nil {
			t.Error("a duplicate was accepted")
		}
		// An error that arrives while reading rows.
		rows, err := store.Query(ctx, `SELECT 1/(2-n) FROM generate_series(1,3) n`)
		if err == nil {
			for rows.Next() {
			}
			err = rows.Err()
			rows.Close()
		}
		if err == nil {
			t.Error("a division by zero was accepted")
		}
		// A write that returns rows, then a failure: the write stays.
		rows, err = store.Query(ctx, `INSERT INTO event_tx_probe VALUES ('returning') RETURNING name`)
		if err != nil {
			t.Error(err)
		} else {
			rows.Close()
		}
		if err := insert(ctx, "returning"); err == nil {
			t.Error("a duplicate was accepted")
		}
		// A nested transaction is one step, and its failure leaves the rest.
		if err := store.InTx(ctx, func(ctx context.Context) error {
			if err := insert(ctx, "undone"); err != nil {
				t.Error(err)
			}
			return insert(ctx, "first")
		}); err == nil {
			t.Error("a failing nested transaction succeeded")
		}
		if err := store.InTx(ctx, func(ctx context.Context) error { return insert(ctx, "nested") }); err != nil {
			t.Error(err)
		}
		if err := insert(ctx, "nested"); err == nil {
			t.Error("a duplicate was accepted")
		}
	})
	if !ok || err != nil {
		t.Fatalf("ConsumeNext = %v, %v", ok, err)
	}
	if got := scalar[string](ctx, t, store, `SELECT string_agg(name, ' ' ORDER BY name) FROM event_tx_probe`); got != "first nested returning" {
		t.Errorf("stored = %q", got)
	}
	if _, ok, err := store.ConsumeNext(ctx, func(context.Context, devent.Event) { t.Error("event handled twice") }); ok || err != nil {
		t.Errorf("second ConsumeNext = %v, %v; want nothing to do", ok, err)
	}
}

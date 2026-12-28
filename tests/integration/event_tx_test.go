package integration

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	devent "github.com/kanbanos/platform/internal/domain/event"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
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
	done, err := store.ConsumeNext(ctx, nil, func(ctx context.Context, got devent.Event) error {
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
		return nil
	})
	if done == nil || err != nil {
		t.Fatalf("ConsumeNext = %v, %v", done, err)
	}
	if got := scalar[string](ctx, t, store, `SELECT string_agg(name, ' ' ORDER BY name) FROM event_tx_probe`); got != "first nested returning" {
		t.Errorf("stored = %q", got)
	}
	if again, err := store.ConsumeNext(ctx, nil, func(context.Context, devent.Event) error { t.Error("event handled twice"); return nil }); again != nil || err != nil {
		t.Errorf("second ConsumeNext = %v, %v; want nothing to do", again, err)
	}
}

// Three workers: one holds a card's first event and then stops. The others
// neither wait for that card nor take its later events.
func TestBusyCardIsPassedOverAndKeepsItsOrder(t *testing.T) {
	ctx, store := requireDatabase(t)
	mustExec(ctx, t, store, `UPDATE domain_events SET published_at=now() WHERE published_at IS NULL`)
	busy, other := id.NewID(), id.NewID()
	first := assignment(ctx, t, store, busy, "1")
	second := assignment(ctx, t, store, busy, "2")
	third := assignment(ctx, t, store, busy, "3")
	free := assignment(ctx, t, store, other, "4")

	holderCtx, stopHolder := context.WithCancel(ctx)
	defer stopHolder()
	holding, ended := make(chan string, 1), make(chan error, 1)
	go func() {
		_, err := store.ConsumeNext(holderCtx, nil, func(ctx context.Context, evt devent.Event) error {
			holding <- evt.ID
			<-ctx.Done()
			return nil
		})
		ended <- err
	}()
	if got := <-holding; got != first.ID {
		t.Fatalf("first claim = %s, want the oldest event", got)
	}

	// While the second worker handles the other card, the third finds nothing.
	short, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	next := func(during func()) string {
		t.Helper()
		evt, err := store.ConsumeNext(short, nil, func(context.Context, devent.Event) error {
			if during != nil {
				during()
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if evt == nil {
			return ""
		}
		return evt.ID
	}
	if got := next(func() {
		if got := next(nil); got != "" {
			t.Errorf("third worker took %s of a busy card", got)
		}
	}); got != free.ID {
		t.Errorf("second worker took %q, want the free card's event", got)
	}

	stopHolder()
	if err := <-ended; err == nil {
		t.Error("the stopped worker reported success")
	}
	for i, want := range []devent.Event{first, second, third} {
		if got := next(nil); got != want.ID {
			t.Errorf("claim %d after the stop = %q, want %s", i+1, got, want.ID)
		}
	}
}

func TestDeadlockedEventIsHandledAgain(t *testing.T) {
	ctx, store := requireDatabase(t)
	mustExec(ctx, t, store, `UPDATE domain_events SET published_at=now() WHERE published_at IS NULL`)
	mustExec(ctx, t, store, `CREATE TABLE IF NOT EXISTS deadlock_probe (name TEXT PRIMARY KEY, n INT NOT NULL DEFAULT 0)`)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DROP TABLE deadlock_probe`) })
	mustExec(ctx, t, store, `INSERT INTO deadlock_probe (name) VALUES ('ours'), ('theirs')`)
	evt := assignment(ctx, t, store, id.NewID(), "deadlock")
	add := func(ctx context.Context, name string) error {
		_, err := store.Exec(ctx, `UPDATE deadlock_probe SET n=n+1 WHERE name=$1`, name)
		return err
	}

	other, err := pgx.Connect(ctx, databaseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(context.Background())
	// The other side never looks for a deadlock, so the event is its victim.
	for _, sql := range []string{`SET deadlock_timeout='10min'`, `BEGIN`, `UPDATE deadlock_probe SET n=n WHERE name='theirs'`} {
		if _, err := other.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	released := make(chan error, 1)
	got, err := store.ConsumeNext(ctx, nil, func(ctx context.Context, _ devent.Event) error {
		if err := add(ctx, "ours"); err != nil {
			t.Error(err)
		}
		go func() {
			_, err := other.Exec(context.Background(), `UPDATE deadlock_probe SET n=n WHERE name='ours'`)
			if err == nil {
				_, err = other.Exec(context.Background(), `COMMIT`)
			}
			released <- err
		}()
		waitFor(t, 10*time.Second, "the other side to wait", func() bool {
			return scalar[bool](context.Background(), t, store, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity
				WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'UPDATE deadlock_probe%')`)
		})
		// Inside a step, where repositories hide the PostgreSQL error.
		if err := store.InTx(ctx, func(ctx context.Context) error { return add(ctx, "theirs") }); err == nil {
			t.Error("no deadlock")
		}
		if err := add(ctx, "ours"); err == nil {
			t.Error("a statement ran after the deadlock")
		}
		return nil
	})
	if err == nil || got == nil || got.ID != evt.ID {
		t.Fatalf("ConsumeNext = %v, %v; want the event and an error", got, err)
	}
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	if got, err := store.ConsumeNext(ctx, nil, func(ctx context.Context, _ devent.Event) error {
		_ = add(ctx, "ours")
		_ = add(ctx, "theirs")
		return nil
	}); err != nil || got == nil || got.ID != evt.ID {
		t.Fatalf("second ConsumeNext = %v, %v; want the same event", got, err)
	}
	if got := scalar[string](ctx, t, store, `SELECT string_agg(n::text, ' ') FROM deadlock_probe`); got != "1 1" {
		t.Errorf("counters = %q, want each effect once", got)
	}
}

// A handler that needs a second connection and gets none swallows the error.
// The event must still stay unpublished, without what the handler wrote.
func TestEventStaysOpenWhenItsHandlerGetsNoConnection(t *testing.T) {
	ctx, store := requireDatabase(t, func(cfg *pgxpool.Config) { cfg.MaxConns, cfg.MinConns = 1, 0 })
	mustExec(ctx, t, store, `UPDATE domain_events SET published_at=now() WHERE published_at IS NULL`)
	evt, effect := assignment(ctx, t, store, id.NewID(), "busy"), id.NewID()
	store.LimitWait(200 * time.Millisecond)
	write := func(ctx context.Context) {
		if _, err := store.Exec(ctx, `UPDATE domain_events SET actor_id=$1 WHERE id=$2`, effect, evt.ID); err != nil {
			t.Error(err)
		}
	}
	got, err := store.ConsumeNext(ctx, nil, func(ctx context.Context, _ devent.Event) error {
		write(ctx)
		_, _ = store.FetchBatch(ctx, 1) // uses the pool, not the event's transaction
		return nil
	})
	if got == nil || !apperrors.Is(err, apperrors.CodeUnavailable) {
		t.Fatalf("ConsumeNext = %v, %v; want the event and an unavailable error", got, err)
	}
	if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM domain_events WHERE id=$1 AND published_at IS NULL AND actor_id::text<>$2`, evt.ID, effect); n != 1 {
		t.Error("the event was published or kept a partial effect")
	}
	if got, err := store.ConsumeNext(ctx, nil, func(ctx context.Context, _ devent.Event) error { write(ctx); return nil }); got == nil || err != nil {
		t.Fatalf("second attempt = %v, %v", got, err)
	}
}

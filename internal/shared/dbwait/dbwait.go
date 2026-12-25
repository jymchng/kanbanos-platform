// Package dbwait tells a caller that work done with its context gave up
// waiting for a database connection, also when a layer in between swallowed
// the error or turned it into another one, such as a denied permission.
package dbwait

import (
	"context"
	"sync/atomic"
)

type key struct{}

// Watched records whether a wait timed out. It is safe for concurrent use.
type Watched struct{ timedOut atomic.Bool }

// Watch returns a context whose failed waits the returned value records.
func Watch(ctx context.Context) (context.Context, *Watched) {
	w := &Watched{}
	return context.WithValue(ctx, key{}, w), w
}

// Report records that waiting for a connection timed out.
func Report(ctx context.Context) {
	if w, ok := ctx.Value(key{}).(*Watched); ok {
		w.timedOut.Store(true)
	}
}

// TimedOut reports whether any wait timed out.
func (w *Watched) TimedOut() bool { return w.timedOut.Load() }

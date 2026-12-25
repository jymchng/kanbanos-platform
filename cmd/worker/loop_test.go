package main

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func startLoop(t *testing.T, l *loop) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { l.run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
}

func TestIdleLoopFetchesOncePerPollInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fetches, scans := 0, 0
		dueTick := time.NewTicker(time.Minute)
		defer dueTick.Stop()
		startLoop(t, &loop{
			batchSize: 50, pollInterval: 2 * time.Second, wake: make(chan struct{}),
			consume: func(context.Context) (int, error) { fetches++; return 0, nil },
			dueTick: dueTick.C, dueScan: func(context.Context) { scans++ },
		})
		time.Sleep(61 * time.Second)
		synctest.Wait()
		// One at startup, then one per 2 s; the other tick adds none.
		if fetches != 31 {
			t.Errorf("fetches in 61 s = %d, want 31", fetches)
		}
		if scans != 1 {
			t.Errorf("due scans = %d, want 1", scans)
		}
	})
}

func TestLoopConsumesAsSoonAsItIsWoken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wake := make(chan struct{}, 1)
		var at []time.Time
		startLoop(t, &loop{
			batchSize: 50, pollInterval: time.Hour, wake: wake,
			consume: func(context.Context) (int, error) { at = append(at, time.Now()); return 0, nil },
		})
		time.Sleep(time.Minute)
		sent := time.Now()
		wake <- struct{}{}
		synctest.Wait()
		if len(at) != 2 || !at[1].Equal(sent) {
			t.Fatalf("fetches = %v, want the second at %v", at, sent)
		}
	})
}

func TestLoopDrainsFullBatchesWithoutWaitingAndStillRunsJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		batches := []int{50, 50, 50, 7}
		fetches, scans := 0, 0
		var drained time.Time
		dueTick := make(chan time.Time, 1)
		dueTick <- start
		startLoop(t, &loop{
			batchSize: 50, pollInterval: time.Hour, wake: make(chan struct{}),
			consume: func(context.Context) (int, error) {
				n := batches[fetches]
				fetches++
				if fetches == len(batches) {
					drained = time.Now()
					if scans != 1 {
						t.Errorf("due scans during the drain = %d, want 1", scans)
					}
				}
				return n, nil
			},
			dueTick: dueTick, dueScan: func(context.Context) { scans++ },
		})
		synctest.Wait()
		if fetches != len(batches) || !drained.Equal(start) {
			t.Fatalf("fetches = %d, drained after %v; want %d with no wait", fetches, drained.Sub(start), len(batches))
		}
	})
}

func TestLoopBacksOffAfterAnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wake := make(chan struct{}, 1)
		var fetches atomic.Int32
		startLoop(t, &loop{
			batchSize: 50, pollInterval: 2 * time.Second, wake: wake,
			consume: func(context.Context) (int, error) { fetches.Add(1); return 0, errors.New("database down") },
		})
		wake <- struct{}{}
		time.Sleep(time.Second)
		synctest.Wait()
		if n := fetches.Load(); n != 1 {
			t.Fatalf("fetches in the first second = %d, want 1", n)
		}
		time.Sleep(1500 * time.Millisecond)
		synctest.Wait()
		if n := fetches.Load(); n != 2 {
			t.Fatalf("fetches after the interval = %d, want 2", n)
		}
	})
}

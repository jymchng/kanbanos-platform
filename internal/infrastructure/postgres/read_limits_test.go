package postgres

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kanbanos/platform/internal/application/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestReadLimitsKeepTheLastKnownState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out strings.Builder
		var mu sync.Mutex
		var tenants []string
		failure := errors.New("database is down")
		database := func(has []string, err error) {
			mu.Lock()
			defer mu.Unlock()
			tenants, failure = has, err
		}
		l := &ReadLimits{logger: slog.New(slog.NewTextHandler(&out, nil)), load: func(context.Context) ([]string, error) {
			mu.Lock()
			defer mu.Unlock()
			return tenants, failure
		}}
		ctx, cancel := context.WithCancel(t.Context())
		wake := make(chan struct{}, 1)
		go l.Run(ctx, wake)
		is := func(when string, want bool) {
			t.Helper()
			synctest.Wait()
			if got, err := l.Limited("a"); err != nil || got != want {
				t.Errorf("%s: limited = %v, %v, want %v", when, got, err, want)
			}
		}

		time.Sleep(readLimitsPoll)
		synctest.Wait()
		if _, err := l.Limited("a"); !apperrors.Is(err, apperrors.CodeUnavailable) {
			t.Errorf("before the first successful read: %v, want unavailable", err)
		}
		database([]string{"a"}, nil)
		time.Sleep(readLimitsPoll)
		is("after a poll", true)
		database(nil, errors.New("database is down"))
		time.Sleep(time.Hour)
		is("while the database is down", true)
		if n := strings.Count(out.String(), "could not be refreshed"); n != 2 {
			t.Errorf("logged %d outages, want 2:\n%s", n, out.String())
		}
		database(nil, nil)
		wake <- struct{}{}
		is("after a notification", false)
		cancel()
	})
}

func TestReadLimitsAreRefusedWhilePathsArePending(t *testing.T) {
	if err := policy.CheckReadPaths(nil); err != nil {
		t.Errorf("no tenant has the limit: %v", err)
	}
	if err := policy.CheckReadPaths([]string{"a"}); (err != nil) != (len(policy.PendingReadPaths) > 0) {
		t.Errorf("%d pending paths: %v", len(policy.PendingReadPaths), err)
	}
}

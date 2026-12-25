package main

import (
	"io"
	"log/slog"
	"testing"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestOnlyFailuresOfTheEventSetItAside(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{"connection lost", apperrors.Internal("connection lost"), 1},
		{"no free connection", apperrors.Unavailable("busy"), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &consumer{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), setAsideFor: time.Minute}
			for range maxEventFailures {
				c.failed(&devent.Event{Seq: 7}, now, tc.err)
			}
			if got := c.setAside(now); len(got) != tc.want {
				t.Errorf("set aside = %v, want %d events", got, tc.want)
			}
		})
	}
}

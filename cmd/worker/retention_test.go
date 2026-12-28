package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestDeliveryRetention(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 90 * 24 * time.Hour, "0": 0, "0s": 0, "720h": 720 * time.Hour} {
		if got, err := deliveryRetention(raw); got != want || err != nil {
			t.Errorf("%q = %v, %v; want %v", raw, got, err, want)
		}
	}
	for _, raw := range []string{"90", "90d", "-1h", "forever"} {
		if _, err := deliveryRetention(raw); err == nil || !strings.Contains(err.Error(), raw) {
			t.Errorf("%q: error = %v, want one that names the value", raw, err)
		}
	}
}

func TestPruneDeliveriesIsBoundedAndLogsWhatItDeleted(t *testing.T) {
	var out bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&out, nil))
	left := map[string]int64{"webhook_deliveries": 1500, "automation_alert_deliveries": 50000}
	calls := 0
	prune := func(_ context.Context, queue string, before time.Time, limit int) (int64, error) {
		calls++
		if age := time.Since(before); age < time.Hour || age > time.Hour+time.Minute {
			t.Errorf("deletes what finished %v ago, want 1h", age)
		}
		if queue == "email_deliveries" {
			return 0, errors.New("broken")
		}
		n := min(left[queue], int64(limit))
		left[queue] -= n
		return n, nil
	}
	pruneDeliveries(context.Background(), prune, time.Hour, logger)
	for _, want := range []string{"table=email_deliveries error=broken", "table=webhook_deliveries count=1500", "table=automation_alert_deliveries count=10000"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, out.String())
		}
	}

	out.Reset()
	calls = 0
	pruneDeliveries(context.Background(), prune, 0, logger)
	if calls != 0 {
		t.Error("retention 0 deleted something")
	}
	pruneDeliveries(context.Background(), func(context.Context, string, time.Time, int) (int64, error) { return 0, nil }, time.Hour, logger)
	if out.Len() != 0 {
		t.Errorf("logged although nothing was deleted: %s", out.String())
	}
}

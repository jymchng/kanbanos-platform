package ratelimit

import (
	"testing"
	"time"
)

func TestLimiterTokenBucket(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(Config{RatePerSecond: 1, Burst: 2})
	l.now = func() time.Time { return now }

	if d := l.Allow("agent"); !d.Allowed || d.Remaining != 1 {
		t.Fatalf("first call = %+v, want allowed with 1 remaining", d)
	}
	if d := l.Allow("agent"); !d.Allowed || d.Remaining != 0 {
		t.Fatalf("second call = %+v, want allowed with 0 remaining", d)
	}
	if d := l.Allow("agent"); d.Allowed {
		t.Fatalf("third call = %+v, want limited", d)
	} else if d.RetryAfter < 900*time.Millisecond || d.RetryAfter > 1100*time.Millisecond {
		t.Errorf("RetryAfter = %v, want about 1s", d.RetryAfter)
	}
	// One second later exactly one token has refilled.
	now = now.Add(time.Second)
	if d := l.Allow("agent"); !d.Allowed {
		t.Fatalf("call after refill = %+v, want allowed", d)
	}
}

func TestLimiterIsolatesKeys(t *testing.T) {
	l := New(Config{RatePerSecond: 1, Burst: 1})
	if d := l.Allow("a"); !d.Allowed {
		t.Fatal("a should be allowed")
	}
	if d := l.Allow("a"); d.Allowed {
		t.Fatal("a should be limited")
	}
	if d := l.Allow("b"); !d.Allowed {
		t.Fatal("b must have its own bucket")
	}
}

func TestLimiterBurstCap(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(Config{RatePerSecond: 100, Burst: 3})
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if d := l.Allow("k"); !d.Allowed {
			t.Fatalf("call %d should be allowed", i)
		}
	}
	if d := l.Allow("k"); d.Allowed {
		t.Fatal("burst cap should have been reached")
	}
	// A long idle period refills only up to burst, not beyond.
	now = now.Add(time.Minute)
	for i := 0; i < 3; i++ {
		if d := l.Allow("k"); !d.Allowed {
			t.Fatalf("call %d after refill should be allowed", i)
		}
	}
	if d := l.Allow("k"); d.Allowed {
		t.Fatal("refill must not exceed burst")
	}
}

func TestLimiterAllowNAndEviction(t *testing.T) {
	now := time.Unix(0, 0)
	l := New(Config{RatePerSecond: 1, Burst: 5})
	l.now = func() time.Time { return now }
	if d := l.AllowN("k", 3); !d.Allowed || d.Remaining != 2 {
		t.Fatalf("AllowN(3) = %+v, want allowed with 2 remaining", d)
	}
	if d := l.AllowN("k", 10); d.Allowed {
		t.Fatal("request above burst should be denied")
	}
	// After the idle window the bucket has refilled, so eviction removes it.
	l.mu.Lock()
	l.evictLocked(now.Add(11 * time.Minute))
	l.mu.Unlock()
	if got := l.Buckets(); got != 0 {
		t.Fatalf("buckets = %d, want 0 after eviction", got)
	}
}

func TestInvalidConfigFallsBackToDefault(t *testing.T) {
	l := New(Config{RatePerSecond: -1, Burst: 0})
	if l.Config() != DefaultConfig {
		t.Errorf("config = %+v, want default", l.Config())
	}
	if err := (Config{RatePerSecond: 1, Burst: 1}).Validate(); err != nil {
		t.Errorf("valid config rejected: %v", err)
	}
}

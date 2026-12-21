// Package ratelimit implements an in-process token bucket used to bound
// inbound work per key (for example an MCP identity or session). It has no
// external dependencies and is safe for concurrent use.
package ratelimit

import (
	"fmt"
	"math"
	"sync"
	"time"
)

// Config describes a token bucket: RatePerSecond tokens are added per second
// up to Burst tokens.
type Config struct {
	RatePerSecond float64
	Burst         int
}

// DefaultConfig is deliberately generous: it protects against runaway callers
// without throttling normal agent traffic.
var DefaultConfig = Config{RatePerSecond: 50, Burst: 100}

// Validate reports whether the configuration is usable.
func (c Config) Validate() error {
	if c.RatePerSecond <= 0 {
		return fmt.Errorf("rate per second must be positive")
	}
	if c.Burst <= 0 {
		return fmt.Errorf("burst must be positive")
	}
	return nil
}

func (c Config) normalized() Config {
	if c.Validate() != nil {
		return DefaultConfig
	}
	return c
}

// Decision is the outcome of one token acquisition.
type Decision struct {
	Allowed    bool
	Limit      int
	Remaining  int
	RetryAfter time.Duration
}

type bucket struct {
	tokens   float64
	last     time.Time
	lastSeen time.Time
}

// Limiter is a map of token buckets keyed by an arbitrary string (identity,
// session, IP, ...). Idle buckets are evicted so long-lived processes do not
// grow without bound.
type Limiter struct {
	mu      sync.Mutex
	cfg     Config
	buckets map[string]*bucket
	now     func() time.Time
	calls   uint64
}

// New builds a limiter. Invalid configurations fall back to DefaultConfig.
func New(cfg Config) *Limiter {
	return &Limiter{
		cfg:     cfg.normalized(),
		buckets: map[string]*bucket{},
		now:     time.Now,
	}
}

// Config returns the effective configuration.
func (l *Limiter) Config() Config { return l.cfg }

// Allow acquires one token for key.
func (l *Limiter) Allow(key string) Decision { return l.AllowN(key, 1) }

// AllowN acquires n tokens for key. A request larger than the burst is denied
// with a retry hint rather than erroring.
func (l *Limiter) AllowN(key string, n float64) Decision {
	if n <= 0 {
		n = 1
	}
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()

	l.calls++
	if l.calls%1024 == 0 {
		l.evictLocked(now)
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: float64(l.cfg.Burst), last: now}
		l.buckets[key] = b
	} else if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens = math.Min(float64(l.cfg.Burst), b.tokens+elapsed*l.cfg.RatePerSecond)
		b.last = now
	}
	b.lastSeen = now

	if b.tokens >= n {
		b.tokens -= n
		return Decision{Allowed: true, Limit: l.cfg.Burst, Remaining: int(math.Floor(b.tokens))}
	}
	deficit := n - b.tokens
	wait := time.Duration(deficit / l.cfg.RatePerSecond * float64(time.Second))
	if wait < time.Millisecond {
		wait = time.Millisecond
	}
	return Decision{Allowed: false, Limit: l.cfg.Burst, Remaining: int(math.Floor(b.tokens)), RetryAfter: wait}
}

// evictLocked drops buckets that have been idle for ten minutes and are
// full after refill: they carry no useful state and would otherwise
// accumulate forever.
func (l *Limiter) evictLocked(now time.Time) {
	for key, b := range l.buckets {
		if now.Sub(b.lastSeen) <= 10*time.Minute {
			continue
		}
		tokens := b.tokens
		if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
			tokens = math.Min(float64(l.cfg.Burst), tokens+elapsed*l.cfg.RatePerSecond)
		}
		if tokens >= float64(l.cfg.Burst)-0.001 {
			delete(l.buckets, key)
		}
	}
}

// Buckets returns the number of tracked keys (for tests and diagnostics).
func (l *Limiter) Buckets() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.buckets)
}

package postgres

import (
	"testing"
	"time"

	dtask "github.com/kanbanos/platform/internal/domain/task"
)

func TestCommentStatsCacheHitScopeExpiryAndInvalidate(t *testing.T) {
	now := time.Unix(0, 0)
	c := newCommentStatsCache(time.Minute)
	c.now = func() time.Time { return now }

	key := commentStatsKey("tenant-1", "task-1")
	if _, ok := c.get(key); ok {
		t.Fatal("empty cache must miss")
	}
	want := dtask.CommentStats{Total: 3, Resolved: 1, Unresolved: 2, Replies: 1}
	c.put(key, want)
	if got, ok := c.get(key); !ok || got != want {
		t.Fatalf("get = %+v, %v; want %+v, true", got, ok, want)
	}
	// Keys are tenant scoped.
	if _, ok := c.get(commentStatsKey("tenant-2", "task-1")); ok {
		t.Error("another tenant must not see the cached summary")
	}

	// Entries expire after the TTL.
	now = now.Add(2 * time.Minute)
	if _, ok := c.get(key); ok {
		t.Error("expired entry must miss")
	}

	// A comment change drops the entry immediately.
	c.put(key, want)
	c.invalidate(key)
	if _, ok := c.get(key); ok {
		t.Error("invalidated entry must miss")
	}
}

func TestCommentStatsCacheBoundsEntries(t *testing.T) {
	c := newCommentStatsCache(time.Hour)
	c.max = 2
	for _, key := range []string{"a", "b", "c"} {
		c.put(key, dtask.CommentStats{Total: 1})
	}
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	if n > c.max {
		t.Errorf("cache holds %d entries, want at most %d", n, c.max)
	}
}

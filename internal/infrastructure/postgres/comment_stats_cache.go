package postgres

import (
	"sync"
	"time"

	dtask "github.com/kanbanos/platform/internal/domain/task"
)

// commentStatsTTL bounds how stale a cached discussion summary can get when
// another server instance writes a comment. A comment written through this
// process invalidates its entry immediately.
const commentStatsTTL = 30 * time.Second

// commentStatsMaxEntries caps the cache. Expired entries are pruned before an
// arbitrary one is dropped, so a burst of distinct tasks cannot grow it
// without bound.
const commentStatsMaxEntries = 10000

type commentStatsEntry struct {
	stats dtask.CommentStats
	at    time.Time
}

// commentStatsCache memoizes per-task discussion totals so repeated list and
// detail reads do not re-aggregate comments. Keys include the tenant, and an
// entry is dropped as soon as a comment on that task changes locally.
type commentStatsCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	max     int
	now     func() time.Time
	entries map[string]commentStatsEntry
}

func newCommentStatsCache(ttl time.Duration) *commentStatsCache {
	return &commentStatsCache{
		ttl:     ttl,
		max:     commentStatsMaxEntries,
		now:     time.Now,
		entries: map[string]commentStatsEntry{},
	}
}

// get returns a cached summary while it is still fresh.
func (c *commentStatsCache) get(key string) (dtask.CommentStats, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok {
		return dtask.CommentStats{}, false
	}
	if c.now().Sub(e.at) > c.ttl {
		delete(c.entries, key)
		return dtask.CommentStats{}, false
	}
	return e.stats, true
}

func (c *commentStatsCache) put(key string, stats dtask.CommentStats) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if len(c.entries) >= c.max {
		for k, e := range c.entries {
			if now.Sub(e.at) > c.ttl {
				delete(c.entries, k)
			}
		}
		for k := range c.entries {
			if len(c.entries) < c.max {
				break
			}
			delete(c.entries, k)
		}
	}
	c.entries[key] = commentStatsEntry{stats: stats, at: now}
}

// invalidate drops one task's summary after a comment was added or changed.
func (c *commentStatsCache) invalidate(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
}

func commentStatsKey(tenantID, taskID string) string {
	return tenantID + "\x00" + taskID
}

package bridge

import (
	"context"
	"sync"
	"time"

	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
)

const (
	// DefaultQueueLimit is the most messages the bridge holds for its clients.
	DefaultQueueLimit = 1000
	// seenLimit bounds the ids remembered for duplicate removal.
	seenLimit = 4096
)

// Entry is one message in the local mailbox.
type Entry struct {
	Seq  int64        `json:"seq"`
	Path string       `json:"path"` // "direct" or "relay"
	Msg  dmsg.Message `json:"message"`
}

// mailbox is the bounded, ordered queue shared by every local client. A
// message stays until a client acknowledges it, so a crash loses nothing that
// KanbanOS has not acked in turn.
type mailbox struct {
	mu      sync.Mutex
	limit   int
	nextSeq int64
	entries []*Entry
	byID    map[string]*Entry
	seen    map[string]struct{}
	order   []string
	notify  chan struct{}
}

func newMailbox(limit int) *mailbox {
	if limit <= 0 {
		limit = DefaultQueueLimit
	}
	return &mailbox{
		limit: limit, byID: map[string]*Entry{}, seen: map[string]struct{}{}, notify: make(chan struct{}, 1),
	}
}

// keys are the identities of a message for duplicate removal: its id and, when
// set, its idempotency key, which survives a fallback from a direct delivery
// to the relay.
func keys(m dmsg.Message) []string {
	out := []string{"m:" + m.ID}
	if m.IdempotencyKey != nil && *m.IdempotencyKey != "" {
		out = append(out, "k:"+*m.IdempotencyKey)
	}
	return out
}

// add queues a message. It reports whether it was added, whether it was a
// duplicate, or whether the mailbox is full.
func (m *mailbox) add(msg dmsg.Message, path string) (added, duplicate, full bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys(msg) {
		if _, ok := m.seen[k]; ok {
			return false, true, false
		}
	}
	if len(m.entries) >= m.limit {
		return false, false, true
	}
	m.nextSeq++
	e := &Entry{Seq: m.nextSeq, Path: path, Msg: msg}
	m.entries = append(m.entries, e)
	m.byID[msg.ID] = e
	for _, k := range keys(msg) {
		m.remember(k)
	}
	select {
	case m.notify <- struct{}{}:
	default:
	}
	return true, false, false
}

// remember records a key as handled, dropping the oldest beyond the bound.
func (m *mailbox) remember(key string) {
	if _, ok := m.seen[key]; ok {
		return
	}
	m.seen[key] = struct{}{}
	m.order = append(m.order, key)
	if len(m.order) > seenLimit {
		delete(m.seen, m.order[0])
		m.order = m.order[1:]
	}
}

// ack removes a message. The second result reports whether it was queued.
func (m *mailbox) ack(messageID string) (Entry, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.byID[messageID]
	if !ok {
		return Entry{}, false
	}
	delete(m.byID, messageID)
	for i, candidate := range m.entries {
		if candidate == e {
			m.entries = append(m.entries[:i], m.entries[i+1:]...)
			break
		}
	}
	return *e, true
}

// list returns messages after cursor.
func (m *mailbox) list(cursor int64, limit int) []Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.listLocked(cursor, limit)
}

func (m *mailbox) listLocked(cursor int64, limit int) []Entry {
	if limit <= 0 {
		limit = 50
	}
	out := make([]Entry, 0, min(limit, len(m.entries)))
	for _, e := range m.entries {
		if e.Seq <= cursor {
			continue
		}
		out = append(out, *e)
		if len(out) == limit {
			break
		}
	}
	return out
}

// wait returns the next messages, waiting up to wait for one. A cancelled
// context ends the wait.
func (m *mailbox) wait(ctx context.Context, cursor int64, limit int, wait time.Duration) []Entry {
	if out := m.list(cursor, limit); len(out) > 0 || wait <= 0 {
		return out
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	deadline := timer.C
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-deadline:
			return m.list(cursor, limit)
		case <-m.notify:
			if out := m.list(cursor, limit); len(out) > 0 {
				return out
			}
		}
	}
}

// hasRoom reports whether another message fits.
func (m *mailbox) hasRoom() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries) < m.limit
}

// size is the number of queued messages.
func (m *mailbox) size() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}

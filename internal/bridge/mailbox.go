package bridge

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
	"github.com/kanbanos/platform/internal/shared/id"
)

const (
	// DefaultQueueLimit is the most messages the bridge holds, in each
	// direction.
	DefaultQueueLimit = 256
	// handledLimit bounds the acknowledged messages remembered to recognize
	// late copies.
	handledLimit = 10000
	// pageBytes ends a page of messages early; one message always fits.
	pageBytes = 512 << 10

	// relayKeyPrefix marks the idempotency key of a message whose id was
	// chosen by the sending bridge.
	relayKeyPrefix = "bridge:"
)

// Entry is one message in the local mailbox.
type Entry struct {
	Seq  int64  `json:"seq"`
	Path string `json:"path"` // how the first copy arrived: "direct" or "relay"
	// Msg.ID is the id its sender was told, on either path.
	Msg dmsg.Message `json:"message"`

	key string
	// acks tell every party that delivered a copy that it was handled.
	acks []func()
}

type addResult int

const (
	added addResult = iota
	// duplicate: a copy is still queued; its acknowledgement covers this one.
	duplicate
	// handled: a copy was already acknowledged.
	handled
	full
	// conflict: another sender's queued message has the same id.
	conflict
)

// mailbox is the bounded, ordered queue shared by every local client. A message
// stays until a client acknowledges it or it expires.
type mailbox struct {
	mu      sync.Mutex
	limit   int
	nextSeq int64
	entries []*Entry
	handled map[string]bool
	order   []string
	changed chan struct{} // closed and replaced when a message arrives
}

func newMailbox(limit int) *mailbox {
	return &mailbox{limit: limit, handled: map[string]bool{}, changed: make(chan struct{})}
}

// identify gives a relayed message the id its sender was told. Only the
// sender's own messages can be copies of each other, so the key contains it.
func identify(m *dmsg.Message) (key string) {
	if m.IdempotencyKey != nil {
		if chosen, ok := strings.CutPrefix(*m.IdempotencyKey, relayKeyPrefix); ok && id.IsValid(chosen) {
			m.ID = chosen
		}
	}
	return m.Sender.IdentityID + "/" + m.ID
}

// add queues a message and wakes the readers.
func (m *mailbox) add(msg dmsg.Message, path string, ack func()) addResult {
	relayID := msg.ID
	key := identify(&msg)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked()
	direct := 0
	for _, e := range m.entries {
		if e.key == key {
			e.acks = append(e.acks, ack)
			return duplicate
		}
		if e.Path == "direct" {
			direct++
		}
	}
	if m.handled[key] {
		return handled
	}
	// Direct senders are not rate limited by the server, so they may not take
	// the room that relayed messages need.
	if len(m.entries) >= m.limit || (path == "direct" && direct >= max(1, m.limit/2)) {
		return full
	}
	if m.findLocked(msg.ID) >= 0 {
		if msg.ID == relayID || m.findLocked(relayID) >= 0 {
			return conflict
		}
		msg.ID = relayID
	}
	m.nextSeq++
	m.entries = append(m.entries, &Entry{Seq: m.nextSeq, Path: path, Msg: msg, key: key, acks: []func(){ack}})
	close(m.changed)
	m.changed = make(chan struct{})
	return added
}

func (m *mailbox) findLocked(messageID string) int {
	return slices.IndexFunc(m.entries, func(e *Entry) bool { return e.Msg.ID == messageID })
}

func (m *mailbox) pruneLocked() {
	now := time.Now()
	m.entries = slices.DeleteFunc(m.entries, func(e *Entry) bool { return now.After(e.Msg.ExpiresAt) })
}

// ack removes a message and tells whoever delivered it. It reports whether the
// message was queued.
func (m *mailbox) ack(messageID string) bool {
	m.mu.Lock()
	i := m.findLocked(messageID)
	if i < 0 {
		m.mu.Unlock()
		return false
	}
	e := m.entries[i]
	m.entries = slices.Delete(m.entries, i, i+1)
	m.handled[e.key] = true
	m.order = append(m.order, e.key)
	if len(m.order) > handledLimit {
		delete(m.handled, m.order[0])
		m.order = m.order[1:]
	}
	m.mu.Unlock()
	for _, ack := range e.acks {
		ack()
	}
	return true
}

// page returns messages after cursor, and whether there are more. It waits up
// to wait for the first one.
func (m *mailbox) page(ctx context.Context, cursor int64, limit int, wait time.Duration) (out []Entry, more bool) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		m.mu.Lock()
		m.pruneLocked()
		out, more = m.pageLocked(cursor, limit)
		changed := m.changed
		m.mu.Unlock()
		if len(out) > 0 || wait <= 0 {
			return out, more
		}
		select {
		case <-changed:
		case <-timer.C:
			return out, false
		case <-ctx.Done():
			return out, false
		}
	}
}

func (m *mailbox) pageLocked(cursor int64, limit int) ([]Entry, bool) {
	out := []Entry{}
	size := 0
	for _, e := range m.entries {
		if e.Seq <= cursor {
			continue
		}
		size += len(e.Msg.Body) + 1024
		if len(out) == limit || (len(out) > 0 && size > pageBytes) {
			return out, true
		}
		out = append(out, *e)
	}
	return out, false
}

// hasRoom reports whether another message fits.
func (m *mailbox) hasRoom() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked()
	return len(m.entries) < m.limit
}

// size is the number of queued messages.
func (m *mailbox) size() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.entries)
}

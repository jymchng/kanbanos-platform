package mcp

import (
	"context"
	"sync"
)

// Server-initiated notification methods (MCP 2024-11-05, PRD 19).
const (
	MethodToolsListChanged     = "notifications/tools/list_changed"
	MethodResourcesListChanged = "notifications/resources/list_changed"
	MethodPromptsListChanged   = "notifications/prompts/list_changed"
	MethodProgress             = "notifications/progress"
	MethodMessage              = "notifications/message"
)

// Notification is a server-initiated JSON-RPC notification: no id, no
// response expected.
type Notification struct {
	JSONRPC string         `json:"jsonrpc"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params,omitempty"`
}

// NewNotification builds a well-formed notification.
func NewNotification(method string, params map[string]any) Notification {
	return Notification{JSONRPC: "2.0", Method: method, Params: params}
}

// coalescable reports whether duplicate pending notifications of this method
// carry no new information (list-changed is a flag, not a stream).
func coalescable(method string) bool {
	switch method {
	case MethodToolsListChanged, MethodResourcesListChanged, MethodPromptsListChanged:
		return true
	}
	return false
}

// notificationSink is the per-transport writer of notifications.
type notificationSink interface {
	// Send writes one notification. It must be safe for concurrent use
	// with other JSON-RPC writes on the same transport.
	Send(Notification) error
	// Available reports whether notifications can be written right now
	// (a stdio writer is always available; an HTTP session only while an
	// SSE stream is attached).
	Available() bool
}

// notifier is a bounded, coalescing, ordered queue. It keeps the transport
// safe under bursts: list-changed notifications collapse to one pending
// message per method, progress/log messages preserve order, and overflow
// drops notifications instead of blocking a tool call or growing unbounded.
type notifier struct {
	mu      sync.Mutex
	pending []Notification
	queued  map[string]bool
	max     int
	dropped int
	send    func(Notification) error
}

func newNotifier(max int, send func(Notification) error) *notifier {
	if max <= 0 {
		max = 256
	}
	return &notifier{pending: make([]Notification, 0, max), queued: map[string]bool{}, max: max, send: send}
}

// Enqueue adds a notification, coalescing list-changed duplicates and
// dropping the oldest coalescable entry when the queue is full.
func (n *notifier) Enqueue(msg Notification) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if coalescable(msg.Method) && n.queued[msg.Method] {
		return
	}
	if len(n.pending) >= n.max {
		drop := -1
		for i, p := range n.pending {
			if coalescable(p.Method) {
				drop = i
				break
			}
		}
		if drop < 0 {
			n.dropped++
			return
		}
		delete(n.queued, n.pending[drop].Method)
		n.pending = append(n.pending[:drop], n.pending[drop+1:]...)
		n.dropped++
	}
	n.pending = append(n.pending, msg)
	if coalescable(msg.Method) {
		n.queued[msg.Method] = true
	}
}

// Flush writes every pending notification in order. On a write error the
// unsent remainder is dropped (the transport is gone).
func (n *notifier) Flush() error {
	n.mu.Lock()
	batch := n.pending
	n.pending = nil
	n.queued = map[string]bool{}
	n.mu.Unlock()
	for _, msg := range batch {
		if err := n.send(msg); err != nil {
			return err
		}
	}
	return nil
}

// Pending returns the number of queued notifications.
func (n *notifier) Pending() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return len(n.pending)
}

// Dropped returns how many notifications overflowed the queue.
func (n *notifier) Dropped() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.dropped
}

// Progress reporting for long tool calls: a tool receives a context carrying
// a reporter only when the client supplied a progress token.

type progressKey struct{}

type progressReporter struct {
	token any
	emit  func(Notification)
}

// WithProgress attaches a progress reporter to ctx.
func WithProgress(ctx context.Context, token any, emit func(Notification)) context.Context {
	return context.WithValue(ctx, progressKey{}, &progressReporter{token: token, emit: emit})
}

// HasProgress reports whether the caller supplied a progress token.
func HasProgress(ctx context.Context) bool {
	_, ok := ctx.Value(progressKey{}).(*progressReporter)
	return ok
}

// ReportProgress emits a progress notification when the client requested
// one; it is a no-op otherwise, so tools can call it unconditionally.
func ReportProgress(ctx context.Context, progress, total float64, message string) {
	p, ok := ctx.Value(progressKey{}).(*progressReporter)
	if !ok || p.emit == nil {
		return
	}
	params := map[string]any{"progressToken": p.token, "progress": progress}
	if total > 0 {
		params["total"] = total
	}
	if message != "" {
		params["message"] = message
	}
	p.emit(NewNotification(MethodProgress, params))
}

// Client capabilities from initialize. Unknown capabilities are retained in
// Raw so future negotiation stays forward compatible.
type clientCapabilities struct {
	Raw              map[string]any
	Sampling         bool
	RootsListChanged bool
	Experimental     bool
}

func parseClientCapabilities(raw map[string]any) clientCapabilities {
	c := clientCapabilities{Raw: raw}
	if _, ok := raw["sampling"]; ok {
		c.Sampling = true
	}
	if roots, ok := raw["roots"].(map[string]any); ok {
		if v, ok := roots["listChanged"].(bool); ok {
			c.RootsListChanged = v
		}
	}
	if _, ok := raw["experimental"]; ok {
		c.Experimental = true
	}
	return c
}

// Log levels understood by logging/setLevel and notifications/message.
var logLevels = map[string]int{
	"debug": 0, "info": 1, "notice": 2, "warning": 3,
	"error": 4, "critical": 5, "alert": 6, "emergency": 7,
}

func validLogLevel(level string) bool {
	_, ok := logLevels[level]
	return ok
}

// levelEnabled reports whether a message at level passes the session floor.
func levelEnabled(floor, level string) bool {
	min, ok := logLevels[floor]
	if !ok {
		min = logLevels["info"]
	}
	got, ok := logLevels[level]
	if !ok {
		got = logLevels["info"]
	}
	return got >= min
}

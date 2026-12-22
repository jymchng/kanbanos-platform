// Package bridge implements kanbanos-bridge: one local Unix domain socket per
// agent session that carries agent-to-agent messages and KanbanOS event pushes
// to every process of that session.
//
// # Local protocol
//
// The local protocol is newline-delimited JSON, one object per line, at most
// MaxFrame bytes without the terminator. Every frame carries "v", the protocol
// version (1). A client sends a request with an "op" and its own "id"; the
// bridge answers with the same "id" and either "ok":true and a "result" or
// "ok":false and an "error" {"code":X,"message":M}. Unknown fields are ignored.
//
// Operations:
//
//	send     to (identity_id, username, endpoint_id or topic), kind, body,
//	         reply_to, correlation_id, task_id, ttl_seconds, idempotency_key
//	receive  cursor, limit, wait_seconds, endpoint_id
//	ack      message_id, or delivery_id for an event push
//	peers    filter {identity_id, username, host_id, capability, kind}
//	ping
//	listen   subscription_id, secret: accept KanbanOS event pushes for that
//	         subscription on this connection
//
// The bridge also pushes frames that are not answers: an event delivery
//
//	{"v":1,"op":"event","subscription_id":S,
//	 "delivery":{"id":D,"event":{...},"payload_omitted":true}}
//
// which the client acknowledges with an ack for delivery_id D.
//
// Two bridges on one host deliver messages to each other directly over the
// same socket with the internal "deliver" operation, after the receiver has
// verified the sender's ticket with KanbanOS. Everything else goes through the
// server, and receivers see one stream either way.
package bridge

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
)

const (
	// ProtocolVersion is the local protocol version carried by every frame.
	ProtocolVersion = 1
	// MaxBodyBytes is the server's message body limit; a local send frame
	// carries at most that much body.
	MaxBodyBytes = appagentmsg.MaxBodyBytes
	// MaxFrame is the largest local frame: the server's message limit plus
	// room for the envelope around a body of that size.
	MaxFrame = MaxBodyBytes + 8<<10
)

// Local operations.
const (
	OpSend    = "send"
	OpReceive = "receive"
	OpAck     = "ack"
	OpPeers   = "peers"
	OpPing    = "ping"
	OpListen  = "listen"
	// OpDeliver is bridge-to-bridge direct delivery; it is not for clients.
	OpDeliver = "deliver"
	// OpEvent is pushed by the bridge to a listening client.
	OpEvent = "event"
)

// Error codes of a failed response.
const (
	CodeInvalidRequest = "invalid_request"
	CodeValidation     = "validation"
	CodeUnauthorized   = "unauthorized"
	CodeForbidden      = "forbidden"
	CodeNotFound       = "not_found"
	CodeConflict       = "conflict"
	CodeRateLimited    = "rate_limited"
	CodeQueueFull      = "queue_full"
	CodeUnavailable    = "unavailable"
	CodeInternal       = "internal"
)

var (
	// ErrFrameTooLarge reports a frame above the limit.
	ErrFrameTooLarge = errors.New("frame exceeds the size limit")
	// ErrVersion reports a frame of another protocol version.
	ErrVersion = errors.New("unsupported protocol version")
	// ErrMalformed reports a frame that is not a JSON object.
	ErrMalformed = errors.New("malformed frame")
)

// Target names the recipient of a message; exactly one field is set.
type Target struct {
	IdentityID string `json:"identity_id,omitempty"`
	EndpointID string `json:"endpoint_id,omitempty"`
	Topic      string `json:"topic,omitempty"`
	// Username is resolved to an identity by the bridge; KanbanOS itself
	// addresses identities by id.
	Username string `json:"username,omitempty"`
}

// PeerFilter narrows a peers query; empty fields match everything.
type PeerFilter struct {
	IdentityID string `json:"identity_id,omitempty"`
	Username   string `json:"username,omitempty"`
	HostID     string `json:"host_id,omitempty"`
	Capability string `json:"capability,omitempty"`
	Kind       string `json:"kind,omitempty"`
}

// FrameError is the error of a failed response.
type FrameError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Frame is one local protocol message. Which fields are set depends on Op and
// on whether it is a request, a response or a push.
type Frame struct {
	V      int             `json:"v"`
	ID     string          `json:"id,omitempty"`
	Op     string          `json:"op,omitempty"`
	OK     *bool           `json:"ok,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *FrameError     `json:"error,omitempty"`

	// send
	To             *Target         `json:"to,omitempty"`
	Kind           string          `json:"kind,omitempty"`
	ReplyTo        string          `json:"reply_to,omitempty"`
	CorrelationID  string          `json:"correlation_id,omitempty"`
	TaskID         string          `json:"task_id,omitempty"`
	Body           json.RawMessage `json:"body,omitempty"`
	TTLSeconds     int             `json:"ttl_seconds,omitempty"`
	IdempotencyKey string          `json:"idempotency_key,omitempty"`

	// receive, ack
	Cursor      int64  `json:"cursor,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	WaitSeconds int    `json:"wait_seconds,omitempty"`
	EndpointID  string `json:"endpoint_id,omitempty"`
	MessageID   string `json:"message_id,omitempty"`
	DeliveryID  string `json:"delivery_id,omitempty"`

	// peers
	Filter *PeerFilter `json:"filter,omitempty"`

	// listen
	SubscriptionID string `json:"subscription_id,omitempty"`
	Secret         string `json:"secret,omitempty"`

	// deliver (bridge to bridge)
	Ticket  string          `json:"ticket,omitempty"`
	Message json.RawMessage `json:"message,omitempty"`

	// event (bridge to listening client)
	Delivery *EventDelivery `json:"delivery,omitempty"`

	// results
	Path   string `json:"path,omitempty"`
	Queued bool   `json:"queued,omitempty"`
}

// EventDelivery is one event pushed by KanbanOS and handed to a local client.
type EventDelivery struct {
	ID             string          `json:"id"`
	Event          json.RawMessage `json:"event"`
	PayloadOmitted bool            `json:"payload_omitted,omitempty"`
}

// DirectMessage is the envelope of a bridge-to-bridge delivery.
type DirectMessage struct {
	// ID identifies the message end to end. It is also the idempotency key
	// used if the delivery falls back to the server, so the receiver can
	// drop a duplicate whichever path it came by.
	ID             string           `json:"id"`
	Kind           dmsg.MessageKind `json:"kind"`
	Sender         dmsg.Party       `json:"sender"`
	Body           json.RawMessage  `json:"body"`
	ReplyTo        string           `json:"reply_to,omitempty"`
	CorrelationID  string           `json:"correlation_id,omitempty"`
	TaskID         string           `json:"task_id,omitempty"`
	IdempotencyKey string           `json:"idempotency_key,omitempty"`
	CreatedAt      time.Time        `json:"created_at"`
}

// Conn frames local protocol messages over a stream connection. Writes may
// come from several goroutines; reads from one.
type Conn struct {
	nc  net.Conn
	r   *bufio.Reader
	wmu chan struct{} // a one-slot semaphore, so no goroutine holds a mutex while blocked
}

// NewConn wraps a connected socket.
func NewConn(nc net.Conn) *Conn {
	c := &Conn{nc: nc, r: bufio.NewReaderSize(nc, MaxFrame+1), wmu: make(chan struct{}, 1)}
	c.wmu <- struct{}{}
	return c
}

// NetConn returns the underlying connection.
func (c *Conn) NetConn() net.Conn { return c.nc }

// Read returns the next frame, at most limit bytes without the terminator.
func (c *Conn) Read(limit int) (Frame, error) {
	line, err := readLine(c.r, limit)
	if err != nil {
		return Frame{}, err
	}
	var f Frame
	if err := json.Unmarshal(line, &f); err != nil {
		return Frame{}, ErrMalformed
	}
	if f.V != ProtocolVersion {
		return Frame{}, ErrVersion
	}
	return f, nil
}

// Write sends one frame, stamping the protocol version, and restores the
// connection's write deadline afterwards.
func (c *Conn) Write(f Frame, timeout time.Duration) error {
	f.V = ProtocolVersion
	raw, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("encode frame: %w", err)
	}
	if len(raw) > MaxFrame {
		return ErrFrameTooLarge
	}
	<-c.wmu
	defer func() { c.wmu <- struct{}{} }()
	if timeout > 0 {
		if err := c.nc.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
			return err
		}
	}
	_, err = c.nc.Write(append(raw, '\n'))
	return err
}

// Reply writes an answer to req.
func (c *Conn) Reply(req Frame, result any, timeout time.Duration) error {
	f := Frame{ID: req.ID, Op: req.Op, OK: boolPtr(true)}
	if result != nil {
		raw, err := json.Marshal(result)
		if err != nil {
			return err
		}
		f.Result = raw
	}
	return c.Write(f, timeout)
}

// ReplyError writes a failed answer to req.
func (c *Conn) ReplyError(req Frame, code, message string, timeout time.Duration) error {
	return c.Write(Frame{ID: req.ID, Op: req.Op, OK: boolPtr(false),
		Error: &FrameError{Code: code, Message: message}}, timeout)
}

func boolPtr(b bool) *bool { return &b }

// readLine reads one newline-terminated line of at most limit bytes (without
// the terminator).
func readLine(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > limit+1 || (err == nil && len(line)-1 > limit) {
			return nil, ErrFrameTooLarge
		}
		if err == nil {
			return line[:len(line)-1], nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(line) > 0 {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
}

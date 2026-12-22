// Package bridge implements kanbanos-bridge: one local Unix domain socket per
// agent session that carries agent-to-agent messages and KanbanOS event pushes
// to every process of that session.
//
// # Local protocol
//
// The local protocol is newline-delimited JSON, one object per line. Every
// frame carries "v", the protocol version (1). Frames to the bridge are at most
// MaxFrame bytes, frames from it at most MaxReplyFrame, without the terminator.
// A client sends a request with an "op" and its own "id"; the bridge answers
// with the same "id" and either "ok":true and a "result" or "ok":false and an
// "error" {"code":X,"message":M}. Unknown fields are ignored.
//
// Operations of the agent, for processes of the bridge's own user:
//
//	send     to (identity_id, username, endpoint_id or topic), kind, body,
//	         reply_to, correlation_id, task_id, ttl_seconds, idempotency_key
//	receive  cursor, limit, wait_seconds; answered when a message is there, so
//	         other requests on the connection can be answered before it
//	ack      message_id, or delivery_id for a pushed event
//	peers    filter {identity_id, username, host_id, capability, kind}
//	listen   subscription_id, secret: receive the events KanbanOS pushes for
//	         that subscription on this connection
//	ping
//
// A pushed event is a frame without "ok":
//
//	{"v":1,"op":"event","subscription_id":S,
//	 "delivery":{"id":D,"event":{...},"payload_omitted":true}}
//
// # Between bridges
//
// The calling bridge connects to the socket of an endpoint on the same host:
//
//	open       endpoint_id, ticket: answered after KanbanOS verified the ticket
//	deliver    message (DirectMessage): answered when it is queued
//	delivered  sent by the receiver, without answer: message_id was
//	           acknowledged by the agent
//
// The caller keeps every message until "delivered". If the connection ends
// before that, it sends the message through KanbanOS with the idempotency key
// "bridge:<message id>", by which the receiver recognizes a copy.
package bridge

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
	"github.com/kanbanos/platform/internal/shared/udswire"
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
	// MaxReplyFrame is the largest frame a bridge writes. It leaves room for
	// an event of udswire.MaxFrame bytes.
	MaxReplyFrame = udswire.MaxFrame + 8<<10
)

// Local operations.
const (
	OpSend    = "send"
	OpReceive = "receive"
	OpAck     = "ack"
	OpPeers   = "peers"
	OpPing    = "ping"
	OpListen  = "listen"
	// OpOpen, OpDeliver and OpDelivered are spoken between bridges.
	OpOpen      = "open"
	OpDeliver   = "deliver"
	OpDelivered = "delivered"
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

	// CodeExpired asks the calling bridge to open a new connection.
	CodeExpired = "expired"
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

	// open, deliver (bridge to bridge)
	Ticket  string          `json:"ticket,omitempty"`
	Message json.RawMessage `json:"message,omitempty"`

	// event (bridge to listening client)
	Delivery *EventDelivery `json:"delivery,omitempty"`
}

// EventDelivery is one event pushed by KanbanOS and handed to a local client.
type EventDelivery struct {
	ID             string          `json:"id"`
	Event          json.RawMessage `json:"event"`
	PayloadOmitted bool            `json:"payload_omitted,omitempty"`
}

// DirectMessage is a message handed from bridge to bridge. The sender is not
// part of it: it is whoever the ticket of the connection names.
type DirectMessage struct {
	ID            string           `json:"id"`
	Kind          dmsg.MessageKind `json:"kind"`
	Body          json.RawMessage  `json:"body"`
	ReplyTo       string           `json:"reply_to,omitempty"`
	CorrelationID string           `json:"correlation_id,omitempty"`
	TTLSeconds    int              `json:"ttl_seconds,omitempty"`
	CreatedAt     time.Time        `json:"created_at"`
}

// Conn frames local protocol messages over a stream connection. Writes may
// come from several goroutines; reads from one.
type Conn struct {
	nc  net.Conn
	r   *bufio.Reader
	wmu sync.Mutex
}

// NewConn wraps a connected socket.
func NewConn(nc net.Conn) *Conn {
	return &Conn{nc: nc, r: bufio.NewReader(nc)}
}

// NetConn returns the underlying connection.
func (c *Conn) NetConn() net.Conn { return c.nc }

// Read returns the next frame, at most limit bytes without the terminator.
func (c *Conn) Read(limit int) (Frame, error) {
	line, err := readLine(c.r, limit)
	if err != nil {
		return Frame{}, err
	}
	return parseFrame(line)
}

func parseFrame(line []byte) (Frame, error) {
	var f Frame
	if err := json.Unmarshal(line, &f); err != nil {
		return Frame{}, ErrMalformed
	}
	if f.V != ProtocolVersion {
		return Frame{}, ErrVersion
	}
	return f, nil
}

// Write sends one frame, stamping the protocol version.
func (c *Conn) Write(f Frame, timeout time.Duration) error {
	f.V = ProtocolVersion
	raw, err := encodeJSON(f)
	if err != nil {
		return fmt.Errorf("encode frame: %w", err)
	}
	if len(raw) > MaxReplyFrame {
		return ErrFrameTooLarge
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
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
		raw, err := encodeJSON(result)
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

// encodeJSON encodes without escaping <, > and &. Escaping would make a body
// up to six times longer than the size its sender was allowed.
func encodeJSON(v any) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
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

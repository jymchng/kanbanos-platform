// Package udswire is the wire protocol KanbanOS speaks to a listener on a Unix
// domain socket: newline-delimited JSON frames and a mutual handshake.
//
// # Framing
//
// Every frame is one JSON object on one line, terminated by "\n" and at most
// MaxFrame bytes long without the terminator. "v" is the protocol version (1)
// and "type" the message type. Receivers ignore unknown fields and close the
// connection on an unknown version or an unparsable or oversized frame.
//
// # Handshake
//
// KanbanOS connects (the initiator); the agent listens. "channel" names what
// the connection is for, "subject" which registration it belongs to. For the
// channel "events" the subject is the subscription id.
//
//	KanbanOS -> agent  {"v":1,"type":"hello","channel":C,"subject":S,"nonce":N1}
//	agent -> KanbanOS  {"v":1,"type":"challenge","nonce":N2,"proof":P1}
//	KanbanOS -> agent  {"v":1,"type":"proof","proof":P2}
//
// N1 and N2 are 32 fresh random bytes in lower-case hex. The proofs are
// lower-case hex HMAC-SHA256 keyed with the ASCII bytes of the shared secret:
//
//	P1 = HMAC(secret, "kanbanos-uds/1\nlistener\n"  + C + "\n" + S + "\n" + N1 + "\n" + N2)
//	P2 = HMAC(secret, "kanbanos-uds/1\ninitiator\n" + C + "\n" + S + "\n" + N1 + "\n" + N2)
//
// The agent proves itself first, so nothing beyond C and S reaches a process
// that does not hold the secret. The agent must verify P2 before it trusts any
// later frame. The nonces make a recorded exchange worthless and the role label
// stops a proof from being reflected.
//
// # After the handshake
//
//	event  {"id":D,"event":{...}}  a delivery; "payload_omitted":true when its payload did not fit
//	ack    {"id":D}                the agent has processed delivery D
//	ping   {}                      either side; answered with pong
//	pong   {}
//	error  {"code":X,"message":M}  the sender is about to close the connection
package udswire

import (
	"bufio"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	// Version is the protocol version carried by every frame.
	Version = 1
	// MaxFrame is the largest frame either side may send.
	MaxFrame = 1 << 20
	// MaxControlFrame bounds handshake, ack, ping, pong and error frames.
	MaxControlFrame = 4096

	// ChannelEvents carries the deliveries of one event subscription.
	ChannelEvents = "events"
)

// Message types.
const (
	TypeHello     = "hello"
	TypeChallenge = "challenge"
	TypeProof     = "proof"
	TypeEvent     = "event"
	TypeAck       = "ack"
	TypePing      = "ping"
	TypePong      = "pong"
	TypeError     = "error"
)

// Error codes.
const (
	CodeUnauthorized = "unauthorized" // the handshake failed
	CodeStopped      = "stopped"      // the registration no longer allows sending
)

const (
	macPrefix    = "kanbanos-uds/1\n"
	secretPrefix = "kanbanos-uds-secret/1\n"
	nonceBytes   = 32
	maxNameBytes = 128
)

var (
	// ErrFrameTooLarge reports a frame above the limit. A frame that is too
	// large to write is not written at all.
	ErrFrameTooLarge = errors.New("frame exceeds the size limit")
	// ErrMalformed reports a frame that is not a valid protocol message.
	ErrMalformed = errors.New("malformed frame")
	// ErrVersion reports a frame of another protocol version.
	ErrVersion = errors.New("unsupported protocol version")
	// ErrHandshake reports a peer that did not prove knowledge of the secret.
	ErrHandshake = errors.New("handshake failed")
)

// Frame is one protocol message. Which fields are set depends on Type.
type Frame struct {
	V              int             `json:"v"`
	Type           string          `json:"type"`
	Channel        string          `json:"channel,omitempty"`
	Subject        string          `json:"subject,omitempty"`
	Nonce          string          `json:"nonce,omitempty"`
	Proof          string          `json:"proof,omitempty"`
	ID             string          `json:"id,omitempty"`
	Event          json.RawMessage `json:"event,omitempty"`
	PayloadOmitted bool            `json:"payload_omitted,omitempty"`
	Code           string          `json:"code,omitempty"`
	Message        string          `json:"message,omitempty"`
}

// Conn frames messages over a stream connection. Writes may come from several
// goroutines; reads must come from one at a time. Deadlines are set on the
// underlying connection.
type Conn struct {
	nc  net.Conn
	r   *bufio.Reader
	wmu sync.Mutex
}

// NewConn wraps a connected socket.
func NewConn(nc net.Conn) *Conn {
	return &Conn{nc: nc, r: bufio.NewReaderSize(nc, MaxControlFrame)}
}

// Write sends one frame, stamping the protocol version. After any error but
// ErrFrameTooLarge the stream may hold a partial frame and must be closed.
func (c *Conn) Write(f Frame, timeout time.Duration) error {
	f.V = Version
	raw, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("encode frame: %w", err)
	}
	if len(raw) > MaxFrame {
		return ErrFrameTooLarge
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if err := c.nc.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	_, err = c.nc.Write(append(raw, '\n'))
	return err
}

// Read returns the next frame of at most limit bytes.
func (c *Conn) Read(limit int) (Frame, error) {
	var line []byte
	for {
		chunk, err := c.r.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > limit+1 || (err == nil && len(line)-1 > limit) {
			return Frame{}, ErrFrameTooLarge
		}
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(line) > 0 {
			return Frame{}, io.ErrUnexpectedEOF
		}
		return Frame{}, err
	}
	var f Frame
	if err := json.Unmarshal(line, &f); err != nil {
		return Frame{}, ErrMalformed
	}
	if f.V != Version {
		return Frame{}, ErrVersion
	}
	return f, nil
}

// Initiate runs the KanbanOS side of the handshake. The error wraps
// ErrHandshake when the listener answered but did not prove itself.
func Initiate(c *Conn, channel, subject, secret string, timeout time.Duration) error {
	if secret == "" || !validName(channel) || !validName(subject) {
		return fmt.Errorf("%w: invalid parameters", ErrHandshake)
	}
	if err := c.nc.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	mine, err := newNonce()
	if err != nil {
		return err
	}
	if err := c.Write(Frame{Type: TypeHello, Channel: channel, Subject: subject, Nonce: mine}, timeout); err != nil {
		return err
	}
	f, err := c.Read(MaxControlFrame)
	if err != nil {
		return err
	}
	if f.Type != TypeChallenge || !validNonce(f.Nonce) ||
		!verify(f.Proof, secret, "listener", channel, subject, mine, f.Nonce) {
		_ = c.Write(Frame{Type: TypeError, Code: CodeUnauthorized}, timeout)
		return ErrHandshake
	}
	return c.Write(Frame{Type: TypeProof, Proof: proof(secret, "initiator", channel, subject, mine, f.Nonce)}, timeout)
}

// Accept runs the listener side. secretFor returns the secret of a
// registration, or "" when it is unknown. On success the peer is KanbanOS and
// the returned channel and subject are authenticated.
func Accept(c *Conn, secretFor func(channel, subject string) string, timeout time.Duration) (channel, subject string, err error) {
	if err := c.nc.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return "", "", err
	}
	hello, err := c.Read(MaxControlFrame)
	if err != nil {
		return "", "", err
	}
	refuse := func() (string, string, error) {
		_ = c.Write(Frame{Type: TypeError, Code: CodeUnauthorized}, timeout)
		return "", "", ErrHandshake
	}
	if hello.Type != TypeHello || !validName(hello.Channel) || !validName(hello.Subject) || !validNonce(hello.Nonce) {
		return refuse()
	}
	secret := secretFor(hello.Channel, hello.Subject)
	if secret == "" {
		return refuse()
	}
	mine, err := newNonce()
	if err != nil {
		return "", "", err
	}
	if err := c.Write(Frame{Type: TypeChallenge, Nonce: mine,
		Proof: proof(secret, "listener", hello.Channel, hello.Subject, hello.Nonce, mine)}, timeout); err != nil {
		return "", "", err
	}
	f, err := c.Read(MaxControlFrame)
	if err != nil {
		return "", "", err
	}
	if f.Type != TypeProof || !verify(f.Proof, secret, "initiator", hello.Channel, hello.Subject, hello.Nonce, mine) {
		return refuse()
	}
	return hello.Channel, hello.Subject, c.nc.SetReadDeadline(time.Time{})
}

// DeriveSecret computes the shared secret of one registration from the
// platform's master secret, so it never has to be stored. A new generation
// gives an unrelated secret.
func DeriveSecret(master, channel, subject string, generation int64) string {
	mac := hmac.New(sha256.New, []byte(master))
	fmt.Fprintf(mac, "%s%s\n%s\n%d", secretPrefix, channel, subject, generation)
	return "kus_" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func proof(secret, role, channel, subject, initiatorNonce, listenerNonce string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(macPrefix + strings.Join([]string{role, channel, subject, initiatorNonce, listenerNonce}, "\n")))
	return hex.EncodeToString(mac.Sum(nil))
}

func verify(got, secret, role, channel, subject, initiatorNonce, listenerNonce string) bool {
	return hmac.Equal([]byte(got), []byte(proof(secret, role, channel, subject, initiatorNonce, listenerNonce)))
}

func newNonce() (string, error) {
	b := make([]byte, nonceBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("nonce: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func validNonce(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == nonceBytes
}

// validName keeps separators out of the authenticated text.
func validName(s string) bool {
	if s == "" || len(s) > maxNameBytes {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r > '~' {
			return false
		}
	}
	return true
}

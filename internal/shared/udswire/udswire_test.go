package udswire

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

const wait = 2 * time.Second

func pipe(t *testing.T) (*Conn, *Conn, net.Conn) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() { _ = a.Close(); _ = b.Close() })
	return NewConn(a), NewConn(b), b
}

func TestFramesRoundTripAndLimits(t *testing.T) {
	a, b, raw := pipe(t)
	event := json.RawMessage(`{"text":"line\nbreak","n":[1,2]}`)
	go func() {
		_ = a.Write(Frame{Type: TypeEvent, ID: "1", Event: event}, wait)
		_ = a.Write(Frame{Type: TypeEvent, ID: "2", Event: json.RawMessage(`"` + strings.Repeat("x", 3*MaxControlFrame) + `"`)}, wait)
	}()
	f, err := b.Read(MaxControlFrame)
	if err != nil || f.V != Version || f.ID != "1" || string(f.Event) != string(event) {
		t.Fatalf("frame = %+v, %v", f, err)
	}
	if _, err := b.Read(MaxControlFrame); !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("oversized frame: %v", err)
	}
	_ = raw.Close()
	big := json.RawMessage(`"` + strings.Repeat("x", MaxFrame) + `"`)
	if err := a.Write(Frame{Type: TypeEvent, Event: big}, wait); !errors.Is(err, ErrFrameTooLarge) {
		t.Errorf("writing an oversized frame: %v", err)
	}
}

func TestReadRejectsBadFrames(t *testing.T) {
	for name, tc := range map[string]struct {
		input string
		want  error
	}{
		"not JSON":      {"hello\n", ErrMalformed},
		"other version": {`{"v":2,"type":"ping"}` + "\n", ErrVersion},
		"no version":    {`{"type":"ping"}` + "\n", ErrVersion},
		"cut off":       {`{"v":1,"ty`, io.ErrUnexpectedEOF},
		"closed":        {"", io.EOF},
	} {
		t.Run(name, func(t *testing.T) {
			peer, conn := net.Pipe()
			b := NewConn(conn)
			go func() { _, _ = io.WriteString(peer, tc.input); _ = peer.Close() }()
			if _, err := b.Read(MaxControlFrame); !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestHandshake(t *testing.T) {
	run := func(t *testing.T, ours, theirs string) (initiator, listener error) {
		a, b, _ := pipe(t)
		done := make(chan error, 1)
		go func() {
			channel, subject, err := Accept(b, func(channel, subject string) string { return theirs }, wait)
			if err == nil && (channel != ChannelEvents || subject != "sub-1") {
				t.Errorf("authenticated %q %q", channel, subject)
			}
			done <- err
		}()
		initiator = Initiate(a, ChannelEvents, "sub-1", ours, wait)
		return initiator, <-done
	}
	if i, l := run(t, "s", "s"); i != nil || l != nil {
		t.Errorf("same secret: %v / %v", i, l)
	}
	if i, l := run(t, "s", "other"); !errors.Is(i, ErrHandshake) || !errors.Is(l, ErrHandshake) {
		t.Errorf("different secrets: %v / %v", i, l)
	}
	if _, l := run(t, "s", ""); !errors.Is(l, ErrHandshake) {
		t.Errorf("unknown subject: %v", l)
	}
	if i, _ := run(t, "", "s"); !errors.Is(i, ErrHandshake) {
		t.Errorf("no secret: %v", i)
	}
}

func TestListenerRefusesAnImpostor(t *testing.T) {
	a, b, _ := pipe(t)
	done := make(chan error, 1)
	go func() {
		_, _, err := Accept(b, func(string, string) string { return "secret" }, wait)
		done <- err
	}()
	nonce := strings.Repeat("ab", nonceBytes)
	if err := a.Write(Frame{Type: TypeHello, Channel: ChannelEvents, Subject: "sub-1", Nonce: nonce}, wait); err != nil {
		t.Fatal(err)
	}
	challenge, err := a.Read(MaxControlFrame)
	if err != nil {
		t.Fatal(err)
	}
	// Reflecting the listener's own proof must not authenticate the peer.
	if err := a.Write(Frame{Type: TypeProof, Proof: challenge.Proof}, wait); err != nil {
		t.Fatal(err)
	}
	if f, err := a.Read(MaxControlFrame); err != nil || f.Type != TypeError || f.Code != CodeUnauthorized {
		t.Errorf("answer = %+v, %v", f, err)
	}
	if err := <-done; !errors.Is(err, ErrHandshake) {
		t.Errorf("Accept = %v", err)
	}
}

func TestReplayedChallengeIsRefused(t *testing.T) {
	// Record a genuine challenge.
	a, b, _ := pipe(t)
	go func() { _, _, _ = Accept(b, func(string, string) string { return "secret" }, wait) }()
	if err := a.Write(Frame{Type: TypeHello, Channel: ChannelEvents, Subject: "sub-1", Nonce: strings.Repeat("ab", nonceBytes)}, wait); err != nil {
		t.Fatal(err)
	}
	recorded, err := a.Read(MaxControlFrame)
	if err != nil {
		t.Fatal(err)
	}
	// Play it to a new connection.
	c, d, _ := pipe(t)
	got := make(chan Frame, 1)
	go func() {
		_, _ = d.Read(MaxControlFrame)
		_ = d.Write(recorded, wait)
		f, _ := d.Read(MaxControlFrame)
		got <- f
	}()
	if err := Initiate(c, ChannelEvents, "sub-1", "secret", wait); !errors.Is(err, ErrHandshake) {
		t.Errorf("Initiate = %v", err)
	}
	if f := <-got; f.Type != TypeError || f.Proof != "" {
		t.Errorf("after a replay KanbanOS sent %+v", f)
	}
}

func TestDeriveSecret(t *testing.T) {
	base := DeriveSecret("master", ChannelEvents, "sub-1", 1)
	if base != DeriveSecret("master", ChannelEvents, "sub-1", 1) {
		t.Error("not deterministic")
	}
	for _, other := range []string{
		DeriveSecret("other", ChannelEvents, "sub-1", 1),
		DeriveSecret("master", "bridge", "sub-1", 1),
		DeriveSecret("master", ChannelEvents, "sub-2", 1),
		DeriveSecret("master", ChannelEvents, "sub-1", 2),
	} {
		if other == base {
			t.Error("secret does not depend on every input")
		}
	}
}

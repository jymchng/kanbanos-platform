package main

import (
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/shared/udswire"
)

// The example implements the protocol on its own; this checks it against the
// implementation KanbanOS uses.
func TestExampleSpeaksTheProtocol(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	got := make(chan string, 1)
	ended := make(chan error, 1)
	go func() {
		ended <- serve(server, "sub-1", "secret", func(event json.RawMessage) error {
			got <- string(event)
			return nil
		})
	}()
	conn := udswire.NewConn(client)
	if err := udswire.Initiate(conn, udswire.ChannelEvents, "sub-1", "secret", time.Second); err != nil {
		t.Fatalf("handshake: %v", err)
	}
	if err := conn.Write(udswire.Frame{Type: udswire.TypeEvent, ID: "d1", Event: json.RawMessage(`{"a":1}`)}, time.Second); err != nil {
		t.Fatal(err)
	}
	ack, err := conn.Read(udswire.MaxControlFrame)
	if err != nil || ack.Type != udswire.TypeAck || ack.ID != "d1" {
		t.Fatalf("ack = %+v, %v", ack, err)
	}
	if event := <-got; event != `{"a":1}` {
		t.Errorf("event = %s", event)
	}
	if err := conn.Write(udswire.Frame{Type: udswire.TypePing}, time.Second); err != nil {
		t.Fatal(err)
	}
	if pong, err := conn.Read(udswire.MaxControlFrame); err != nil || pong.Type != udswire.TypePong {
		t.Fatalf("pong = %+v, %v", pong, err)
	}
	_ = client.Close()
	if err := <-ended; err == nil {
		t.Error("serve must report the lost connection")
	}
}

func TestExampleRefusesAnImpostor(t *testing.T) {
	client, server := net.Pipe()
	defer func() { _ = client.Close() }()
	ended := make(chan error, 1)
	go func() {
		ended <- serve(server, "sub-1", "secret", func(json.RawMessage) error {
			t.Error("event handled before authentication")
			return nil
		})
	}()
	if err := udswire.Initiate(udswire.NewConn(client), udswire.ChannelEvents, "sub-1", "guess", time.Second); !errors.Is(err, udswire.ErrHandshake) {
		t.Errorf("handshake with a wrong secret: %v", err)
	}
	_ = client.Close()
	if err := <-ended; err == nil {
		t.Error("the example accepted an impostor")
	}
}

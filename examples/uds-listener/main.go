// Command uds-listener is an example agent that receives KanbanOS events on a
// Unix domain socket. It uses only the standard library and does not import
// KanbanOS code, so it can be copied or ported as is.
//
//	KANBANOS_TOKEN=<agent JWT> go run ./examples/uds-listener \
//	    -socket /run/kanbanos-agents/my-agent.sock -events 'task.*'
//
// It listens first, then registers the socket through the REST API (which
// returns the handshake secret once) and only then accepts connections. Pass
// -subscription to reuse a subscription after a restart: events that were not
// acknowledged before are sent again.
package main

import (
	"bufio"
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const (
	maxFrame         = 1 << 20
	handshakeTimeout = 5 * time.Second
	// KanbanOS pings every 15 seconds; longer silence means it is gone.
	idleTimeout = 45 * time.Second
)

// frame is one line of the protocol; see internal/shared/udswire.
type frame struct {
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
}

func main() {
	socket := flag.String("socket", "", "absolute path of the socket, below one of the server's AGENT_EVENT_SOCKET_DIRS")
	subscription := flag.String("subscription", "", "existing subscription to use; empty creates one")
	events := flag.String("events", "", "comma-separated event types for a new subscription; empty means all")
	api := flag.String("api", "http://localhost:8080/api/v1", "KanbanOS API base URL")
	flag.Parse()
	token := os.Getenv("KANBANOS_TOKEN")
	if *socket == "" || token == "" {
		log.Fatal("-socket and KANBANOS_TOKEN are required")
	}

	ln, err := listen(*socket)
	if err != nil {
		log.Fatal(err)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() { <-stop; _ = ln.Close() }()

	id, secret, err := register(*api, token, *subscription, *socket, *events)
	if err != nil {
		_ = ln.Close()
		log.Fatal(err)
	}
	log.Printf("listening on %s for subscription %s", *socket, id)
	for {
		conn, err := ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			return
		}
		if err != nil {
			log.Fatal(err)
		}
		go func() {
			err := serve(conn, id, secret, func(event json.RawMessage) error {
				// Process the event here. Delivery is at least once, so skip
				// an event_id that was already handled.
				_, err := fmt.Printf("%s\n", event)
				return err
			})
			log.Printf("connection ended: %v", err)
		}()
	}
}

// listen creates a socket only this user can connect to.
func listen(path string) (net.Listener, error) {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSocket != 0 {
		if err := os.Remove(path); err != nil { // left over from an earlier run
			return nil, err
		}
	}
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	return net.Listen("unix", path)
}

// register points a subscription at the socket and returns the secret.
func register(api, token, subscription, socket, events string) (id, secret string, err error) {
	body := map[string]any{"delivery": map[string]string{"type": "uds", "path": socket}}
	method, url := http.MethodPatch, api+"/agent/subscriptions/"+subscription
	if subscription == "" {
		method, url = http.MethodPost, api+"/agent/subscriptions"
		body["name"] = "uds-listener"
		if events != "" {
			body["event_types"] = strings.Split(events, ",")
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequest(method, url, bytes.NewReader(raw))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return "", "", err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err = io.ReadAll(io.LimitReader(res.Body, maxFrame))
	if err != nil {
		return "", "", err
	}
	if res.StatusCode >= 300 {
		return "", "", fmt.Errorf("registration failed: %s: %s", res.Status, raw)
	}
	var out struct {
		Data struct {
			ID       string `json:"id"`
			Delivery struct {
				Secret string `json:"secret"`
			} `json:"delivery"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return "", "", err
	}
	return out.Data.ID, out.Data.Delivery.Secret, nil
}

// serve authenticates one connection and acknowledges each event after handle
// has returned without an error.
func serve(conn net.Conn, subscription, secret string, handle func(event json.RawMessage) error) error {
	defer func() { _ = conn.Close() }()
	in := bufio.NewScanner(conn)
	in.Buffer(nil, maxFrame+1)
	read := func(timeout time.Duration) (f frame, err error) {
		if err = conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
			return f, err
		}
		if !in.Scan() {
			if in.Err() != nil {
				return f, in.Err()
			}
			return f, io.EOF
		}
		if err = json.Unmarshal(in.Bytes(), &f); err == nil && f.V != 1 {
			err = fmt.Errorf("unsupported protocol version %d", f.V)
		}
		return f, err
	}
	write := func(f frame) error {
		f.V = 1
		raw, err := json.Marshal(f)
		if err != nil {
			return err
		}
		if err := conn.SetWriteDeadline(time.Now().Add(handshakeTimeout)); err != nil {
			return err
		}
		_, err = conn.Write(append(raw, '\n'))
		return err
	}

	hello, err := read(handshakeTimeout)
	if err != nil {
		return err
	}
	if hello.Type != "hello" || hello.Channel != "events" || hello.Subject != subscription || len(hello.Nonce) != 64 {
		_ = write(frame{Type: "error", Code: "unauthorized"})
		return errors.New("unexpected hello")
	}
	random := make([]byte, 32)
	if _, err := rand.Read(random); err != nil {
		return err
	}
	nonce := hex.EncodeToString(random)
	proof := func(role string) string {
		mac := hmac.New(sha256.New, []byte(secret))
		fmt.Fprintf(mac, "kanbanos-uds/1\n%s\nevents\n%s\n%s\n%s", role, subscription, hello.Nonce, nonce)
		return hex.EncodeToString(mac.Sum(nil))
	}
	if err := write(frame{Type: "challenge", Nonce: nonce, Proof: proof("listener")}); err != nil {
		return err
	}
	answer, err := read(handshakeTimeout)
	if err != nil {
		return err
	}
	if answer.Type != "proof" || !hmac.Equal([]byte(answer.Proof), []byte(proof("initiator"))) {
		_ = write(frame{Type: "error", Code: "unauthorized"})
		return errors.New("the peer is not KanbanOS")
	}

	for {
		f, err := read(idleTimeout)
		if err != nil {
			return err
		}
		switch f.Type {
		case "event":
			// With payload_omitted the event was too large for a frame; its
			// payload is available from GET /agent/events.
			if err := handle(f.Event); err != nil {
				return err
			}
			err = write(frame{Type: "ack", ID: f.ID})
		case "ping":
			err = write(frame{Type: "pong"})
		case "error":
			return fmt.Errorf("closed by KanbanOS: %s", f.Code)
		}
		if err != nil {
			return err
		}
	}
}

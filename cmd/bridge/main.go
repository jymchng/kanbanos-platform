// Command kanbanos-bridge is one local Unix domain socket per agent session,
// carrying agent-to-agent messages and KanbanOS event pushes.
//
//	kanbanos-bridge serve    run the bridge for this session
//	kanbanos-bridge send     send a message through it
//	kanbanos-bridge recv     read messages from it
//	kanbanos-bridge peers    list reachable agent endpoints
//
// Credentials for serve come from KANBANOS_TOKEN or --token-file, never from
// an argument, and are never logged. See docs/operations/agent-bridge.md.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/kanbanos/platform/internal/bridge"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "send":
		err = send(os.Args[2:])
	case "recv":
		err = recv(os.Args[2:])
	case "peers":
		err = peers(os.Args[2:])
	case "-h", "--help", "help":
		usage()
		return
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "kanbanos-bridge:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `usage: kanbanos-bridge <command> [flags]

commands:
  serve   run the bridge for this session (needs a KanbanOS token)
  send    send a message through the local bridge
  recv    read messages from the local bridge
  peers   list reachable agent endpoints

run "kanbanos-bridge <command> -h" for the flags of one command
`)
}

// serve runs until interrupted.
func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	api := fs.String("api", envOr("KANBANOS_API_URL", "http://localhost:8080/api/v1"), "KanbanOS API base URL")
	tokenFile := fs.String("token-file", envOr("KANBANOS_TOKEN_FILE", ""), "file holding the bearer token (or set KANBANOS_TOKEN)")
	socket := fs.String("socket", "", "socket path (default $XDG_RUNTIME_DIR/kanbanos/<username>-<session>.sock)")
	session := fs.String("session", envOr("KANBANOS_SESSION", "default"), "session label of this bridge")
	hostID := fs.String("host-id", envOr("KANBANOS_HOST_ID", ""), "host id shared by bridges on this machine (default: host name)")
	username := fs.String("username", "", "identity name for the default socket path (default: read from KanbanOS)")
	lease := fs.Duration("lease", bridge.DefaultLease, "endpoint lease")
	queueLimit := fs.Int("queue-limit", bridge.DefaultQueueLimit, "most messages held for local clients")
	var allowUIDs uintList
	var capabilities stringList
	fs.Var(&allowUIDs, "allow-uid", "also accept connections from this user id (repeatable)")
	fs.Var(&capabilities, "capability", "capability to publish with the endpoint (repeatable)")
	verbose := fs.Bool("verbose", false, "log debug messages")
	if err := fs.Parse(args); err != nil {
		return err
	}

	token, err := loadToken(*tokenFile)
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	server := bridge.NewServer(bridge.Config{
		Client: bridge.NewClient(*api, token), Logger: logger,
		Username: *username, HostID: *hostID, Session: *session, SocketPath: *socket,
		AllowUIDs: allowUIDs, Capabilities: capabilities, Lease: *lease, QueueLimit: *queueLimit,
	})
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return server.Run(ctx)
}

// send posts one message through the bridge.
func send(args []string) error {
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	socket := fs.String("socket", envOr("KANBANOS_BRIDGE_SOCKET", ""), "bridge socket (or KANBANOS_BRIDGE_SOCKET)")
	session := fs.String("session", envOr("KANBANOS_SESSION", "default"), "session of the bridge, for the default socket path")
	username := fs.String("username", "", "identity of the bridge, for the default socket path")
	identity := fs.String("identity", "", "recipient identity id")
	toUsername := fs.String("to-username", "", "recipient identity name")
	endpoint := fs.String("endpoint", "", "recipient endpoint id")
	topic := fs.String("topic", "", "recipient topic")
	kind := fs.String("kind", "request", "request, reply or event")
	body := fs.String("body", "", "message body as JSON (default: read stdin)")
	bodyFile := fs.String("body-file", "", "file holding the message body")
	replyTo := fs.String("reply-to", "", "message id this replies to")
	correlation := fs.String("correlation-id", "", "correlation id")
	taskID := fs.String("task-id", "", "related task id")
	ttl := fs.Int("ttl", 0, "time to live in seconds")
	idempotency := fs.String("idempotency-key", "", "sender key that makes a retry a duplicate")
	if err := fs.Parse(args); err != nil {
		return err
	}
	raw, err := readBody(*body, *bodyFile)
	if err != nil {
		return err
	}
	frame := bridge.Frame{
		Op: bridge.OpSend, Kind: *kind, Body: raw, ReplyTo: *replyTo,
		CorrelationID: *correlation, TaskID: *taskID, TTLSeconds: *ttl, IdempotencyKey: *idempotency,
		To: &bridge.Target{IdentityID: *identity, Username: *toUsername, EndpointID: *endpoint, Topic: *topic},
	}
	out, err := request(*socket, *username, *session, frame)
	if err != nil {
		return err
	}
	return printRaw(out)
}

// recv reads messages from the bridge.
func recv(args []string) error {
	fs := flag.NewFlagSet("recv", flag.ContinueOnError)
	socket := fs.String("socket", envOr("KANBANOS_BRIDGE_SOCKET", ""), "bridge socket (or KANBANOS_BRIDGE_SOCKET)")
	session := fs.String("session", envOr("KANBANOS_SESSION", "default"), "session of the bridge, for the default socket path")
	username := fs.String("username", "", "identity of the bridge, for the default socket path")
	cursor := fs.Int64("cursor", 0, "skip messages up to this sequence number")
	limit := fs.Int("limit", 50, "most messages to read")
	wait := fs.Int("wait-seconds", 0, "wait for a message when there is none")
	endpoint := fs.String("endpoint-id", "", "leave out messages addressed to other endpoints")
	ack := fs.Bool("ack", false, "acknowledge every message after printing it")
	if err := fs.Parse(args); err != nil {
		return err
	}
	frame := bridge.Frame{Op: bridge.OpReceive, Cursor: *cursor, Limit: *limit, WaitSeconds: *wait, EndpointID: *endpoint}
	out, err := request(*socket, *username, *session, frame)
	if err != nil {
		return err
	}
	var page struct {
		Messages []struct {
			Message struct {
				ID string `json:"id"`
			} `json:"message"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(out, &page); err != nil {
		return err
	}
	if err := printRaw(out); err != nil {
		return err
	}
	if *ack {
		for _, entry := range page.Messages {
			if entry.Message.ID == "" {
				continue
			}
			if _, err := request(*socket, *username, *session, bridge.Frame{Op: bridge.OpAck, MessageID: entry.Message.ID}); err != nil {
				return err
			}
		}
	}
	return nil
}

// peers lists live endpoints.
func peers(args []string) error {
	fs := flag.NewFlagSet("peers", flag.ContinueOnError)
	socket := fs.String("socket", envOr("KANBANOS_BRIDGE_SOCKET", ""), "bridge socket (or KANBANOS_BRIDGE_SOCKET)")
	session := fs.String("session", envOr("KANBANOS_SESSION", "default"), "session of the bridge, for the default socket path")
	username := fs.String("username", "", "identity of the bridge, for the default socket path")
	filter := &bridge.PeerFilter{}
	fs.StringVar(&filter.IdentityID, "identity", "", "only this identity id")
	fs.StringVar(&filter.Username, "to-username", "", "only this identity name")
	fs.StringVar(&filter.HostID, "host-id", "", "only this host id")
	fs.StringVar(&filter.Capability, "capability", "", "only endpoints with this capability")
	fs.StringVar(&filter.Kind, "kind", "", "only uds or relay")
	if err := fs.Parse(args); err != nil {
		return err
	}
	out, err := request(*socket, *username, *session, bridge.Frame{Op: bridge.OpPeers, Filter: filter})
	if err != nil {
		return err
	}
	return printRaw(out)
}

// request connects to the bridge, sends one request and returns its result.
func request(socket, username, session string, frame bridge.Frame) (json.RawMessage, error) {
	path, err := resolveSocket(socket, username, session)
	if err != nil {
		return nil, err
	}
	nc, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		return nil, fmt.Errorf("connect to the bridge at %s: %w", path, err)
	}
	defer func() { _ = nc.Close() }()
	c := bridge.NewConn(nc)
	frame.ID = "1"
	if err := c.Write(frame, 10*time.Second); err != nil {
		return nil, err
	}
	_ = nc.SetReadDeadline(time.Now().Add(time.Duration(max(frame.WaitSeconds, 0)+35) * time.Second))
	for {
		answer, err := c.Read(bridge.MaxFrame)
		if err != nil {
			return nil, err
		}
		if answer.Op == bridge.OpEvent {
			continue // an event push, not the answer
		}
		if answer.ID != frame.ID {
			continue
		}
		if answer.OK == nil || !*answer.OK {
			if answer.Error != nil {
				return nil, fmt.Errorf("%s: %s", answer.Error.Code, answer.Error.Message)
			}
			return nil, errors.New("the bridge refused the request")
		}
		return answer.Result, nil
	}
}

// resolveSocket finds the bridge socket: the flag, then
// KANBANOS_BRIDGE_SOCKET, then the default path.
func resolveSocket(flagValue, username, session string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	if env := os.Getenv("KANBANOS_BRIDGE_SOCKET"); env != "" {
		return env, nil
	}
	if username == "" {
		return "", errors.New("no bridge socket: pass --socket, set KANBANOS_BRIDGE_SOCKET, or pass --username for the default path")
	}
	return bridge.DefaultSocketPath(username, session)
}

// loadToken reads the credential from a file or the environment.
func loadToken(file string) (string, error) {
	if file != "" {
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", fmt.Errorf("read the token file: %w", err)
		}
		token := strings.TrimSpace(string(raw))
		if token == "" {
			return "", errors.New("the token file is empty")
		}
		return token, nil
	}
	if token := strings.TrimSpace(os.Getenv("KANBANOS_TOKEN")); token != "" {
		return token, nil
	}
	return "", errors.New("a credential is required: set KANBANOS_TOKEN or pass --token-file")
}

// readBody takes the body from the flag, the file or stdin.
func readBody(inline, file string) (json.RawMessage, error) {
	switch {
	case inline != "":
		return json.RawMessage(inline), nil
	case file != "":
		raw, err := os.ReadFile(file)
		if err != nil {
			return nil, fmt.Errorf("read the body file: %w", err)
		}
		return json.RawMessage(raw), nil
	default:
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, bridge.MaxBodyBytes+1))
		if err != nil {
			return nil, err
		}
		if len(raw) == 0 {
			return nil, errors.New("a body is required: pass --body, --body-file or write it to stdin")
		}
		return json.RawMessage(raw), nil
	}
}

// printRaw writes one JSON value, indented, to stdout.
func printRaw(raw json.RawMessage) error {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(value)
}

// uintList collects a repeatable numeric flag.
type uintList []uint32

func (u *uintList) String() string { return fmt.Sprint(*u) }

func (u *uintList) Set(value string) error {
	var n uint32
	if _, err := fmt.Sscanf(value, "%d", &n); err != nil {
		return fmt.Errorf("%q is not a user id", value)
	}
	*u = append(*u, n)
	return nil
}

// stringList collects a repeatable string flag.
type stringList []string

func (l *stringList) String() string { return fmt.Sprint(*l) }

func (l *stringList) Set(value string) error {
	*l = append(*l, value)
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

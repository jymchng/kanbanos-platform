package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
)

// captureSink records notifications written by a session.
type captureSink struct {
	mu  sync.Mutex
	got []Notification
}

func (c *captureSink) Send(n Notification) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.got = append(c.got, n)
	return nil
}

func (c *captureSink) Available() bool { return true }

func (c *captureSink) list() []Notification {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]Notification, len(c.got))
	copy(out, c.got)
	return out
}

func identityCtx() context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "u1", TenantID: "t1", Type: appctx.ActorHuman,
	})
}

func TestNotifierCoalescesAndBounds(t *testing.T) {
	var sent []Notification
	n := newNotifier(4, func(msg Notification) error {
		sent = append(sent, msg)
		return nil
	})
	n.Enqueue(NewNotification(MethodToolsListChanged, nil))
	n.Enqueue(NewNotification(MethodToolsListChanged, nil)) // coalesced
	n.Enqueue(NewNotification(MethodProgress, map[string]any{"progress": 1.0}))
	n.Enqueue(NewNotification(MethodResourcesListChanged, nil))
	if got := n.Pending(); got != 3 {
		t.Fatalf("pending = %d, want 3 (one list change coalesced)", got)
	}
	if err := n.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	if len(sent) != 3 || sent[0].Method != MethodToolsListChanged || sent[1].Method != MethodProgress || sent[2].Method != MethodResourcesListChanged {
		t.Fatalf("unexpected order after flush: %+v", sent)
	}
	// Flushing resets the coalescing set: a later change is deliverable.
	n.Enqueue(NewNotification(MethodToolsListChanged, nil))
	_ = n.Flush()
	if len(sent) != 4 {
		t.Fatalf("sent = %d, want 4", len(sent))
	}

	// Bounded queue: progress messages overflow instead of growing forever.
	for i := 0; i < 9; i++ {
		n.Enqueue(NewNotification(MethodProgress, map[string]any{"progress": i}))
	}
	if got := n.Pending(); got != 4 {
		t.Fatalf("pending = %d, want the 4-entry bound", got)
	}
	if n.Dropped() == 0 {
		t.Fatal("overflow must be counted")
	}
}

func TestInitializeNegotiatesCapabilities(t *testing.T) {
	sink := &captureSink{}
	srv := NewServer(Deps{Secret: "test"})
	sess := srv.newSession(sink)
	ctx := withSession(identityCtx(), sess)

	resp := srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{"roots":{"listChanged":true},"sampling":{}}}}`))
	if resp == nil || resp.Error != nil {
		t.Fatalf("initialize failed: %+v", resp)
	}
	result, _ := resp.Result.(map[string]any)
	caps, _ := result["capabilities"].(map[string]any)
	tools, _ := caps["tools"].(map[string]any)
	if tools["listChanged"] != true {
		t.Errorf("tools.listChanged = %v, want true", tools["listChanged"])
	}
	resources, _ := caps["resources"].(map[string]any)
	if resources["listChanged"] != true {
		t.Errorf("resources.listChanged = %v, want true", resources["listChanged"])
	}
	if _, ok := caps["logging"]; !ok {
		t.Errorf("logging capability missing: %v", caps)
	}
	if sess.caps.RootsListChanged != true || !sess.caps.Sampling {
		t.Errorf("client capabilities not parsed: %+v", sess.caps)
	}

	// List-changed notifications only reach an initialized client.
	srv.NotifyToolsListChanged()
	if len(sink.list()) != 0 {
		t.Fatalf("notifications before initialized: %+v", sink.list())
	}
	srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	srv.NotifyToolsListChanged()
	srv.NotifyResourcesListChanged()
	srv.NotifyPromptsListChanged()
	got := sink.list()
	if len(got) != 3 {
		t.Fatalf("notifications = %+v, want tools+resources+prompts", got)
	}
}

func TestProgressNotificationsForToolCall(t *testing.T) {
	sink := &captureSink{}
	srv := NewServer(Deps{Secret: "test", Tools: []Tool{{
		Name:        "slow",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(ctx context.Context, _ json.RawMessage) (any, error) {
			if HasProgress(ctx) {
				ReportProgress(ctx, 0.5, 2, "halfway")
			}
			return map[string]any{"ok": true}, nil
		},
	}}})
	sess := srv.newSession(sink)
	ctx := withSession(identityCtx(), sess)
	srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"slow","arguments":{},"_meta":{"progressToken":"tok-1"}}}`))

	progress := make([]map[string]any, 0)
	for _, n := range sink.list() {
		if n.Method == MethodProgress {
			progress = append(progress, n.Params)
		}
	}
	if len(progress) != 3 {
		t.Fatalf("progress notifications = %d (%+v), want start/halfway/completed", len(progress), progress)
	}
	for i, want := range []float64{0, 0.5, 1} {
		if progress[i]["progressToken"] != "tok-1" {
			t.Errorf("progress[%d] token = %v, want tok-1", i, progress[i]["progressToken"])
		}
		if progress[i]["progress"] != want {
			t.Errorf("progress[%d] = %v, want %v", i, progress[i]["progress"], want)
		}
	}

	// Without a token no progress notifications are emitted.
	sink.got = nil
	srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"slow","arguments":{}}}`))
	for _, n := range sink.list() {
		if n.Method == MethodProgress {
			t.Fatalf("progress without token: %+v", n)
		}
	}
}

func TestLoggingHonorsLevel(t *testing.T) {
	sink := &captureSink{}
	srv := NewServer(Deps{Secret: "test"})
	sess := srv.newSession(sink)
	ctx := withSession(identityCtx(), sess)

	srv.Log(ctx, "info", "before")
	resp := srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":4,"method":"logging/setLevel","params":{"level":"warning"}}`))
	if resp == nil || resp.Error != nil {
		t.Fatalf("logging/setLevel failed: %+v", resp)
	}
	srv.Log(ctx, "info", "filtered")
	srv.Log(ctx, "error", "kept")

	var messages []Notification
	for _, n := range sink.list() {
		if n.Method == MethodMessage {
			messages = append(messages, n)
		}
	}
	if len(messages) != 2 {
		t.Fatalf("logging messages = %+v, want info(before) + error(kept)", messages)
	}
	if messages[1].Params["level"] != "error" {
		t.Errorf("level = %v, want error", messages[1].Params["level"])
	}

	// Invalid level is rejected.
	resp = srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":5,"method":"logging/setLevel","params":{"level":"verbose"}}`))
	if resp == nil || resp.Error == nil || resp.Error.Code != codeInvalidParams {
		t.Fatalf("invalid level should fail with -32602: %+v", resp)
	}
}

func TestServeStdioIOEmitsNotifications(t *testing.T) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	srv := NewServer(Deps{Secret: "test", Tools: []Tool{{
		Name:        "echo",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(ctx context.Context, args json.RawMessage) (any, error) {
			ReportProgress(ctx, 1, 1, "done")
			return map[string]any{"echo": string(args)}, nil
		},
	}}})
	go func() { _ = srv.ServeStdioIO(identityCtx(), inR, outW) }()

	messages := make(chan map[string]any, 16)
	go func() {
		dec := json.NewDecoder(outR)
		for {
			var m map[string]any
			if err := dec.Decode(&m); err != nil {
				close(messages)
				return
			}
			messages <- m
		}
	}()
	next := func() map[string]any {
		t.Helper()
		select {
		case m, ok := <-messages:
			if !ok {
				t.Fatal("stdio stream closed")
			}
			return m
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for a stdio message")
		}
		return nil
	}

	fmt.Fprintln(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`)
	if m := next(); m["id"] != float64(1) {
		t.Fatalf("initialize response = %v", m)
	}
	fmt.Fprintln(inW, `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	fmt.Fprintln(inW, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo","arguments":{"k":1},"_meta":{"progressToken":7}}}`)
	// start + the tool's own report + completion, all before the response.
	for i := 0; i < 3; i++ {
		if m := next(); m["method"] != MethodProgress {
			t.Fatalf("message %d = %v, want progress", i, m)
		}
	}
	if m := next(); m["id"] != float64(2) {
		t.Fatalf("final message = %v, want the tool response", m)
	}
}

func TestStreamableHTTPSSEDeliversNotifications(t *testing.T) {
	const secret = "http-test-secret"
	srv := NewServer(Deps{Secret: secret, Tools: []Tool{{
		Name:        "work",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(ctx context.Context, _ json.RawMessage) (any, error) {
			ReportProgress(ctx, 0.5, 2, "halfway")
			return map[string]any{"ok": true}, nil
		},
	}}})
	ts := httptest.NewServer(srv.StreamableHTTPHandler())
	defer ts.Close()

	token, err := authx.IssueToken([]byte(secret), map[string]any{
		authx.ClaimSub: "u1", authx.ClaimTenant: "t1", authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	auth := "Bearer " + token

	post := func(body, sessionID string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, ts.URL, strings.NewReader(body))
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		req.Header.Set("Authorization", auth)
		req.Header.Set("Content-Type", "application/json")
		if sessionID != "" {
			req.Header.Set("Mcp-Session-Id", sessionID)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("post: %v", err)
		}
		return resp
	}

	initResp := post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`, "")
	initResp.Body.Close()
	sessionID := initResp.Header.Get("Mcp-Session-Id")
	if sessionID == "" {
		t.Fatal("initialize must return Mcp-Session-Id")
	}
	readyResp := post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`, sessionID)
	readyResp.Body.Close()
	if readyResp.StatusCode != http.StatusAccepted {
		t.Fatalf("initialized notification status = %d, want 202", readyResp.StatusCode)
	}

	// Open the SSE stream for the session.
	req, _ := http.NewRequest(http.MethodGet, ts.URL, nil)
	req.Header.Set("Authorization", auth)
	req.Header.Set("Mcp-Session-Id", sessionID)
	req.Header.Set("Accept", "text/event-stream")
	sseResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open SSE: %v", err)
	}
	defer sseResp.Body.Close()
	if sseResp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status = %d", sseResp.StatusCode)
	}
	events := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "data: ") {
				events <- strings.TrimPrefix(line, "data: ")
			}
		}
		close(events)
	}()
	nextEvent := func() map[string]any {
		t.Helper()
		select {
		case data, ok := <-events:
			if !ok {
				t.Fatal("SSE stream closed")
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(data), &m); err != nil {
				t.Fatalf("SSE data is not JSON: %q", data)
			}
			return m
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for an SSE event")
		}
		return nil
	}

	// A tool call with a progress token must push progress over SSE:
	// start, the tool's own report, completion.
	callResp := post(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"work","arguments":{},"_meta":{"progressToken":"p1"}}}`, sessionID)
	callResp.Body.Close()
	for i := 0; i < 3; i++ {
		if m := nextEvent(); m["method"] != MethodProgress {
			t.Fatalf("SSE event %d = %v, want progress", i, m)
		}
	}

	// List-changed notifications are broadcast to the connected session.
	srv.NotifyToolsListChanged()
	if m := nextEvent(); m["method"] != MethodToolsListChanged {
		t.Fatalf("next SSE event = %v, want tools list_changed", m)
	}
}

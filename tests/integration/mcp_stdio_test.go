// Package integration contains end-to-end tests that talk to real
// infrastructure. They are opt-in: set KANBANOS_INTEGRATION=1 and provide a
// migrated/seeded PostgreSQL instance (see tests/README.md).
package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/shared/authx"
)

const (
	goToolchainDir = "/home/z/tools/go/bin"
	authSecret     = "dev-secret-change-me"
)

// deployedDatabaseURL is the long-lived database the dev stack uses. Tests
// must never write to it: they create cards, tenants and boards.
const deployedDatabaseURL = "postgres://kanbanos:kanbanos@127.0.0.1:5432/kanbanos?sslmode=disable"

// databaseURL returns the explicit database the integration suite may use.
// It refuses the deployed database (by name) unless the caller deliberately
// overrides the guard, and it never silently falls back to it.
func databaseURL(tb testing.TB) string {
	tb.Helper()
	raw := os.Getenv("DATABASE_URL")
	allowDeployed := os.Getenv("KANBANOS_ALLOW_DEPLOYED_DB") == "1"
	if raw == "" {
		if allowDeployed {
			return deployedDatabaseURL
		}
		tb.Fatalf("DATABASE_URL is required for integration tests; point it at a throwaway database "+
			"(the default %q is the deployed database). Set KANBANOS_ALLOW_DEPLOYED_DB=1 only when that database is disposable.",
			deployedDatabaseURL)
	}
	if !allowDeployed && databaseName(raw) == "kanbanos" {
		tb.Fatalf("refusing DATABASE_URL %q: it points at the deployed %q database; use a throwaway database "+
			"or set KANBANOS_ALLOW_DEPLOYED_DB=1 when it is disposable", raw, "kanbanos")
	}
	return raw
}

// databaseName extracts the database path from a PostgreSQL URL.
func databaseName(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(parsed.Path, "/")
}

// Seed identities (migrations/000002_seed_demo.up.sql):
//
//	tenant acme  a0000000-0000-4000-8000-000000000001
//	agent atlas  a2000000-0000-4000-8000-000000000001
//	credential   c1000000-0000-4000-8000-000000000011
const (
	seedTenantID = "a0000000-0000-4000-8000-000000000001"
	seedAgentID  = "a2000000-0000-4000-8000-000000000001"
	seedCredID   = "c1000000-0000-4000-8000-000000000011"
)

type rpcLine struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// TestMCPStdioEndToEnd boots the real cmd/mcp-stdio binary against a live
// Postgres, drives it over stdin/stdout with initialize -> tools/list ->
// tools/call get_my_identity, and asserts the MCP contract.
func TestMCPStdioEndToEnd(t *testing.T) {
	if os.Getenv("KANBANOS_INTEGRATION") != "1" {
		t.Skip("set KANBANOS_INTEGRATION=1 (plus a migrated+seeded Postgres) to run this test")
	}

	// Repository root relative to this test file (tests/integration/).
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err != nil {
		t.Fatalf("repo root %s does not contain go.mod: %v", repoRoot, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// Build the binary into a temp dir with the pinned toolchain on PATH.
	tmp := t.TempDir()
	binPath := filepath.Join(tmp, "mcp-stdio")
	buildCmd := exec.CommandContext(ctx, "go", "build", "-o", binPath, "./cmd/mcp-stdio")
	buildCmd.Dir = repoRoot
	buildCmd.Env = withGoPath(os.Environ())
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/mcp-stdio failed: %v\n%s", err, out)
	}

	// Mint an agent token for the seeded atlas agent identity.
	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub:    seedAgentID,
		authx.ClaimTenant: seedTenantID,
		authx.ClaimType:   "agent",
		authx.ClaimCred:   seedCredID,
	}, time.Hour)
	if err != nil {
		t.Fatalf("mint token: %v", err)
	}

	cmd := exec.CommandContext(ctx, binPath)
	cmd.Dir = repoRoot
	cmd.Env = append(withGoPath(os.Environ()),
		"DATABASE_URL="+databaseURL(t),
		"AUTH_SECRET="+authSecret,
		"KANBANOS_TOKEN="+token,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	pipeReader, pipeWriter := io.Pipe()
	cmd.Stdout = pipeWriter
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start mcp-stdio: %v\nstderr: %s", err, stderr.String())
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	reader := bufio.NewReaderSize(pipeReader, 1<<20)
	readReply := func(wantID int) *rpcReply {
		t.Helper()
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				t.Fatalf("reading JSON-RPC reply for id %d: %v\nstderr: %s", wantID, err, stderr.String())
			}
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue // skip blank separator lines
			}
			var reply rpcReply
			if err := json.Unmarshal([]byte(trimmed), &reply); err != nil {
				t.Fatalf("server emitted a non-JSON line: %q (stderr: %s)", trimmed, stderr.String())
			}
			if reply.Error != nil {
				t.Fatalf("request %d returned JSON-RPC error: %d %s", wantID, reply.Error.Code, reply.Error.Message)
			}
			if reply.ID == wantID {
				return &reply
			}
			// Notifications or unexpected ids are skipped; keep scanning.
		}
	}

	writeLine := func(line rpcLine) {
		t.Helper()
		raw, err := json.Marshal(line)
		if err != nil {
			t.Fatalf("marshal rpc line: %v", err)
		}
		if _, err := io.WriteString(stdin, string(raw)+"\n"); err != nil {
			t.Fatalf("write rpc line: %v\nstderr: %s", err, stderr.String())
		}
	}

	writeLine(rpcLine{JSONRPC: "2.0", ID: 1, Method: "initialize", Params: json.RawMessage(`{}`)})
	writeLine(rpcLine{JSONRPC: "2.0", ID: 2, Method: "tools/list"})
	writeLine(rpcLine{JSONRPC: "2.0", ID: 3, Method: "tools/call",
		Params: json.RawMessage(`{"name":"get_my_identity","arguments":{}}`)})

	assertInitialize(t, readReply(1).Result)
	assertToolsList(t, readReply(2).Result, 30)
	assertIdentityTool(t, readReply(3).Result)

	// Close stdin so the server sees EOF and shuts down cleanly.
	if err := stdin.Close(); err != nil {
		t.Fatalf("close stdin: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("mcp-stdio exited with error: %v\nstderr: %s", err, stderr.String())
		}
	case <-ctx.Done():
		t.Fatalf("timeout waiting for mcp-stdio to exit\nstderr: %s", stderr.String())
	}
}

// withGoPath prepends the pinned Go toolchain directory to PATH so the build
// works regardless of the ambient environment.
func withGoPath(env []string) []string {
	out := make([]string, 0, len(env)+1)
	found := false
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			found = true
			out = append(out, "PATH="+goToolchainDir+string(os.PathListSeparator)+strings.TrimPrefix(kv, "PATH="))
			continue
		}
		out = append(out, kv)
	}
	if !found {
		out = append(out, "PATH="+goToolchainDir)
	}
	return out
}

func assertInitialize(t *testing.T, result json.RawMessage) {
	t.Helper()
	var res struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		SessionID    string                     `json:"sessionId"`
		Capabilities map[string]json.RawMessage `json:"capabilities"`
	}
	if err := json.Unmarshal(result, &res); err != nil {
		t.Fatalf("unmarshal initialize result: %v\nraw: %s", err, result)
	}
	if res.ProtocolVersion != "2024-11-05" {
		t.Errorf("protocolVersion = %q, want 2024-11-05", res.ProtocolVersion)
	}
	if res.ServerInfo.Name != "kanbanos" {
		t.Errorf("serverInfo.name = %q, want kanbanos", res.ServerInfo.Name)
	}
	if res.SessionID == "" {
		t.Errorf("sessionId must be assigned on initialize")
	}
	if _, ok := res.Capabilities["tools"]; !ok {
		t.Errorf("initialize capabilities must advertise tools")
	}
}

func assertToolsList(t *testing.T, result json.RawMessage, minCount int) {
	t.Helper()
	var res struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(result, &res); err != nil {
		t.Fatalf("unmarshal tools/list result: %v\nraw: %s", err, result)
	}
	if len(res.Tools) < minCount {
		t.Fatalf("expected at least %d tools, got %d", minCount, len(res.Tools))
	}
	names := map[string]bool{}
	for _, tool := range res.Tools {
		if tool.Name == "" {
			t.Fatalf("tool without a name in the list")
		}
		if len(tool.InputSchema) == 0 {
			t.Errorf("tool %q must declare an input schema", tool.Name)
		}
		names[tool.Name] = true
	}
	for _, required := range []string{"get_my_identity", "get_my_memberships", "list_my_tasks"} {
		if !names[required] {
			t.Errorf("expected tool %q in tools/list", required)
		}
	}
}

func assertIdentityTool(t *testing.T, result json.RawMessage) {
	t.Helper()
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent map[string]any `json:"structuredContent"`
		IsError           bool           `json:"isError"`
	}
	if err := json.Unmarshal(result, &res); err != nil {
		t.Fatalf("unmarshal tools/call result: %v\nraw: %s", err, result)
	}
	if res.IsError {
		t.Fatalf("get_my_identity returned an error result: %+v", res)
	}
	if len(res.Content) == 0 || res.Content[0].Type != "text" {
		t.Fatalf("tool result must include text content, got %+v", res.Content)
	}
	if res.StructuredContent == nil {
		t.Fatalf("structuredContent missing from tool result")
	}
	if got, _ := res.StructuredContent["type"].(string); got != "agent" {
		t.Errorf("identity type = %q, want \"agent\" (seeded atlas agent)", got)
	}
	if got, _ := res.StructuredContent["id"].(string); got != seedAgentID {
		t.Errorf("identity id = %q, want %q", got, seedAgentID)
	}
	if got, _ := res.StructuredContent["username"].(string); got != "atlas" {
		t.Errorf("identity username = %q, want atlas", got)
	}
	// The text content must be the JSON encoding of the structured result.
	var textMap map[string]any
	if err := json.Unmarshal([]byte(res.Content[0].Text), &textMap); err != nil {
		t.Errorf("text content is not JSON: %v (%s)", err, res.Content[0].Text)
	}
	if _, ok := textMap["type"]; !ok {
		t.Errorf("text content should mirror the identity payload: %s", res.Content[0].Text)
	}
}

// Seeded tenant-admin identity (alice) and her workspace/board. Cancellation
// needs the archive permission, which agent_worker does not hold, so this
// flow runs as the admin.
const (
	seedAdminID     = "a1000000-0000-4000-8000-000000000001"
	seedWorkspaceID = "b0000000-0000-4000-8000-000000000001"
	seedBoardID     = "e0000000-0000-4000-8000-000000000001"
)

// mcpSession drives one running mcp-stdio process over stdin/stdout.
type mcpSession struct {
	stdin  io.WriteCloser
	reader *bufio.Reader
	stderr *strings.Builder
	nextID int
}

// startMCPStdio builds and boots cmd/mcp-stdio with the given bearer token.
func startMCPStdio(t *testing.T, token string) *mcpSession {
	t.Helper()
	repoRoot, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	binPath := filepath.Join(t.TempDir(), "mcp-stdio")
	buildCmd := exec.CommandContext(ctx, "go", "build", "-o", binPath, "./cmd/mcp-stdio")
	buildCmd.Dir = repoRoot
	buildCmd.Env = withGoPath(os.Environ())
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./cmd/mcp-stdio failed: %v\n%s", err, out)
	}

	cmd := exec.Command(binPath)
	cmd.Dir = repoRoot
	cmd.Env = append(withGoPath(os.Environ()),
		"DATABASE_URL="+databaseURL(t),
		"AUTH_SECRET="+authSecret,
		"KANBANOS_TOKEN="+token,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	pipeReader, pipeWriter := io.Pipe()
	cmd.Stdout = pipeWriter
	stderr := &strings.Builder{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start mcp-stdio: %v\nstderr: %s", err, stderr.String())
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	return &mcpSession{stdin: stdin, reader: bufio.NewReaderSize(pipeReader, 1<<20), stderr: stderr}
}

// request sends one JSON-RPC request and returns the matching reply.
func (s *mcpSession) request(t *testing.T, method string, params any) rpcReply {
	t.Helper()
	s.nextID++
	id := s.nextID
	line := rpcLine{JSONRPC: "2.0", ID: id, Method: method}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			t.Fatalf("marshal params: %v", err)
		}
		line.Params = raw
	}
	raw, err := json.Marshal(line)
	if err != nil {
		t.Fatalf("marshal rpc line: %v", err)
	}
	if _, err := io.WriteString(s.stdin, string(raw)+"\n"); err != nil {
		t.Fatalf("write rpc line: %v\nstderr: %s", err, s.stderr.String())
	}
	for {
		text, err := s.reader.ReadString('\n')
		if err != nil {
			t.Fatalf("reading reply for id %d: %v\nstderr: %s", id, err, s.stderr.String())
		}
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		var reply rpcReply
		if err := json.Unmarshal([]byte(text), &reply); err != nil {
			t.Fatalf("non-JSON line from server: %q (stderr: %s)", text, s.stderr.String())
		}
		if reply.ID == id {
			return reply
		}
	}
}

// call sends one JSON-RPC request and returns its result, failing on a
// JSON-RPC error.
func (s *mcpSession) call(t *testing.T, method string, params any) json.RawMessage {
	t.Helper()
	reply := s.request(t, method, params)
	if reply.Error != nil {
		t.Fatalf("%s returned JSON-RPC error: %d %s", method, reply.Error.Code, reply.Error.Message)
	}
	return reply.Result
}

// callError sends a request expected to fail and returns the error message.
func (s *mcpSession) callError(t *testing.T, method string, params any) string {
	t.Helper()
	reply := s.request(t, method, params)
	if reply.Error == nil {
		t.Fatalf("%s unexpectedly succeeded: %s", method, reply.Result)
	}
	return reply.Error.Message
}

// toolResult is the decoded tools/call payload.
type toolResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	StructuredContent map[string]any `json:"structuredContent"`
	IsError           bool           `json:"isError"`
}

// callTool invokes one MCP tool and asserts it did not return an error result.
func (s *mcpSession) callTool(t *testing.T, name string, arguments map[string]any) toolResult {
	t.Helper()
	raw := s.call(t, "tools/call", map[string]any{"name": name, "arguments": arguments})
	var res toolResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("unmarshal %s result: %v\nraw: %s", name, err, raw)
	}
	if res.IsError {
		t.Fatalf("%s returned an error result: %s", name, res.Content[0].Text)
	}
	if res.StructuredContent == nil {
		t.Fatalf("%s returned no structuredContent: %s", name, raw)
	}
	return res
}

// TestMCPStdioCancelAndReopen proves the agent-facing cancellation tools work
// end to end on the real service path: create -> cancel (reason recorded) ->
// reopen (note required, metadata cleared).
func TestMCPStdioCancelAndReopen(t *testing.T) {
	if os.Getenv("KANBANOS_INTEGRATION") != "1" {
		t.Skip("set KANBANOS_INTEGRATION=1 (plus a migrated+seeded Postgres) to run this test")
	}
	// The same database the MCP process writes to, so the fixture rows can be
	// removed even when an assertion fails halfway through.
	ctx, store := requireDatabase(t)
	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub:    seedAdminID,
		authx.ClaimTenant: seedTenantID,
		authx.ClaimType:   "human",
	}, time.Hour)
	if err != nil {
		t.Fatalf("mint token: %v", err)
	}
	s := startMCPStdio(t, token)
	s.call(t, "initialize", map[string]any{})

	created := s.callTool(t, "create_task", map[string]any{
		"workspace_id": seedWorkspaceID,
		"board_id":     seedBoardID,
		"type_key":     "task",
		"title":        "MCP cancel/reopen integration card",
	})
	taskID, _ := created.StructuredContent["id"].(string)
	if taskID == "" {
		t.Fatalf("create_task returned no task id: %+v", created.StructuredContent)
	}
	cleanupTask(t, ctx, store, taskID)

	cancelled := s.callTool(t, "cancel_task", map[string]any{"task_id": taskID, "reason": "covered by the mcp test"})
	if got, _ := cancelled.StructuredContent["cancel_reason"].(string); got != "covered by the mcp test" {
		t.Errorf("cancel_reason = %q, want the trimmed reason", got)
	}
	if cancelled.StructuredContent["cancelled_at"] == nil {
		t.Errorf("cancel_task must set cancelled_at: %+v", cancelled.StructuredContent)
	}
	if cancelled.StructuredContent["cancelled_by"] != seedAdminID {
		t.Errorf("cancelled_by = %v, want the caller", cancelled.StructuredContent["cancelled_by"])
	}

	if res := s.callTool(t, "reopen_task", map[string]any{"task_id": taskID, "note": "needed again"}); res.StructuredContent["cancelled_at"] != nil {
		t.Errorf("reopen_task must clear cancelled_at: %+v", res.StructuredContent)
	} else if got, _ := res.StructuredContent["cancel_reason"].(string); got != "" {
		t.Errorf("reopen_task must clear cancel_reason, got %q", got)
	}

	// The note is mandatory: an empty note is rejected by the shared tool
	// argument validation instead of silently reopening.
	if msg := s.callError(t, "tools/call", map[string]any{"name": "reopen_task", "arguments": map[string]any{"task_id": taskID, "note": ""}}); !strings.Contains(msg, "note") {
		t.Errorf("empty note error = %q, want it to mention the note", msg)
	}
}

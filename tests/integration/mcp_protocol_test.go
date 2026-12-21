package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	mcpserver "github.com/kanbanos/platform/internal/transport/mcp"
)

// rpcEnvelope mirrors the JSON-RPC reply for assertion purposes. The mcp
// package's rpcResponse type is unexported, so responses are verified through
// a JSON round-trip into this local shape.
type rpcEnvelope struct {
	ID     json.RawMessage `json:"id"`
	Result map[string]any  `json:"result,omitempty"`
	Error  *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// TestMCPProtocol drives the mcp.Server JSON-RPC dispatcher directly, without
// a database: authentication is injected via the context, tools/resources are
// minimal fakes.
func TestMCPProtocol(t *testing.T) {
	ctx := context.Background()

	echoTool := mcpserver.Tool{
		Name:        "echo",
		Description: "test double that echoes its arguments",
		InputSchema: map[string]any{"type": "object"},
		Handler: func(_ context.Context, args json.RawMessage) (any, error) {
			return map[string]any{"echo": string(args)}, nil
		},
	}
	srv := mcpserver.NewServer(mcpserver.Deps{
		Secret:    "test",
		Tools:     []mcpserver.Tool{echoTool},
		Resources: []mcpserver.Resource{{URI: "platform://test/one", Name: "One", MimeType: "application/json"}},
	})

	call := func(t *testing.T, ctx context.Context, id, method, params string) *rpcEnvelope {
		t.Helper()
		req := rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(id), Method: method}
		if params != "" {
			req.Params = json.RawMessage(params)
		}
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		resp := srv.HandleJSONRPC(ctx, raw)
		if resp == nil {
			t.Fatalf("%s returned no response", method)
		}
		if resp.JSONRPC != "2.0" {
			t.Errorf("%s response jsonrpc = %q, want 2.0", method, resp.JSONRPC)
		}
		wire, err := json.Marshal(resp)
		if err != nil {
			t.Fatalf("marshal response: %v", err)
		}
		var envelope rpcEnvelope
		if err := json.Unmarshal(wire, &envelope); err != nil {
			t.Fatalf("response is not valid JSON-RPC: %v\n%s", err, wire)
		}
		if string(envelope.ID) != id {
			t.Errorf("%s response id = %s, want %s", method, envelope.ID, id)
		}
		return &envelope
	}

	// initialize
	res := call(t, ctx, `"1"`, "initialize", `{}`)
	if res.Error != nil {
		t.Fatalf("initialize returned an error: %+v", res.Error)
	}
	if got, _ := res.Result["protocolVersion"].(string); got != "2024-11-05" {
		t.Errorf("initialize protocolVersion = %v, want 2024-11-05", res.Result["protocolVersion"])
	}
	serverInfo, _ := res.Result["serverInfo"].(map[string]any)
	if serverInfo == nil || serverInfo["name"] != "kanbanos" {
		t.Errorf("initialize serverInfo = %v, want name kanbanos", res.Result["serverInfo"])
	}
	if sid, _ := res.Result["sessionId"].(string); sid == "" {
		t.Errorf("initialize must allocate a sessionId")
	}
	if _, ok := res.Result["capabilities"]; !ok {
		t.Errorf("initialize must advertise capabilities")
	}

	// notifications/initialized: a notification produces no response at all.
	if resp := srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)); resp != nil {
		t.Errorf("notification must not produce a response, got %+v", resp)
	}

	// ping -> {}
	res = call(t, ctx, `"2"`, "ping", ``)
	if res.Error != nil {
		t.Fatalf("ping returned an error: %+v", res.Error)
	}
	if len(res.Result) != 0 {
		t.Errorf("ping result should be an empty object, got %v", res.Result)
	}

	// tools/list with only the test tool
	res = call(t, ctx, `"3"`, "tools/list", ``)
	tools, _ := res.Result["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools/list should contain the one registered tool, got %v", res.Result["tools"])
	}
	first, _ := tools[0].(map[string]any)
	if first["name"] != "echo" {
		t.Errorf("tools/list[0].name = %v, want echo", first["name"])
	}

	// tools/list on an empty tool set returns an empty list, not null.
	emptySrv := mcpserver.NewServer(mcpserver.Deps{Secret: "test"})
	resp := emptySrv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":9,"method":"tools/list"}`))
	if resp == nil || resp.Error != nil {
		t.Fatalf("tools/list on empty server errored: %+v", resp)
	}
	var emptyEnvelope struct {
		Result struct {
			Tools []map[string]any `json:"tools"`
		} `json:"result"`
	}
	wire, _ := json.Marshal(resp)
	if err := json.Unmarshal(wire, &emptyEnvelope); err != nil {
		t.Fatalf("unmarshal empty tools/list: %v", err)
	}
	if emptyEnvelope.Result.Tools == nil || len(emptyEnvelope.Result.Tools) != 0 {
		t.Errorf("empty tool set must serialize as [], got %s", wire)
	}

	// resources/templates/list returns the built-in templates.
	res = call(t, ctx, `"4"`, "resources/templates/list", ``)
	templates, _ := res.Result["resourceTemplates"].([]any)
	if len(templates) == 0 {
		t.Errorf("resourceTemplates/list returned no templates: %v", res.Result)
	}
	foundTaskTemplate := false
	for _, tpl := range templates {
		if m, ok := tpl.(map[string]any); ok && m["uriTemplate"] == "platform://tasks/{task_id}" {
			foundTaskTemplate = true
		}
	}
	if !foundTaskTemplate {
		t.Errorf("expected platform://tasks/{task_id} template, got %v", templates)
	}

	// resources/list returns what was configured.
	res = call(t, ctx, `"5"`, "resources/list", ``)
	resources, _ := res.Result["resources"].([]any)
	if len(resources) != 1 {
		t.Fatalf("resources/list should return the one registered resource, got %v", res.Result["resources"])
	}

	// prompts/list on an empty prompt set.
	res = call(t, ctx, `"6"`, "prompts/list", ``)
	prompts, _ := res.Result["prompts"].([]any)
	if len(prompts) != 0 {
		t.Errorf("prompts/list should be empty for this server, got %v", res.Result["prompts"])
	}

	// prompts/get with an unknown prompt -> invalid params (-32602).
	res = call(t, ctx, `"7"`, "prompts/get", `{"name":"no_such_prompt"}`)
	if res.Error == nil || res.Error.Code != -32602 {
		t.Errorf("prompts/get unknown should fail with -32602, got %+v", res.Error)
	}

	// Unknown method -> -32601.
	res = call(t, ctx, `"8"`, "methods/that/does/not/exist", ``)
	if res.Error == nil || res.Error.Code != -32601 {
		t.Errorf("unknown method should fail with -32601, got %+v", res.Error)
	}

	// Non-2.0 jsonrpc version -> invalid request (-32600).
	if resp := srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"1.0","id":10,"method":"ping"}`)); resp == nil || resp.Error == nil || resp.Error.Code != -32600 {
		t.Errorf("jsonrpc 1.0 request should yield -32600, got %+v", resp)
	}

	// tools/call for an unknown tool -> -32602.
	res = call(t, ctx, `"11"`, "tools/call", `{"name":"ghost","arguments":{}}`)
	if res.Error == nil || res.Error.Code != -32602 {
		t.Errorf("unknown tool should fail with -32602, got %+v", res.Error)
	}

	// tools/call without an authenticated identity -> authentication error.
	res = call(t, ctx, `"12"`, "tools/call", `{"name":"echo","arguments":{}}`)
	if res.Error == nil || res.Error.Code != -32603 {
		t.Errorf("tools/call without identity should fail with -32603, got %+v", res.Error)
	}
	if res.Error != nil && res.Error.Message != "authentication required" {
		t.Errorf("authentication error message = %q, want \"authentication required\"", res.Error.Message)
	}

	// resources/read without identity also fails closed.
	res = call(t, ctx, `"13"`, "resources/read", `{"uri":"platform://test/one"}`)
	if res.Error == nil || res.Error.Code != -32603 {
		t.Errorf("resources/read without identity should fail with -32603, got %+v", res.Error)
	}

	// tools/call with an authenticated identity executes the handler and
	// returns both text and structured content.
	authCtx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "u1", TenantID: "t1", Type: appctx.ActorHuman,
	})
	res = call(t, authCtx, `"14"`, "tools/call", `{"name":"echo","arguments":{"k":1}}`)
	if res.Error != nil {
		t.Fatalf("authenticated tools/call returned an error: %+v", res.Error)
	}
	content, _ := res.Result["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("tools/call must return content, got %v", res.Result)
	}
	if isError, _ := res.Result["isError"].(bool); isError {
		t.Errorf("successful tool call must not be flagged as an error")
	}
	structured, _ := res.Result["structuredContent"].(map[string]any)
	if structured == nil {
		t.Fatalf("structuredContent should be present, got %v", res.Result["structuredContent"])
	}
	if echo, _ := structured["echo"].(string); echo != `{"k":1}` {
		t.Errorf("structuredContent should echo the arguments verbatim, got %q", echo)
	}

	// AuthContext authenticates a minted bearer token into an identity ctx.
	token, err := authx.IssueToken([]byte("secret-2"), map[string]any{
		authx.ClaimSub:    seedAgentID,
		authx.ClaimTenant: seedTenantID,
		authx.ClaimType:   "agent",
		authx.ClaimCred:   seedCredID,
	}, time.Hour)
	if err != nil {
		t.Fatalf("mint token: %v", err)
	}
	authSrv := mcpserver.NewServer(mcpserver.Deps{Secret: "secret-2"})
	idCtx, err := authSrv.AuthContext(context.Background(), "Bearer "+token)
	if err != nil {
		t.Fatalf("AuthContext failed: %v", err)
	}
	idn, ok := appctx.IdentityFrom(idCtx)
	if !ok || idn.ID != seedAgentID || idn.TenantID != seedTenantID {
		t.Errorf("AuthContext identity = %+v ok=%v, want atlas agent identity", idn, ok)
	}
	if idn.Type != appctx.ActorAgent {
		t.Errorf("identity type = %q, want agent", idn.Type)
	}

	// AuthContext rejects garbage and wrong secrets.
	if _, err := authSrv.AuthContext(context.Background(), "not-a-bearer"); err == nil {
		t.Errorf("AuthContext must reject a header without the Bearer prefix")
	}
	otherSrv := mcpserver.NewServer(mcpserver.Deps{Secret: "another-secret"})
	if _, err := otherSrv.AuthContext(context.Background(), "Bearer "+token); err == nil {
		t.Errorf("AuthContext must reject a token signed with another secret")
	}
}

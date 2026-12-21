// Package mcp implements the Model Context Protocol server (PRD 19) as a
// transport adapter over the same application services used by REST
// (anti-pattern 34.7). It supports JSON-RPC 2.0 with stdio and Streamable
// HTTP transports, typed tool schemas, resources, prompts, authentication,
// and auditing.
package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/observability"
)

// JSON-RPC 2.0 wire types.

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// JSON-RPC error codes.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeInternalError  = -32603
)

// Protocol constants.
const (
	protocolVersion = "2024-11-05"
	serverName      = "kanbanos"
	serverVersion   = "1.0.0"
)

// Deps carries the authenticated-service surface for tools.
type Deps struct {
	Logger     *slog.Logger
	Secret     string
	Identities IdentityChecker
	Tools      []Tool
	Resources  []Resource
	Prompts    []Prompt
	Recorder   ToolRecorder
	ToolsDeps  ToolDeps
	// Metrics and Tracer are optional; nil disables instrumentation.
	Metrics *observability.Metrics
	Tracer  *observability.Tracer
}

// IdentityChecker verifies credentials (revocation support).
type IdentityChecker interface {
	CheckCredentialActive(ctx context.Context, credentialID string) error
}

// Server dispatches MCP JSON-RPC requests.
type Server struct {
	deps     Deps
	tools    map[string]Tool
	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	tenantID  string
	identity  string
	createdAt time.Time
}

// NewServer constructs the MCP server.
func NewServer(deps Deps) *Server {
	s := &Server{deps: deps, tools: map[string]Tool{}, sessions: map[string]*session{}}
	for _, t := range deps.Tools {
		s.tools[t.Name] = t
	}
	return s
}

// HandleJSONRPC processes one request and returns a response envelope.
// Identity comes exclusively from the authenticated context (PRD 19.4).
func (s *Server) HandleJSONRPC(ctx context.Context, raw []byte) *rpcResponse {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return errorResponse(nil, codeParseError, "parse error", nil)
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return errorResponse(req.ID, codeInvalidRequest, "invalid request", nil)
	}

	switch req.Method {
	case "initialize":
		return s.handleInitialize(req)
	case "notifications/initialized":
		return nil // notification: no response
	case "ping":
		return okResponse(req.ID, map[string]any{})
	case "tools/list":
		return s.handleToolsList(req)
	case "tools/call":
		return s.handleToolsCall(ctx, req)
	case "resources/list":
		return okResponse(req.ID, map[string]any{"resources": s.deps.Resources})
	case "resources/templates/list":
		return okResponse(req.ID, map[string]any{"resourceTemplates": resourceTemplates()})
	case "resources/read":
		return s.handleResourcesRead(ctx, req)
	case "prompts/list":
		return okResponse(req.ID, map[string]any{"prompts": s.deps.Prompts})
	case "prompts/get":
		return s.handlePromptsGet(req)
	default:
		return errorResponse(req.ID, codeMethodNotFound, fmt.Sprintf("method %q not found", req.Method), nil)
	}
}

func (s *Server) handleInitialize(req rpcRequest) *rpcResponse {
	s.mu.Lock()
	defer s.mu.Unlock()
	sessionID := appid.NewID()
	s.sessions[sessionID] = &session{createdAt: time.Now().UTC()}
	return okResponse(req.ID, map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities": map[string]any{
			"tools":     map[string]any{"listChanged": false},
			"resources": map[string]any{"subscribe": false, "listChanged": false},
			"prompts":   map[string]any{"listChanged": false},
		},
		"serverInfo": map[string]any{"name": serverName, "version": serverVersion},
		"sessionId":  sessionID,
		"instructions": "KanbanOS is a configurable work orchestration platform. " +
			"Agents discover identity, hierarchy, boards, and tasks via tools; " +
			"all results respect the caller's authorization scope.",
	})
}

func (s *Server) handleToolsList(req rpcRequest) *rpcResponse {
	tools := make([]map[string]any, 0, len(s.tools))
	for _, t := range s.tools {
		tools = append(tools, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": t.InputSchema,
		})
	}
	return okResponse(req.ID, map[string]any{"tools": tools})
}

func (s *Server) handleToolsCall(ctx context.Context, req rpcRequest) *rpcResponse {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errorResponse(req.ID, codeInvalidParams, "invalid params", err.Error())
	}
	tool, ok := s.tools[params.Name]
	if !ok {
		return errorResponse(req.ID, codeInvalidParams, fmt.Sprintf("unknown tool %q", params.Name), nil)
	}

	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return errorResponse(req.ID, codeInternalError, "authentication required", nil)
	}
	tenantID := idn.TenantID
	identityID := idn.ID
	start := time.Now()
	ctx, span := s.deps.Tracer.Start(ctx, "mcp.tools/call "+tool.Name, observability.SpanKindServer,
		observability.String("mcp.method.name", "tools/call"),
		observability.String("mcp.tool.name", tool.Name))

	result, err := tool.Handler(ctx, params.Arguments)
	duration := time.Since(start)
	status, errMsg := "ok", ""
	if err != nil {
		status = "error"
		errMsg = err.Error()
		span.RecordError(err)
	}
	span.SetAttribute("mcp.tool.status", status)
	span.End()
	s.deps.Metrics.ObserveMCPTool(tool.Name, status, duration)
	if s.deps.Recorder != nil {
		_ = s.deps.Recorder.RecordToolInvocation(ctx, tenantID, identityID, "", tool.Name, params.Arguments, status, errMsg, int(duration.Milliseconds()))
	}
	if err != nil {
		return errorResponse(req.ID, codeInternalError, err.Error(), map[string]any{"tool": tool.Name})
	}
	return okResponse(req.ID, map[string]any{
		"content":           []map[string]any{{"type": "text", "text": marshalText(result)}},
		"structuredContent": result,
		"isError":           false,
	})
}

func (s *Server) handleResourcesRead(ctx context.Context, req rpcRequest) *rpcResponse {
	var params struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errorResponse(req.ID, codeInvalidParams, "invalid params", err.Error())
	}
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return errorResponse(req.ID, codeInternalError, "authentication required", nil)
	}
	content, err := readResource(ctx, s.deps, idn, params.URI)
	if err != nil {
		if s.deps.Recorder != nil {
			_ = s.deps.Recorder.RecordResourceAccess(ctx, idn.TenantID, idn.ID, "", params.URI, "denied")
		}
		return errorResponse(req.ID, codeInternalError, err.Error(), map[string]any{"uri": params.URI})
	}
	if s.deps.Recorder != nil {
		_ = s.deps.Recorder.RecordResourceAccess(ctx, idn.TenantID, idn.ID, "", params.URI, "ok")
	}
	return okResponse(req.ID, map[string]any{
		"contents": []map[string]any{{
			"uri":      params.URI,
			"mimeType": "application/json",
			"text":     marshalText(content),
		}},
	})
}

func (s *Server) handlePromptsGet(req rpcRequest) *rpcResponse {
	var params struct {
		Name      string            `json:"name"`
		Arguments map[string]string `json:"arguments"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errorResponse(req.ID, codeInvalidParams, "invalid params", err.Error())
	}
	for _, p := range s.deps.Prompts {
		if p.Name == params.Name {
			messages := p.Render(params.Arguments)
			return okResponse(req.ID, map[string]any{"messages": messages})
		}
	}
	return errorResponse(req.ID, codeInvalidParams, fmt.Sprintf("unknown prompt %q", params.Name), nil)
}

func okResponse(id json.RawMessage, result any) *rpcResponse {
	if id == nil {
		id = json.RawMessage("null")
	}
	return &rpcResponse{JSONRPC: "2.0", ID: id, Result: result}
}

func errorResponse(id json.RawMessage, code int, message string, data any) *rpcResponse {
	if id == nil {
		id = json.RawMessage("null")
	}
	return &rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: message, Data: data}}
}

func marshalText(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// AuthContext authenticates an HTTP bearer token into an identity context.
func (s *Server) AuthContext(ctx context.Context, header string) (context.Context, error) {
	token, err := authx.BearerToken(header)
	if err != nil {
		return nil, err
	}
	claims, err := authx.ParseToken([]byte(s.deps.Secret), token)
	if err != nil {
		return nil, err
	}
	sub, err := authx.StringClaim(claims, authx.ClaimSub)
	if err != nil {
		return nil, err
	}
	tenantID, err := authx.StringClaim(claims, authx.ClaimTenant)
	if err != nil {
		return nil, err
	}
	typ, _ := claims[authx.ClaimType].(string)
	credID, _ := claims[authx.ClaimCred].(string)
	if credID != "" && s.deps.Identities != nil {
		if err := s.deps.Identities.CheckCredentialActive(ctx, credID); err != nil {
			return nil, err
		}
	}
	idn := appctx.IdentityContext{
		ID:       sub,
		TenantID: tenantID,
		Type:     appctx.ActorType(typ),
	}
	if idn.Type == "" {
		idn.Type = appctx.ActorAgent
	}
	return appctx.WithIdentity(ctx, idn), nil
}

// StreamableHTTPHandler serves MCP over Streamable HTTP (PRD 19.2): POST
// with JSON-RPC bodies; JSON responses (no streaming required for tool
// calls of this server); session header propagation.
func (s *Server) StreamableHTTPHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			s.handleHTTPPost(w, r)
		case http.MethodGet:
			// Server-sent events channel is optional for this server;
			// return method metadata so clients can adapt.
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusMethodNotAllowed)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": "GET/SSE not supported; use POST with JSON-RPC",
			})
		case http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}
}

func (s *Server) handleHTTPPost(w http.ResponseWriter, r *http.Request) {
	ctx, err := s.AuthContext(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		writeHTTPError(w, http.StatusUnauthorized, err)
		return
	}
	body := readBody(r)
	if len(body) == 0 {
		writeHTTPError(w, http.StatusBadRequest, apperrors.Validation("empty body"))
		return
	}
	// A POST body may contain a single request or a JSON-RPC batch.
	if looksLikeBatch(body) {
		var batch []json.RawMessage
		_ = json.Unmarshal(body, &batch)
		responses := make([]*rpcResponse, 0, len(batch))
		for _, item := range batch {
			if resp := s.HandleJSONRPC(ctx, item); resp != nil {
				responses = append(responses, resp)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(responses)
		return
	}
	resp := s.HandleJSONRPC(ctx, body)
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func readBody(r *http.Request) []byte {
	defer func() { _ = r.Body.Close() }()
	buf := make([]byte, 0, 4096)
	tmp := make([]byte, 4096)
	for {
		n, err := r.Body.Read(tmp)
		buf = append(buf, tmp[:n]...)
		if err != nil {
			break
		}
		if len(buf) > 4<<20 {
			break
		}
	}
	return buf
}

func looksLikeBatch(body []byte) bool {
	for _, c := range body {
		if c == ' ' || c == '\n' || c == '\t' || c == '\r' {
			continue
		}
		return c == '['
	}
	return false
}

func writeHTTPError(w http.ResponseWriter, status int, err error) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": err.Error()})
}

// ServeStdio runs the JSON-RPC loop over stdin/stdout (PRD 19.2 local
// integrations). Each line is one JSON-RPC message.
func (s *Server) ServeStdio(ctx context.Context) error {
	dec := json.NewDecoder(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil // EOF: client closed
		}
		resp := s.HandleJSONRPC(ctx, raw)
		if resp != nil {
			if err := enc.Encode(resp); err != nil {
				return err
			}
		}
	}
}

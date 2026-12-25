// Package mcp implements the Model Context Protocol server (PRD 19) as a
// transport adapter over the same application services used by REST
// (anti-pattern 34.7). It supports JSON-RPC 2.0 with stdio and Streamable
// HTTP transports, typed tool schemas, resources, prompts, authentication,
// auditing, and server-initiated notifications.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/observability"
	"github.com/kanbanos/platform/internal/transport/limits"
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
	// codeRateLimited is a server-defined error (-32000..-32099) carrying a
	// structured rate_limited payload with a retry hint.
	codeRateLimited = -32000
)

// Protocol constants.
const (
	protocolVersion = "2024-11-05"
	serverName      = "kanbanos"
	serverVersion   = "1.1.0"

	// maxSessions bounds the in-memory session table of the HTTP transport.
	maxSessions = 512
	// sessionTTL lets stale HTTP sessions be evicted.
	sessionTTL = 24 * time.Hour
)

// Deps carries the authenticated-service surface for tools.
type Deps struct {
	Logger      *slog.Logger
	Secret      string
	Identities  IdentityChecker
	Tools       []Tool
	Resources   []Resource
	Prompts     []Prompt
	Recorder    ToolRecorder
	RateLimiter *RateLimiter
	ToolsDeps   ToolDeps
	// Metrics and Tracer are optional; nil disables instrumentation.
	Metrics *observability.Metrics
	Tracer  *observability.Tracer
}

// IdentityChecker verifies credentials (revocation support).
type IdentityChecker interface {
	CheckCredentialActive(ctx context.Context, credentialID string) error
}

// Server dispatches MCP JSON-RPC requests and pushes notifications to
// connected sessions.
type Server struct {
	deps     Deps
	tools    map[string]Tool
	mu       sync.Mutex
	sessions map[string]*session
}

// session is one MCP client connection. stdio has exactly one; Streamable
// HTTP creates one per initialize and keys them by Mcp-Session-Id.
type session struct {
	id        string
	createdAt time.Time

	mu          sync.Mutex
	tenantID    string
	identityID  string
	lastSeen    time.Time
	initialized bool
	caps        clientCapabilities
	logLevel    string
	sink        notificationSink
	notifier    *notifier
}

func newSession(id string, sink notificationSink) *session {
	now := time.Now().UTC()
	s := &session{
		id:        id,
		createdAt: now,
		lastSeen:  now,
		logLevel:  "info",
		sink:      sink,
	}
	s.notifier = newNotifier(256, func(n Notification) error {
		sink := s.currentSink()
		if sink == nil {
			return nil
		}
		return sink.Send(n)
	})
	return s
}

func (s *session) currentSink() notificationSink {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sink
}

func (s *session) setSink(sink notificationSink) {
	s.mu.Lock()
	s.sink = sink
	s.mu.Unlock()
}

// attachSSE installs an SSE sink unless another stream is already open.
func (s *session) attachSSE(sink *sseSink) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.sink.(*sseSink); busy {
		return false
	}
	s.sink = sink
	return true
}

// detachSSE clears the SSE sink only if it is still the one that was attached.
func (s *session) detachSSE(sink *sseSink) {
	s.mu.Lock()
	if s.sink == sink {
		s.sink = nil
	}
	s.mu.Unlock()
}

// notify queues a notification; flush writes it when the transport allows.
func (s *session) notify(n Notification) { s.notifier.Enqueue(n) }

// flush writes queued notifications only when a transport is attached. For
// HTTP sessions without an SSE stream they stay queued (bounded) until one
// connects.
func (s *session) flush() {
	sink := s.currentSink()
	if sink == nil || !sink.Available() {
		return
	}
	_ = s.notifier.Flush()
}

func (s *session) markInitialized() {
	s.mu.Lock()
	s.initialized = true
	s.lastSeen = time.Now().UTC()
	s.mu.Unlock()
}

func (s *session) isInitialized() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.initialized
}

func (s *session) setLogLevel(level string) {
	s.mu.Lock()
	s.logLevel = level
	s.mu.Unlock()
}

func (s *session) log(level string, data any) {
	if !validLogLevel(level) {
		level = "info"
	}
	s.mu.Lock()
	floor := s.logLevel
	s.mu.Unlock()
	if !levelEnabled(floor, level) {
		return
	}
	s.notify(NewNotification(MethodMessage, map[string]any{
		"level": level, "logger": "kanbanos", "data": data,
	}))
	s.flush()
}

// Session context plumbing: transports attach the session so tools and
// notification helpers can reach it without global state.
type sessionKey struct{}

func withSession(ctx context.Context, sess *session) context.Context {
	return context.WithValue(ctx, sessionKey{}, sess)
}

func sessionFrom(ctx context.Context) *session {
	sess, _ := ctx.Value(sessionKey{}).(*session)
	return sess
}

// NewServer constructs the MCP server.
func NewServer(deps Deps) *Server {
	s := &Server{deps: deps, tools: map[string]Tool{}, sessions: map[string]*session{}}
	for _, t := range deps.Tools {
		s.tools[t.Name] = t
	}
	return s
}

// newSession registers a session, evicting stale ones when the table is full.
func (s *Server) newSession(sink notificationSink) *session {
	sess := newSession(appid.NewID(), sink)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	if len(s.sessions) >= maxSessions {
		var oldest *session
		for _, candidate := range s.sessions {
			candidate.mu.Lock()
			stale := candidate.lastSeen
			candidate.mu.Unlock()
			if now.Sub(stale) > sessionTTL || oldest == nil {
				oldest = candidate
				break
			}
		}
		if oldest != nil {
			delete(s.sessions, oldest.id)
		}
	}
	s.sessions[sess.id] = sess
	return sess
}

func (s *Server) session(id string) *session {
	if id == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[id]
}

func (s *Server) dropSession(id string) {
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

func (s *Server) allSessions() []*session {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*session, 0, len(s.sessions))
	for _, sess := range s.sessions {
		out = append(out, sess)
	}
	return out
}

// broadcast queues one notification for every initialized session and flushes
// what each transport can carry. Coalescing happens in each session's queue,
// so a burst of list-changed calls becomes one message per client.
func (s *Server) broadcast(n Notification) {
	for _, sess := range s.allSessions() {
		if !sess.isInitialized() {
			continue
		}
		sess.notify(n)
		sess.flush()
	}
}

// NotifyToolsListChanged pushes notifications/tools/list_changed.
func (s *Server) NotifyToolsListChanged() {
	s.broadcast(NewNotification(MethodToolsListChanged, nil))
}

// NotifyResourcesListChanged pushes notifications/resources/list_changed.
func (s *Server) NotifyResourcesListChanged() {
	s.broadcast(NewNotification(MethodResourcesListChanged, nil))
}

// NotifyPromptsListChanged pushes notifications/prompts/list_changed.
func (s *Server) NotifyPromptsListChanged() {
	s.broadcast(NewNotification(MethodPromptsListChanged, nil))
}

// Log emits a notifications/message to the current session, honoring the
// level set by logging/setLevel.
func (s *Server) Log(ctx context.Context, level string, data any) {
	if sess := sessionFrom(ctx); sess != nil {
		sess.log(level, data)
	}
}

// HandleJSONRPC processes one request and returns a response envelope.
// Identity comes exclusively from the authenticated context (PRD 19.4).
func (s *Server) HandleJSONRPC(ctx context.Context, raw []byte) *rpcResponse {
	resp, _ := s.handleJSONRPC(ctx, raw)
	return resp
}

// handleJSONRPC is HandleJSONRPC plus the session id created by initialize
// (the Streamable HTTP transport returns it as Mcp-Session-Id).
func (s *Server) handleJSONRPC(ctx context.Context, raw []byte) (*rpcResponse, string) {
	var req rpcRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return errorResponse(nil, codeParseError, "parse error", nil), ""
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		return errorResponse(req.ID, codeInvalidRequest, "invalid request", nil), ""
	}
	// The HTTP transport brings a request id; stdio has none.
	if appctx.RequestIDFrom(ctx) == "" {
		ctx = appctx.WithRequestID(ctx, appid.NewID())
	}
	// Each message is its own request for authorization purposes, on stdio
	// and inside a batch too.
	resp, sessionID := s.dispatch(apppolicy.WithRequestMemo(ctx), req)
	if sess := sessionFrom(ctx); sess != nil {
		sess.mu.Lock()
		sess.lastSeen = time.Now().UTC()
		sess.mu.Unlock()
		sess.flush()
	}
	return resp, sessionID
}

func (s *Server) dispatch(ctx context.Context, req rpcRequest) (*rpcResponse, string) {
	switch req.Method {
	case "initialize":
		return s.handleInitialize(ctx, req)
	case "notifications/initialized":
		if sess := sessionFrom(ctx); sess != nil {
			sess.markInitialized()
		}
		return nil, ""
	case "notifications/cancelled":
		return nil, "" // accepted, no response
	case "ping":
		return okResponse(req.ID, map[string]any{}), ""
	case "logging/setLevel":
		return s.handleSetLevel(ctx, req), ""
	case "tools/list":
		return s.handleToolsList(req), ""
	case "tools/call":
		return s.handleToolsCall(ctx, req), ""
	case "resources/list":
		return okResponse(req.ID, map[string]any{"resources": s.deps.Resources}), ""
	case "resources/templates/list":
		return okResponse(req.ID, map[string]any{"resourceTemplates": resourceTemplates()}), ""
	case "resources/read":
		return s.handleResourcesRead(ctx, req), ""
	case "prompts/list":
		return okResponse(req.ID, map[string]any{"prompts": s.deps.Prompts}), ""
	case "prompts/get":
		return s.handlePromptsGet(req), ""
	default:
		return errorResponse(req.ID, codeMethodNotFound, fmt.Sprintf("method %q not found", req.Method), nil), ""
	}
}

// handleInitialize negotiates capabilities and creates an HTTP session when
// the transport did not provide one (stdio reuses its single session).
func (s *Server) handleInitialize(ctx context.Context, req rpcRequest) (*rpcResponse, string) {
	var params struct {
		ProtocolVersion string         `json:"protocolVersion"`
		Capabilities    map[string]any `json:"capabilities"`
		ClientInfo      map[string]any `json:"clientInfo"`
	}
	_ = json.Unmarshal(req.Params, &params)

	sess := sessionFrom(ctx)
	if sess == nil {
		sess = s.newSession(nil)
	}
	if idn, ok := appctx.IdentityFrom(ctx); ok {
		sess.mu.Lock()
		sess.tenantID = idn.TenantID
		sess.identityID = idn.ID
		sess.mu.Unlock()
	}
	sess.mu.Lock()
	sess.caps = parseClientCapabilities(params.Capabilities)
	sess.lastSeen = time.Now().UTC()
	sess.mu.Unlock()

	return okResponse(req.ID, map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities": map[string]any{
			"tools":     map[string]any{"listChanged": true},
			"resources": map[string]any{"subscribe": false, "listChanged": true},
			"prompts":   map[string]any{"listChanged": true},
			"logging":   map[string]any{},
		},
		"serverInfo": map[string]any{"name": serverName, "version": serverVersion},
		"sessionId":  sess.id,
		"instructions": "KanbanOS is a configurable work orchestration platform. " +
			"Agents discover identity, hierarchy, boards, and tasks via tools; " +
			"all results respect the caller's authorization scope.",
	}), sess.id
}

// handleSetLevel records the minimum level for logging notifications.
func (s *Server) handleSetLevel(ctx context.Context, req rpcRequest) *rpcResponse {
	var params struct {
		Level string `json:"level"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return errorResponse(req.ID, codeInvalidParams, "invalid params", err.Error())
	}
	if !validLogLevel(params.Level) {
		return errorResponse(req.ID, codeInvalidParams, "invalid log level", params.Level)
	}
	if sess := sessionFrom(ctx); sess != nil {
		sess.setLogLevel(params.Level)
	}
	return okResponse(req.ID, map[string]any{})
}

func (s *Server) handleToolsList(req rpcRequest) *rpcResponse {
	tools := make([]map[string]any, 0, len(s.tools))
	for _, name := range slices.Sorted(maps.Keys(s.tools)) {
		t := s.tools[name]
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
		Meta      map[string]any  `json:"_meta"`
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
	if s.deps.RateLimiter != nil {
		sessionID := ""
		if sess := sessionFrom(ctx); sess != nil {
			sessionID = sess.id
		}
		decision := s.deps.RateLimiter.Allow(identityID, sessionID, tool.Name)
		if !decision.Allowed {
			if s.deps.Recorder != nil {
				_ = s.deps.Recorder.RecordToolInvocation(ctx, tenantID, identityID, "", tool.Name, tool.auditInput(params.Arguments), "rate_limited", "rate limit exceeded", 0)
			}
			return rateLimitResponse(req.ID, tool.Name, decision)
		}
	}
	start := time.Now()
	ctx, span := s.deps.Tracer.Start(ctx, "mcp.tools/call "+tool.Name, observability.SpanKindServer,
		observability.String("mcp.method.name", "tools/call"),
		observability.String("mcp.tool.name", tool.Name))

	// Progress notifications are only legal when the client supplied a
	// token in _meta; without one tools simply run without reporting.
	if token, ok := params.Meta["progressToken"]; ok && token != nil {
		if sess := sessionFrom(ctx); sess != nil {
			ctx = WithProgress(ctx, token, sess.notify)
		}
	}
	ReportProgress(ctx, 0, 1, "started "+tool.Name)

	var result any
	err := tool.checkArgs(params.Arguments)
	if err == nil {
		result, err = tool.Handler(ctx, params.Arguments)
	}
	duration := time.Since(start)
	status, errMsg := "ok", ""
	if err != nil {
		status = "error"
		errMsg = err.Error()
		ReportProgress(ctx, 1, 1, "failed "+tool.Name)
		s.Log(ctx, "error", map[string]any{"tool": tool.Name, "error": apperrors.PublicMessage(err)})
		span.RecordError(err)
	} else {
		ReportProgress(ctx, 1, 1, "completed "+tool.Name)
	}
	span.SetAttribute("mcp.tool.status", status)
	span.End()
	s.deps.Metrics.ObserveMCPTool(tool.Name, status, duration)
	if s.deps.Recorder != nil {
		_ = s.deps.Recorder.RecordToolInvocation(ctx, tenantID, identityID, "", tool.Name, tool.auditInput(params.Arguments), status, errMsg, int(duration.Milliseconds()))
	}
	if err != nil {
		return s.failureResponse(ctx, req.ID, err, "tool", tool.Name)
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
		return s.failureResponse(ctx, req.ID, err, "uri", params.URI)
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

// failureResponse reports a failed tool call or resource read. data names the
// subject and carries the application error code and details, so an agent can
// decide how to recover without parsing the message. A failure on our side is
// logged in full; the caller gets the request id to report.
func (s *Server) failureResponse(ctx context.Context, id json.RawMessage, err error, subject, name string) *rpcResponse {
	code := apperrors.CodeOf(err)
	data := map[string]any{subject: name, "code": code}
	var appErr *apperrors.AppError
	if errors.As(err, &appErr) && len(appErr.Details) > 0 {
		data["details"] = appErr.Details
	}
	if code == apperrors.CodeInternal {
		data["request_id"] = appctx.RequestIDFrom(ctx)
		s.logFailure(ctx, err, subject, name)
	}
	return errorResponse(id, codeInternalError, apperrors.PublicMessage(err), data)
}

func (s *Server) logFailure(ctx context.Context, err error, subject, name string) {
	if s.deps.Logger != nil {
		s.deps.Logger.Error("mcp request failed", subject, name, "request_id", appctx.RequestIDFrom(ctx), "error", err)
	}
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

// sseSink carries notifications to one open HTTP SSE stream. Sends never
// block: a slow client loses notifications rather than stalling tool calls.
type sseSink struct {
	ch chan Notification
}

func (s *sseSink) Send(n Notification) error {
	select {
	case s.ch <- n:
	default:
	}
	return nil
}

func (s *sseSink) Available() bool { return true }

// stdioSink writes notifications through the shared, mutex-guarded stdout
// encoder of the stdio transport.
type stdioSink struct {
	write func(any) error
}

func (s *stdioSink) Send(n Notification) error { return s.write(n) }
func (s *stdioSink) Available() bool           { return true }

// StreamableHTTPHandler serves MCP over Streamable HTTP (PRD 19.2): POST for
// JSON-RPC, GET (Accept: text/event-stream) for the server-initiated
// notification stream, DELETE to end a session.
//
// A POST can wait for messages and a GET stays open, so the route is exempt
// from the server's timeouts.
func (s *Server) StreamableHTTPHandler() http.Handler {
	return limits.Unavailable(`{"error":"the database is busy; try again (unavailable)"}`, limits.LongLived(func(w http.ResponseWriter, r *http.Request) {
		requestID := r.Header.Get("X-Request-ID")
		if requestID == "" {
			requestID = appid.NewID()
		}
		w.Header().Set("X-Request-ID", requestID)
		r = r.WithContext(appctx.WithRequestID(r.Context(), requestID))
		switch r.Method {
		case http.MethodPost:
			s.handleHTTPPost(w, r)
		case http.MethodGet:
			s.handleHTTPGet(w, r)
		case http.MethodDelete:
			s.dropSession(r.Header.Get("Mcp-Session-Id"))
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
}

// handleHTTPPost processes one JSON-RPC request or batch.
func (s *Server) handleHTTPPost(w http.ResponseWriter, r *http.Request) {
	ctx, err := s.AuthContext(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		if apperrors.CodeOf(err) == apperrors.CodeInternal {
			s.logFailure(r.Context(), err, "step", "authentication")
		}
		writeHTTPError(w, http.StatusUnauthorized, err)
		return
	}
	if sess := s.session(r.Header.Get("Mcp-Session-Id")); sess != nil {
		if idn, ok := appctx.IdentityFrom(ctx); ok {
			sess.mu.Lock()
			otherTenant := sess.tenantID != "" && sess.tenantID != idn.TenantID
			sess.mu.Unlock()
			if otherTenant {
				writeHTTPError(w, http.StatusForbidden, apperrors.Forbidden("session belongs to another tenant"))
				return
			}
		}
		ctx = withSession(ctx, sess)
	} else if r.Header.Get("Mcp-Session-Id") != "" {
		writeHTTPError(w, http.StatusNotFound, apperrors.NotFound("MCP session"))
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
		if err := json.Unmarshal(body, &batch); err != nil {
			writeHTTPError(w, http.StatusBadRequest, apperrors.Validation("invalid JSON-RPC batch"))
			return
		}
		responses := make([]*rpcResponse, 0, len(batch))
		createdSession := ""
		for _, item := range batch {
			if resp, sid := s.handleJSONRPC(ctx, item); resp != nil || sid != "" {
				if sid != "" {
					createdSession = sid
					// Later items in the batch join the session just
					// created by initialize.
					if sess := s.session(sid); sess != nil {
						ctx = withSession(ctx, sess)
					}
				}
				if resp != nil {
					responses = append(responses, resp)
				}
			}
		}
		if createdSession != "" {
			w.Header().Set("Mcp-Session-Id", createdSession)
		}
		if len(responses) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(responses)
		return
	}

	resp, newSession := s.handleJSONRPC(ctx, body)
	if newSession != "" {
		w.Header().Set("Mcp-Session-Id", newSession)
	}
	if resp == nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	// Rate-limit errors are also signalled at the HTTP layer so generic
	// clients (proxies, SDKs) can back off without parsing JSON-RPC.
	if seconds, limited := retryAfterSeconds(resp); limited {
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		w.WriteHeader(http.StatusTooManyRequests)
	}
	_ = json.NewEncoder(w).Encode(resp)
}

// handleHTTPGet opens the notification SSE stream for one session.
func (s *Server) handleHTTPGet(w http.ResponseWriter, r *http.Request) {
	if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error": "GET requires Accept: text/event-stream; use POST with JSON-RPC",
		})
		return
	}
	ctx, err := s.AuthContext(r.Context(), r.Header.Get("Authorization"))
	if err != nil {
		if apperrors.CodeOf(err) == apperrors.CodeInternal {
			s.logFailure(r.Context(), err, "step", "authentication")
		}
		writeHTTPError(w, http.StatusUnauthorized, err)
		return
	}
	sess := s.session(r.Header.Get("Mcp-Session-Id"))
	if sess == nil {
		writeHTTPError(w, http.StatusNotFound, apperrors.NotFound("MCP session"))
		return
	}
	if idn, ok := appctx.IdentityFrom(ctx); ok {
		sess.mu.Lock()
		otherTenant := sess.tenantID != "" && sess.tenantID != idn.TenantID
		sess.mu.Unlock()
		if otherTenant {
			writeHTTPError(w, http.StatusForbidden, apperrors.Forbidden("session belongs to another tenant"))
			return
		}
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeHTTPError(w, http.StatusInternalServerError, apperrors.Internal("streaming unsupported"))
		return
	}
	sess.mu.Lock()
	_, busy := sess.sink.(*sseSink)
	sess.mu.Unlock()
	if busy {
		writeHTTPError(w, http.StatusConflict, apperrors.Conflict("session already has an open notification stream"))
		return
	}
	ch := make(chan Notification, 64)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	sink := &sseSink{ch: ch}
	if !sess.attachSSE(sink) {
		// One notification stream per session: the response is already
		// committed, so close it and let the existing stream continue.
		return
	}
	defer sess.detachSSE(sink)
	sess.flush()
	keepAlive := time.NewTicker(30 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepAlive.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		case n := <-ch:
			data, err := json.Marshal(n)
			if err != nil {
				continue
			}
			if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
		}
	}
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
	_ = json.NewEncoder(w).Encode(map[string]any{"error": apperrors.PublicMessage(err)})
}

// ServeStdio runs the JSON-RPC loop over stdin/stdout (PRD 19.2 local
// integrations). Each line is one JSON-RPC message.
func (s *Server) ServeStdio(ctx context.Context) error {
	return s.ServeStdioIO(ctx, os.Stdin, os.Stdout)
}

// ServeStdioIO is ServeStdio with injectable streams (tests drive it with
// pipes). A single session owns the stdio transport; responses and
// notifications share one mutex-guarded encoder so frames never interleave.
func (s *Server) ServeStdioIO(ctx context.Context, in io.Reader, out io.Writer) error {
	enc := json.NewEncoder(out)
	var writeMu sync.Mutex
	write := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return enc.Encode(v)
	}
	sess := s.newSession(&stdioSink{write: write})
	ctx = withSession(ctx, sess)

	dec := json.NewDecoder(in)
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil // EOF: client closed
		}
		resp := s.HandleJSONRPC(ctx, raw)
		if resp != nil {
			if err := write(resp); err != nil {
				return err
			}
		}
	}
}

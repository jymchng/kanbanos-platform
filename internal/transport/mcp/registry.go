package mcp

import (
	"context"
	"encoding/json"
)

// Tool is one exposed MCP tool with a typed JSON Schema input (PRD 19.6).
// Tools are small, explicit, and well-described for AI agents; no generic
// execute_action tool exists (anti-pattern 34.10).
type Tool struct {
	Name        string
	Description string
	InputSchema map[string]any
	Handler     func(ctx context.Context, args json.RawMessage) (any, error)
}

// Resource is a read-oriented platform context exposed to agents (PRD 19.8).
type Resource struct {
	URI         string
	Name        string
	Description string
	MimeType    string
}

// ToolRecorder audits tool invocations and resource access (PRD 19.11).
type ToolRecorder interface {
	RecordToolInvocation(ctx context.Context, tenantID, identityID, sessionID, tool string, input json.RawMessage, status string, errMsg string, durationMS int) error
	RecordResourceAccess(ctx context.Context, tenantID, identityID, sessionID, uri string, status string) error
}

package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// Tool is one exposed MCP tool with a typed JSON Schema input (PRD 19.6).
// Tools are small, explicit, and well-described for AI agents; no generic
// execute_action tool exists (anti-pattern 34.10).
type Tool struct {
	Name        string
	Description string
	InputSchema map[string]any
	// AuditArgs, when not nil, lists the only arguments kept in the audit
	// record. Set it for tools whose input carries private content.
	AuditArgs []string
	// StrictArgs rejects arguments the input schema does not declare instead
	// of ignoring them.
	StrictArgs bool
	Handler    func(ctx context.Context, args json.RawMessage) (any, error)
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

// checkArgs reports undeclared arguments of a strict tool by name, so a
// misspelled or unsupported argument is not silently dropped.
func (t Tool) checkArgs(args json.RawMessage) error {
	if !t.StrictArgs || len(args) == 0 {
		return nil
	}
	var given map[string]json.RawMessage
	if err := json.Unmarshal(args, &given); err != nil {
		return apperrors.Validation("arguments must be a JSON object")
	}
	declared, _ := t.InputSchema["properties"].(map[string]any)
	unknown := []string{}
	for name := range given {
		if _, ok := declared[name]; !ok {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	slices.Sort(unknown)
	accepted := slices.Sorted(maps.Keys(declared))
	return apperrors.Validation("unknown arguments: %s; %s accepts %s",
		strings.Join(unknown, ", "), t.Name, strings.Join(accepted, ", "),
	).WithDetails(map[string]any{"unknown_arguments": unknown, "accepted_arguments": accepted})
}

// auditInput returns the arguments to keep in the audit record.
func (t Tool) auditInput(args json.RawMessage) json.RawMessage {
	if t.AuditArgs == nil {
		return args
	}
	var all map[string]json.RawMessage
	_ = json.Unmarshal(args, &all)
	kept := map[string]json.RawMessage{}
	for _, name := range t.AuditArgs {
		if v, ok := all[name]; ok {
			kept[name] = v
		}
	}
	return mustJSONRaw(kept)
}

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"

	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// Every registered tool must name the arguments it does not know, before it
// does anything. The services are nil, so a tool that runs its handler panics.
func TestEveryToolRejectsUnknownArguments(t *testing.T) {
	tools := BuildTools(ToolDeps{})
	srv := NewServer(Deps{Tools: tools})
	for _, tool := range tools {
		t.Run(tool.Name, func(t *testing.T) {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Error("the handler ran with an unknown argument")
				}
			}()
			// The schema tells clients the same.
			if tool.InputSchema["additionalProperties"] != false {
				t.Error("inputSchema must have additionalProperties: false")
			}
			details := wantFailure(t, rpcCall(t, srv, tool.Name, `{"task_idd":"x"}`), "validation_failed", "unknown arguments: task_idd")
			if !reflect.DeepEqual(details["unknown_arguments"], []any{"task_idd"}) {
				t.Errorf("details = %v", details)
			}
		})
	}
}

func TestToolsListHasAFixedOrder(t *testing.T) {
	srv := NewServer(Deps{Tools: BuildTools(ToolDeps{})})
	list := func() []string {
		names := []string{}
		result := srv.HandleJSONRPC(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)).Result.(map[string]any)
		for _, tool := range result["tools"].([]map[string]any) {
			names = append(names, tool["name"].(string))
		}
		return names
	}
	first := list()
	if len(first) == 0 || !slices.IsSorted(first) {
		t.Errorf("tools are not sorted by name: %v", first)
	}
	for range 5 {
		if !slices.Equal(first, list()) {
			t.Fatal("the order changed between two calls")
		}
	}
}

func TestInternalErrorsStayOnTheServer(t *testing.T) {
	var logged bytes.Buffer
	failing := Tool{Name: "x", Handler: func(context.Context, json.RawMessage) (any, error) {
		return nil, apperrors.Internal("list tasks: %v", errors.New(`relation "tasks" does not exist`))
	}}
	srv := NewServer(Deps{Tools: []Tool{failing}, Logger: slog.New(slog.NewTextHandler(&logged, nil))})
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: "atlas", TenantID: "t1"})
	raw, err := json.Marshal(srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x"}}`)))
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Error struct {
			Message string `json:"message"`
			Data    struct {
				Code      string `json:"code"`
				RequestID string `json:"request_id"`
			} `json:"data"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "relation") || response.Error.Message != "internal server error" || response.Error.Data.Code != "internal_error" {
		t.Errorf("response = %s", raw)
	}
	requestID := response.Error.Data.RequestID
	if requestID == "" || !strings.Contains(logged.String(), requestID) || !strings.Contains(logged.String(), "does not exist") {
		t.Errorf("request id %q; log = %s", requestID, logged.String())
	}
}

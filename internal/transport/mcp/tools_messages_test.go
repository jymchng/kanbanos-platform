package mcp

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	appagentmsg "github.com/kanbanos/platform/internal/application/agentmsg"
	dmsg "github.com/kanbanos/platform/internal/domain/agentmsg"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
)

type sentMessages struct {
	appagentmsg.Repository
	last appagentmsg.SendParams
}

func (r *sentMessages) Send(_ context.Context, p appagentmsg.SendParams) (*dmsg.Receipt, error) {
	r.last = p
	return &dmsg.Receipt{ID: p.ID}, nil
}

type allowAll struct{}

func (allowAll) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}

func (allowAll) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true}
}

type auditedInputs struct{ inputs []string }

func (r *auditedInputs) RecordToolInvocation(_ context.Context, _, _, _, _ string, input json.RawMessage, _, errMsg string, _ int) error {
	r.inputs = append(r.inputs, string(input)+errMsg)
	return nil
}

func (r *auditedInputs) RecordResourceAccess(context.Context, string, string, string, string, string) error {
	return nil
}

func TestSendAgentMessageKeepsTheBodyOutOfTheAuditTrail(t *testing.T) {
	repo, audit := &sentMessages{}, &auditedInputs{}
	sender, recipient := id.NewID(), id.NewID()
	srv := NewServer(Deps{
		Recorder: audit,
		Tools: BuildTools(ToolDeps{
			Messages: appagentmsg.NewService(repo, allowAll{}, nil, "secret", appagentmsg.Options{}),
		}),
	})
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: sender, TenantID: id.NewID(), Type: appctx.ActorAgent})
	call := func(arguments string) *rpcResponse {
		return srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"send_agent_message","arguments":`+arguments+`}}`))
	}

	if resp := call(`{"to_identity_id":"` + recipient + `","kind":"request","body":"x","sender_id":"private-forged"}`); resp.Error == nil || repo.last.SenderID != "" {
		t.Errorf("a forged sender was accepted: %+v", repo.last)
	}
	resp := call(`{"to_identity_id":"` + recipient + `","kind":"request","body":{"text":"private"}}`)
	if resp.Error != nil {
		t.Fatalf("send: %+v", resp.Error)
	}
	if repo.last.SenderID != sender || repo.last.IdentityID != recipient || string(repo.last.Body) != `{"text":"private"}` {
		t.Errorf("sent %+v", repo.last)
	}
	// Rejected messages are audited as well, also with a different spelling.
	call(`{"to_identity_id":"` + recipient + `","kind":"request","Body":"private"}`)
	if resp := call(`{"kind":"request","body":"private"}`); resp.Error == nil {
		t.Error("a message without a recipient must fail")
	}
	call(`["private"]`)
	if len(audit.inputs) != 5 || !strings.Contains(audit.inputs[0], recipient) {
		t.Fatalf("audited %q, want five calls with their addressing", audit.inputs)
	}
	for _, input := range audit.inputs {
		if strings.Contains(input, "private") {
			t.Errorf("the audit record holds message content: %s", input)
		}
	}
}

func TestMessageToolsAreRegistered(t *testing.T) {
	byName := map[string]bool{}
	for _, tool := range BuildTools(ToolDeps{}) {
		byName[tool.Name] = true
	}
	for _, name := range []string{"list_agent_endpoints", "send_agent_message", "receive_agent_messages", "ack_agent_message"} {
		if !byName[name] {
			t.Errorf("tool %q is not registered", name)
		}
	}
}

package mcp

import (
	"context"
	"testing"

	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
)

// TestCollabToolsAreRegistered guards the collaboration surface: every tool
// must be discoverable with a description and its required inputs typed.
func TestCollabToolsAreRegistered(t *testing.T) {
	byName := map[string]Tool{}
	for _, tool := range BuildTools(ToolDeps{}) {
		byName[tool.Name] = tool
	}

	cases := map[string][]string{
		"list_inbox":                nil,
		"get_inbox_counts":          nil,
		"mark_inbox_read":           {"notification_id"},
		"mark_all_inbox_read":       nil,
		"request_review":            {"task_id", "reviewer_ids"},
		"record_review_verdict":     {"task_id", "verdict"},
		"list_reviews":              {"task_id"},
		"get_review_queue":          nil,
		"create_handoff":            {"task_id", "summary"},
		"list_handoffs":             {"task_id"},
		"heartbeat_agent_presence":  nil,
		"list_agent_presence":       nil,
		"create_agent_subscription": nil,
		"list_agent_subscriptions":  nil,
		"get_agent_subscription":    {"subscription_id"},
		"update_agent_subscription": {"subscription_id"},
		"delete_agent_subscription": {"subscription_id"},
		"list_agent_events":         {"subscription_id"},
		"ack_agent_event":           {"delivery_id"},
		"file_card":                 {"title", "type_key", "kind"},
		"list_filed_cards":          nil,
	}
	for name, required := range cases {
		tool, ok := byName[name]
		if !ok {
			t.Errorf("tool %q is not registered", name)
			continue
		}
		if tool.Description == "" {
			t.Errorf("tool %q must describe itself to agents", name)
		}
		props, _ := tool.InputSchema["properties"].(map[string]any)
		for _, arg := range required {
			if _, ok := props[arg]; !ok {
				t.Errorf("tool %q is missing input %q", name, arg)
			}
		}
	}
}

// inboxRepo records the identity the inbox tool resolved from the token.
type inboxRepo struct {
	appnotification.Repository
	tenantID, recipient string
}

func (r *inboxRepo) CountInbox(_ context.Context, tenantID, recipientID string, _ dpolicy.ReadScope) (dnotification.InboxCounts, error) {
	r.tenantID, r.recipient = tenantID, recipientID
	return dnotification.InboxCounts{Unread: 2}, nil
}

func TestInboxCountsUsesTheAuthenticatedIdentity(t *testing.T) {
	repo := &inboxRepo{}
	srv := NewServer(Deps{Tools: BuildTools(ToolDeps{Notifications: appnotification.NewService(repo, allowAll{})})})
	callerID, tenantID := id.NewID(), id.NewID()
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: callerID, TenantID: tenantID})

	// Naming somebody else is refused, not ignored.
	resp := srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_inbox_counts","arguments":{"recipient_id":"someone-else"}}}`))
	if resp.Error == nil || repo.recipient != "" {
		t.Errorf("recipient_id was accepted: %+v, read for %q", resp.Result, repo.recipient)
	}
	resp = srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_inbox_counts","arguments":{}}}`))
	if resp.Error != nil {
		t.Fatalf("get_inbox_counts: %+v", resp.Error)
	}
	if repo.recipient != callerID || repo.tenantID != tenantID {
		t.Errorf("inbox read for %s/%s, want the caller %s/%s", repo.tenantID, repo.recipient, tenantID, callerID)
	}
}

// eventRepo serves one subscription and records the cursor the tool asked for.
type eventRepo struct {
	appagentevents.Repository
	sub        *devent.Subscription
	cursor     int64
	ackedBy    string
	ackedID    string
	lastChange appagentevents.SubscriptionChange
}

func (r *eventRepo) GetSubscription(context.Context, string, string) (*devent.Subscription, error) {
	return r.sub, nil
}

func (r *eventRepo) ListDeliveries(_ context.Context, _, _ string, cursor int64, _ dpolicy.ReadScope, _ int) ([]devent.Delivery, error) {
	r.cursor = cursor
	return nil, nil
}

func (r *eventRepo) AckDelivery(_ context.Context, _, identityID, deliveryID string, _ dpolicy.ReadScope) (*devent.Delivery, error) {
	r.ackedBy, r.ackedID = identityID, deliveryID
	return &devent.Delivery{ID: deliveryID}, nil
}

func (r *eventRepo) UpdateSubscription(_ context.Context, _ *devent.Subscription, change appagentevents.SubscriptionChange, _ dpolicy.ReadScope) error {
	r.lastChange = change
	return nil
}

func (r *eventRepo) SubscriptionStats(context.Context, string, string, dpolicy.ReadScope) (int64, int64, error) {
	return 0, 0, nil
}

func newEventServer(repo *eventRepo, callerID, tenantID string) (*Server, context.Context) {
	srv := NewServer(Deps{Tools: BuildTools(ToolDeps{AgentEvents: appagentevents.NewService(repo, allowAll{})})})
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: callerID, TenantID: tenantID})
	return srv, ctx
}

func TestAgentEventsDefaultToTheStoredCursorAndAckAsCaller(t *testing.T) {
	callerID, tenantID, subID := id.NewID(), id.NewID(), id.NewID()
	repo := &eventRepo{sub: &devent.Subscription{ID: subID, IdentityID: callerID, Cursor: 7}}
	srv, ctx := newEventServer(repo, callerID, tenantID)

	call := func(arguments string) {
		t.Helper()
		resp := srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_agent_events","arguments":`+arguments+`}}`))
		if resp.Error != nil {
			t.Fatalf("list_agent_events %s: %+v", arguments, resp.Error)
		}
	}
	call(`{"subscription_id":"` + subID + `"}`)
	if repo.cursor != 7 {
		t.Errorf("cursor %d, want the subscription's stored cursor 7", repo.cursor)
	}
	call(`{"subscription_id":"` + subID + `","cursor":3}`)
	if repo.cursor != 3 {
		t.Errorf("cursor %d, want the explicit 3", repo.cursor)
	}

	resp := srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"ack_agent_event","arguments":{"delivery_id":"delivery-1"}}}`))
	if resp.Error != nil {
		t.Fatalf("ack_agent_event: %+v", resp.Error)
	}
	if repo.ackedID != "delivery-1" || repo.ackedBy != callerID {
		t.Errorf("acked %s as %s, want delivery-1 as the caller %s", repo.ackedID, repo.ackedBy, callerID)
	}
}

func TestUpdateSubscriptionOnlyPatchesProvidedFields(t *testing.T) {
	callerID, tenantID, subID := id.NewID(), id.NewID(), id.NewID()
	repo := &eventRepo{sub: &devent.Subscription{ID: subID, IdentityID: callerID, Name: "keep"}}
	srv, ctx := newEventServer(repo, callerID, tenantID)

	resp := srv.HandleJSONRPC(ctx, []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"update_agent_subscription","arguments":{"subscription_id":"`+subID+`","status":"paused","cursor":11}}}`))
	if resp.Error != nil {
		t.Fatalf("update_agent_subscription: %+v", resp.Error)
	}
	if repo.sub.Name != "keep" || repo.sub.Status != devent.SubscriptionPaused || repo.sub.Cursor != 11 {
		t.Errorf("subscription %+v, want name kept, status paused, cursor 11", repo.sub)
	}
	if !repo.lastChange.Cursor || repo.lastChange.Delivery {
		t.Errorf("change %+v, want only the cursor written", repo.lastChange)
	}
}

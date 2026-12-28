package integration

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
	hubws "github.com/kanbanos/platform/internal/transport/websocket"
)

// TestLiveUpdatesEndToEnd covers the path from a commit in PostgreSQL to a
// WebSocket client, with the real queries and listener.
func TestLiveUpdatesEndToEnd(t *testing.T) {
	ctx, store := requireDatabase(t)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()

	listener := store.NewListener(quietLogger(), postgres.EventsChannel, postgres.NotificationsChannel)
	go listener.Run(runCtx)
	hub := hubws.NewHub(quietLogger(), authSecret, nil, store, nil)
	go hub.Run(runCtx, listener.Subscribe(postgres.EventsChannel, nil).C(),
		listener.Subscribe(postgres.NotificationsChannel, nil).C())
	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret},
		httpserver.ServerDeps{Logger: quietLogger(), Hub: hub}).Handler())
	defer srv.Close()
	defer func() { _ = hub.Shutdown(ctx) }()

	taskID, notificationID := id.NewID(), id.NewID()
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = store.Exec(clean, `DELETE FROM domain_events WHERE aggregate_id=$1`, taskID)
		_, _ = store.Exec(clean, `DELETE FROM notifications WHERE id=$1`, notificationID)
	})
	publisher := postgres.NewOutboxPublisher(store)
	publish := func(ctx context.Context, eventType string) {
		t.Helper()
		if err := publisher.Publish(ctx, devent.New(seedTenantID, eventType, "task", taskID, "human", seedHumanID,
			json.RawMessage(`{"body":"private text"}`))); err != nil {
			t.Fatal(err)
		}
	}

	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: seedHumanID, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	type message struct {
		Type    string         `json:"type"`
		Seq     int64          `json:"seq"`
		Event   map[string]any `json:"event"`
		Payload map[string]any `json:"payload"`
	}
	connect := func() (*websocket.Conn, func(wantType string) message) {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.DialContext(ctx,
			"ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/ws?token="+token, nil)
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		next := func(wantType string) message {
			t.Helper()
			_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
			for {
				var m message
				if err := conn.ReadJSON(&m); err != nil {
					t.Fatalf("waiting for %s: %v", wantType, err)
				}
				if m.Type == wantType {
					return m
				}
			}
		}
		if err := conn.WriteJSON(map[string]any{"type": "subscribe", "types": []string{"task"}, "ids": []string{taskID}}); err != nil {
			t.Fatal(err)
		}
		next("subscribed")
		return conn, next
	}
	conn, next := connect()

	// The first event takes its sequence number first but commits last.
	err = store.InTx(ctx, func(tx context.Context) error {
		publish(tx, "task.created")
		publish(ctx, "task.updated")
		if got := next("event"); got.Event["type"] != "task.updated" || got.Event["payload"] != nil {
			t.Fatalf("got %+v, want task.updated without a payload", got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	late := next("event")
	if late.Event["type"] != "task.created" {
		t.Fatalf("got %+v, want the event that committed late", late)
	}

	if err := postgres.NewNotificationRepo(store).CreateNotification(ctx, &dnotification.Notification{
		ID: notificationID, TenantID: seedTenantID, RecipientID: seedHumanID, Channel: dnotification.ChannelInApp,
		Type: dnotification.EventAssigned, Title: "Assigned", CreatedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	for next("notification").Payload["id"] != notificationID {
		// Other tests of this package may have notified the same person.
	}

	_ = conn.Close()
	publish(ctx, "task.completed")
	conn, next = connect()
	defer func() { _ = conn.Close() }()
	if err := conn.WriteJSON(map[string]any{"type": "replay", "replay": map[string]any{"since_seq": late.Seq}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"task.updated", "task.completed"} {
		if got := next("event"); got.Event["type"] != want || got.Event["payload"] != nil {
			t.Fatalf("replayed %+v, want %s without a payload", got, want)
		}
	}
}

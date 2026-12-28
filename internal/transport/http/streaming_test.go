package http

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gorilla "github.com/gorilla/websocket"

	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/observability"
	"github.com/kanbanos/platform/internal/transport/websocket"
)

type discardSpans struct{}

func (discardSpans) ExportSpans(context.Context, []observability.SpanData) error { return nil }
func (discardSpans) Shutdown(context.Context) error                              { return nil }

type allowAll struct{}

func (allowAll) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true}
}

// oneDelivery serves a subscription with a single pending event.
type oneDelivery struct{ appagentevents.Repository }

func (oneDelivery) GetSubscription(_ context.Context, tenantID, id string) (*devent.Subscription, error) {
	return &devent.Subscription{ID: id, TenantID: tenantID, IdentityID: "alice"}, nil
}

func (oneDelivery) ListDeliveries(_ context.Context, _, _ string, cursor int64, _ dpolicy.ReadScope, _ int) ([]devent.Delivery, error) {
	if cursor >= 7 {
		return nil, nil
	}
	return []devent.Delivery{{EventSeq: 7, EventType: "task.created"}}, nil
}

// Streaming has to work through every wrapper of the production chain:
// logging, metrics and tracing each replace the ResponseWriter.
func TestStreamingThroughTheFullHandlerChain(t *testing.T) {
	const secret = "test"
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	metrics := observability.NewMetrics()
	hub := websocket.NewHub(logger, secret, nil, nil, nil)
	tracer := observability.NewTracer(observability.Config{Exporter: discardSpans{}})
	if !tracer.Enabled() {
		t.Skip("tracing is disabled by the environment")
	}
	srv := httptest.NewServer(NewServer(Config{AuthSecret: secret, Metrics: metrics, Tracer: tracer}, ServerDeps{
		Logger: logger, Hub: hub, AgentEvents: appagentevents.NewService(oneDelivery{}, allowAll{}),
	}).Handler())
	defer srv.Close()
	token, err := authx.IssueToken([]byte(secret), map[string]any{
		authx.ClaimSub: "alice", authx.ClaimTenant: "t1",
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	t.Run("websocket upgrade", func(t *testing.T) {
		url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?token=" + token
		conn, resp, err := gorilla.DefaultDialer.DialContext(ctx, url, nil)
		if err != nil {
			t.Fatalf("upgrade: %v (response %+v)", err, resp)
		}
		defer func() { _ = conn.Close() }()
		if err := conn.WriteJSON(map[string]string{"type": "ping"}); err != nil {
			t.Fatal(err)
		}
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		var reply struct{ Type string }
		if err := conn.ReadJSON(&reply); err != nil || reply.Type != "pong" {
			t.Fatalf("reply %+v, error %v", reply, err)
		}
		if err := hub.Shutdown(ctx); err != nil {
			t.Fatal(err)
		}
		want := `route="/api/v1/ws",status="101"`
		for !strings.Contains(metrics.Gather(), want) {
			if ctx.Err() != nil {
				t.Fatalf("metrics do not contain %s", want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	})

	t.Run("SSE flush", func(t *testing.T) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/agent/events/stream?subscription_id=s1&cursor=0", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			t.Fatalf("status %d: %s", resp.StatusCode, body)
		}
		// The handler only returns when the client leaves, so reading the
		// event at all proves that it was flushed.
		lines := bufio.NewScanner(resp.Body)
		for lines.Scan() {
			data, ok := strings.CutPrefix(lines.Text(), "data: ")
			if !ok {
				continue
			}
			var got devent.Delivery
			if err := json.Unmarshal([]byte(data), &got); err != nil || got.EventSeq != 7 {
				t.Fatalf("event %q, error %v", data, err)
			}
			return
		}
		t.Fatalf("stream ended without an event: %v", lines.Err())
	})
}

func (allowAll) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}

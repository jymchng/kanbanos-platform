package notification_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func fastWebhooks(maxAttempts int) appnotification.Option {
	return appnotification.WithWebhookConfig(appnotification.WebhookConfig{
		MaxAttempts: maxAttempts,
		BackoffBase: 10 * time.Millisecond,
		BackoffMax:  time.Second,
		HTTPTimeout: 2 * time.Second,
		// httptest receivers listen on loopback.
		AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")},
	})
}

func TestWebhookSignatureRoundTrip(t *testing.T) {
	body := []byte(`{"event":"task.created"}`)
	sig := dnotification.SignWebhookPayload("s3cret", "1700000000", body)
	if sig != dnotification.SignWebhookPayload("s3cret", "1700000000", body) {
		t.Fatal("signature must be deterministic")
	}
	if !dnotification.VerifyWebhookSignature("s3cret", "1700000000", body, sig) {
		t.Fatal("signature must verify")
	}
	if dnotification.VerifyWebhookSignature("other", "1700000000", body, sig) {
		t.Fatal("signature must not verify with another secret")
	}
	if dnotification.VerifyWebhookSignature("s3cret", "1700000001", body, sig) {
		t.Fatal("signature must not verify with another timestamp")
	}
	if dnotification.VerifyWebhookSignature("s3cret", "1700000000", []byte("tampered"), sig) {
		t.Fatal("signature must not verify a modified body")
	}
}

func TestWebhookEventMatches(t *testing.T) {
	cases := []struct {
		events []string
		event  string
		want   bool
	}{
		{nil, "task.created", true},
		{[]string{}, "task.created", true},
		{[]string{"task.created"}, "task.created", true},
		{[]string{"task.created"}, "task.updated", false},
		{[]string{"task.*"}, "task.updated", true},
		{[]string{"task.*"}, "board.updated", false},
		{[]string{"*"}, "anything", true},
	}
	for _, c := range cases {
		if got := dnotification.WebhookEventMatches(c.events, c.event); got != c.want {
			t.Errorf("matches(%v, %q) = %v, want %v", c.events, c.event, got, c.want)
		}
	}
}

func TestCreateWebhookReturnsSecretOnce(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy(), fastWebhooks(3))
	ep, secret, err := svc.CreateWebhook(agentCtx("tenant_admin"), "t1", appnotification.CreateWebhookInput{URL: "https://example.test/hook"})
	if err != nil {
		t.Fatalf("CreateWebhook: %v", err)
	}
	if secret == "" || ep.Secret != secret {
		t.Fatalf("secret = %q, endpoint secret = %q; want a generated secret", secret, ep.Secret)
	}
	if !ep.Active {
		t.Error("new endpoints must be active")
	}
	if len(repo.webhooks) != 1 || repo.webhooks[0].ID != ep.ID {
		t.Fatalf("endpoint not persisted: %+v", repo.webhooks)
	}
	if _, _, err := svc.CreateWebhook(agentCtx("tenant_admin"), "t1", appnotification.CreateWebhookInput{URL: "ftp://nope"}); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation for a non-http URL, got %v", err)
	}
}

func TestUpdateWebhookEnableDisable(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy(), fastWebhooks(3))
	ep, _, err := svc.CreateWebhook(agentCtx("tenant_admin"), "t1", appnotification.CreateWebhookInput{URL: "https://example.test/hook"})
	if err != nil {
		t.Fatalf("CreateWebhook: %v", err)
	}
	inactive := false
	updated, err := svc.UpdateWebhook(agentCtx("tenant_admin"), "t1", ep.ID, appnotification.UpdateWebhookInput{Active: &inactive})
	if err != nil {
		t.Fatalf("UpdateWebhook: %v", err)
	}
	if updated.Active {
		t.Fatal("endpoint should be disabled")
	}
	active := true
	if _, err := svc.UpdateWebhook(agentCtx("tenant_admin"), "t1", ep.ID, appnotification.UpdateWebhookInput{Active: &active}); err != nil {
		t.Fatalf("re-enable: %v", err)
	}
	if !repo.webhooks[0].Active {
		t.Fatal("endpoint should be enabled again")
	}
}

func TestEnqueueWebhookEventFiltersEndpoints(t *testing.T) {
	repo := &fakeRepo{webhooks: []dnotification.WebhookEndpoint{
		{ID: "e1", TenantID: "t1", URL: "https://one.test", Active: true, Events: []string{"task.created"}},
		{ID: "e2", TenantID: "t1", URL: "https://two.test", Active: true, Events: []string{"task.updated"}},
		{ID: "e3", TenantID: "t1", URL: "https://three.test", Active: false, Events: []string{"task.created"}},
		{ID: "e4", TenantID: "t1", URL: "https://four.test", Active: true},
	}}
	svc := appnotification.NewService(repo, testPolicy(), fastWebhooks(3))
	err := svc.EnqueueWebhookEvent(context.Background(), devent.Event{
		ID: "evt-1", TenantID: "t1", Type: "task.created",
		AggregateType: "task", AggregateID: "task-1",
		Payload: json.RawMessage(`{"title":"hello"}`),
	})
	if err != nil {
		t.Fatalf("EnqueueWebhookEvent: %v", err)
	}
	if len(repo.deliveries) != 2 {
		t.Fatalf("created %d deliveries, want 2 (e1 subscribed + e4 wildcard): %+v", len(repo.deliveries), repo.deliveries)
	}
	for _, d := range repo.deliveries {
		if d.TenantID != "t1" || d.EventType != "task.created" || d.Status != dnotification.WebhookPending {
			t.Errorf("unexpected delivery: %+v", d)
		}
		var payload map[string]any
		if err := json.Unmarshal(d.Payload, &payload); err != nil {
			t.Fatalf("payload is not JSON: %v", err)
		}
		if payload["event"] != "task.created" || payload["aggregate_id"] != "task-1" {
			t.Errorf("unexpected payload: %s", d.Payload)
		}
		if _, ok := payload["data"].(map[string]any); !ok {
			t.Errorf("payload data should embed the event payload, got %v", payload["data"])
		}
	}
}

func TestDeliverWebhookSignsAndRecordsSuccess(t *testing.T) {
	const secret = "hook-secret"
	var gotSig, gotTS, gotDelivery, gotEvent string
	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSig = r.Header.Get(dnotification.WebhookSignatureHeader)
		gotTS = r.Header.Get(dnotification.WebhookTimestampHeader)
		gotDelivery = r.Header.Get(dnotification.WebhookDeliveryHeader)
		gotEvent = r.Header.Get(dnotification.WebhookEventHeader)
		gotBody, _ = io.ReadAll(r.Body)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	payload := json.RawMessage(`{"event":"task.created","id":"d1"}`)
	repo := &fakeRepo{claimed: []dnotification.WebhookDelivery{{
		ID: "d1", TenantID: "t1", EndpointID: "e1", EventType: "task.created",
		Payload: payload, Attempts: 0, MaxAttempts: 3, Status: dnotification.WebhookDelivering,
		TargetURL: srv.URL, Secret: secret, EndpointActive: true,
	}}}
	svc := appnotification.NewService(repo, testPolicy(), fastWebhooks(3))
	n, err := svc.DeliverDueWebhooks(context.Background(), 10)
	if err != nil {
		t.Fatalf("DeliverDueWebhooks: %v", err)
	}
	if n != 1 {
		t.Fatalf("processed %d deliveries, want 1", n)
	}
	if gotDelivery != "d1" || gotEvent != "task.created" {
		t.Errorf("headers delivery=%q event=%q", gotDelivery, gotEvent)
	}
	if !dnotification.VerifyWebhookSignature(secret, gotTS, gotBody, gotSig) {
		t.Errorf("receiver could not verify signature %q for timestamp %q body %s", gotSig, gotTS, gotBody)
	}
	if len(repo.completed) != 1 {
		t.Fatalf("completions = %+v, want 1", repo.completed)
	}
	c := repo.completed[0]
	if c.Result.Status != dnotification.WebhookDelivered || c.Result.ResponseStatus != http.StatusNoContent {
		t.Fatalf("unexpected completion: %+v", c.Result)
	}
	if c.Result.DeliveredAt == nil {
		t.Error("delivered deliveries must record delivered_at")
	}
}

func TestDeliverWebhookRetriesThenDeadLetters(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusBadGateway)
	}))
	defer srv.Close()

	// Freeze the clock so backoff scheduling is asserted exactly.
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	clock.NowFunc = func() time.Time { return now }
	defer func() { clock.NowFunc = time.Now }()

	base := dnotification.WebhookDelivery{
		ID: "d2", TenantID: "t1", EndpointID: "e1", EventType: "task.updated",
		Payload: json.RawMessage(`{}`), MaxAttempts: 3, Status: dnotification.WebhookDelivering,
		TargetURL: srv.URL, Secret: "s", EndpointActive: true,
	}
	repo := &fakeRepo{claimed: []dnotification.WebhookDelivery{base}}
	svc := appnotification.NewService(repo, testPolicy(), fastWebhooks(3))

	if _, err := svc.DeliverDueWebhooks(context.Background(), 10); err != nil {
		t.Fatalf("first attempt: %v", err)
	}
	first := repo.completed[len(repo.completed)-1].Result
	if first.Status != dnotification.WebhookRetrying || first.Attempts != 1 {
		t.Fatalf("first attempt result = %+v, want retrying/1", first)
	}
	if first.ResponseStatus != http.StatusBadGateway {
		t.Errorf("response status = %d, want 502", first.ResponseStatus)
	}
	if want := now.Add(10 * time.Millisecond); !first.NextAttemptAt.Equal(want) {
		t.Errorf("first backoff = %v, want %v", first.NextAttemptAt, want)
	}

	// Second attempt: still failing, but the backoff must have doubled.
	base.Attempts = 1
	repo.claimed = []dnotification.WebhookDelivery{base}
	if _, err := svc.DeliverDueWebhooks(context.Background(), 10); err != nil {
		t.Fatalf("second attempt: %v", err)
	}
	second := repo.completed[len(repo.completed)-1].Result
	if second.Status != dnotification.WebhookRetrying || second.Attempts != 2 {
		t.Fatalf("second attempt result = %+v, want retrying/2", second)
	}
	if want := now.Add(20 * time.Millisecond); !second.NextAttemptAt.Equal(want) {
		t.Errorf("second backoff = %v, want %v", second.NextAttemptAt, want)
	}

	// Last allowed attempt: dead-letter instead of retrying forever.
	base.Attempts = 2
	repo.claimed = []dnotification.WebhookDelivery{base}
	if _, err := svc.DeliverDueWebhooks(context.Background(), 10); err != nil {
		t.Fatalf("third attempt: %v", err)
	}
	third := repo.completed[len(repo.completed)-1].Result
	if third.Status != dnotification.WebhookDeadLetter || third.Attempts != 3 {
		t.Fatalf("third attempt result = %+v, want dead_letter/3", third)
	}
}

func TestDeliverWebhookConnectionErrorRetries(t *testing.T) {
	// A closed listener gives a deterministic connection error.
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()

	repo := &fakeRepo{claimed: []dnotification.WebhookDelivery{{
		ID: "d3", TenantID: "t1", EndpointID: "e1", EventType: "task.created",
		Payload: json.RawMessage(`{}`), MaxAttempts: 3, TargetURL: url, Secret: "s", EndpointActive: true,
	}}}
	svc := appnotification.NewService(repo, testPolicy(), fastWebhooks(3))
	if _, err := svc.DeliverDueWebhooks(context.Background(), 10); err != nil {
		t.Fatalf("DeliverDueWebhooks: %v", err)
	}
	if len(repo.completed) != 1 {
		t.Fatalf("completions = %+v, want 1", repo.completed)
	}
	res := repo.completed[0].Result
	if res.Status != dnotification.WebhookRetrying {
		t.Fatalf("status = %q, want retrying", res.Status)
	}
	if res.LastError == "" {
		t.Error("a transport failure must be recorded")
	}
}

func TestDeliverWebhookDisabledEndpointCancels(t *testing.T) {
	repo := &fakeRepo{claimed: []dnotification.WebhookDelivery{{
		ID: "d4", TenantID: "t1", EndpointID: "e1", EventType: "task.created",
		Payload: json.RawMessage(`{}`), MaxAttempts: 3, TargetURL: "https://unused.test",
		Secret: "s", EndpointActive: false,
	}}}
	svc := appnotification.NewService(repo, testPolicy(), fastWebhooks(3))
	if _, err := svc.DeliverDueWebhooks(context.Background(), 10); err != nil {
		t.Fatalf("DeliverDueWebhooks: %v", err)
	}
	if len(repo.completed) != 1 || repo.completed[0].Result.Status != dnotification.WebhookCancelled {
		t.Fatalf("completions = %+v, want one cancelled", repo.completed)
	}
}

func TestTestWebhookQueuesDelivery(t *testing.T) {
	repo := &fakeRepo{}
	svc := appnotification.NewService(repo, testPolicy(), fastWebhooks(3))
	ep, _, err := svc.CreateWebhook(agentCtx("tenant_admin"), "t1", appnotification.CreateWebhookInput{URL: "https://example.test/hook"})
	if err != nil {
		t.Fatalf("CreateWebhook: %v", err)
	}
	delivery, err := svc.TestWebhook(agentCtx("tenant_admin"), "t1", ep.ID)
	if err != nil {
		t.Fatalf("TestWebhook: %v", err)
	}
	if delivery.EventType != "webhook.test" || delivery.EndpointID != ep.ID {
		t.Fatalf("unexpected test delivery: %+v", delivery)
	}
	if len(repo.deliveries) != 1 {
		t.Fatalf("test delivery not persisted: %+v", repo.deliveries)
	}
	if _, err := svc.TestWebhook(agentCtx("tenant_admin"), "t1", "missing"); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

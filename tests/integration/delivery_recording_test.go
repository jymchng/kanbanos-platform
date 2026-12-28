package integration

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// PostgreSQL text columns reject invalid UTF-8 and NUL, so these tests need the
// real database: a fake repository accepts anything.

// webhookFixture registers an endpoint for "test.recording" events.
func webhookFixture(ctx context.Context, t *testing.T, store *postgres.Store, url string) (endpointID string) {
	t.Helper()
	endpointID = id.NewID()
	mustExec(ctx, t, store, `INSERT INTO webhook_endpoints (id, tenant_id, url, secret_hash, secret, events, active)
		VALUES ($1,$2,$3,'','s','["test.recording"]'::jsonb,true)`, endpointID, seedTenantID, url)
	t.Cleanup(func() {
		if _, err := store.Exec(context.Background(), `DELETE FROM webhook_endpoints WHERE id=$1`, endpointID); err != nil {
			t.Errorf("clean up webhook endpoint: %v", err)
		}
	})
	return endpointID
}

func enqueueTestWebhook(ctx context.Context, t *testing.T, svc *appnotification.Service) {
	t.Helper()
	if err := svc.EnqueueWebhookEvent(ctx, devent.Event{ID: id.NewID(), TenantID: seedTenantID,
		Type: "test.recording", AggregateType: "task", AggregateID: "x", Payload: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
}

func TestWebhookDeliveryIsRecordedOnceWhateverTheResponse(t *testing.T) {
	for _, c := range []struct{ name, body, stored string }{
		{"ascii", "ok", "ok"},
		{"utf-8 cut at the limit", strings.Repeat("a", 4095) + "é and more", strings.Repeat("a", 4095)},
		{"latin-1", "re\xe7u", "re\uFFFDu"},
		{"nul byte", "ok\x00", "ok"},
		{"binary", "\x89PNG\x00\xff", "\uFFFDPNG\uFFFD"},
	} {
		for _, status := range []int{http.StatusOK, http.StatusBadGateway} {
			t.Run(c.name+" "+http.StatusText(status), func(t *testing.T) {
				ctx, store := requireDatabase(t)
				var hits atomic.Int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					hits.Add(1)
					w.WriteHeader(status)
					_, _ = w.Write([]byte(c.body))
				}))
				defer srv.Close()
				endpoint := webhookFixture(ctx, t, store, srv.URL)
				svc := appnotification.NewService(postgres.NewNotificationRepo(store), nil, appnotification.WithHTTPClient(srv.Client()))
				enqueueTestWebhook(ctx, t, svc)
				enqueueTestWebhook(ctx, t, svc)

				for range 3 {
					if _, err := svc.DeliverDueWebhooks(ctx, 20); err != nil {
						t.Errorf("deliver: %v", err)
					}
					// Let the 2-minute lease of an unrecorded delivery run out.
					mustExec(ctx, t, store, `UPDATE webhook_deliveries SET next_attempt_at=now()-interval '1 second'
						WHERE endpoint_id=$1 AND status='delivering'`, endpoint)
				}

				want := "delivered"
				if status != http.StatusOK {
					want = "retrying" // the backoff keeps it from being due again
				}
				recorded := scalar[int](ctx, t, store, `SELECT count(*)::int FROM webhook_deliveries
					WHERE endpoint_id=$1 AND status=$2 AND attempts=1 AND response_status=$3 AND response_body=$4`,
					endpoint, want, status, c.stored)
				if hits.Load() != 2 || recorded != 2 {
					t.Errorf("receiver was called %d times and %d deliveries were recorded as %s; want 2 and 2", hits.Load(), recorded, want)
				}
			})
		}
	}
}

// brokenRecorder fails to record the first outcome.
type brokenRecorder struct {
	*postgres.NotificationRepo
	failed atomic.Bool
}

func (r *brokenRecorder) CompleteWebhookDelivery(ctx context.Context, deliveryID string, result appnotification.WebhookAttemptResult) error {
	if r.failed.CompareAndSwap(false, true) {
		return errors.New("cannot record")
	}
	return r.NotificationRepo.CompleteWebhookDelivery(ctx, deliveryID, result)
}

func TestUnrecordableWebhookDoesNotStopItsBatch(t *testing.T) {
	ctx, store := requireDatabase(t)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	endpoint := webhookFixture(ctx, t, store, srv.URL)
	svc := appnotification.NewService(&brokenRecorder{NotificationRepo: postgres.NewNotificationRepo(store)}, nil,
		appnotification.WithHTTPClient(srv.Client()))
	for range 3 {
		enqueueTestWebhook(ctx, t, svc)
	}
	n, err := svc.DeliverDueWebhooks(ctx, 20)
	if n != 2 || err == nil {
		t.Errorf("DeliverDueWebhooks = %d, %v; want 2 and the recording error", n, err)
	}
	if got := scalar[int](ctx, t, store, `SELECT count(*)::int FROM webhook_deliveries WHERE endpoint_id=$1 AND status='delivered'`, endpoint); got != 2 {
		t.Errorf("delivered = %d, want 2", got)
	}
}

func TestDeliveryRepositoriesReportTheDatabaseError(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewNotificationRepo(store)
	missing := id.NewID()
	webhook := func(text string) error {
		return repo.CompleteWebhookDelivery(ctx, missing, appnotification.WebhookAttemptResult{Status: dnotification.WebhookDelivered, LastError: text})
	}
	email := func(text string) error {
		return repo.CompleteEmailDelivery(ctx, missing, appnotification.EmailAttemptResult{Status: dnotification.EmailDelivered, LastError: text})
	}
	for name, complete := range map[string]func(string) error{"webhook": webhook, "email": email} {
		if err := complete("\x00"); !apperrors.Is(err, apperrors.CodeInternal) {
			t.Errorf("%s: rejected text reported as %v, want the database error", name, err)
		}
		if err := complete(""); !apperrors.Is(err, apperrors.CodeNotFound) {
			t.Errorf("%s: missing delivery reported as %v, want not found", name, err)
		}
	}
}

// An SMTP server may put any bytes in its error reply.
func TestEmailFailureIsRecordedWhateverTheError(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo := postgres.NewNotificationRepo(store)
	deliveryID := id.NewID()
	now := time.Now()
	if err := repo.CreateEmailDeliveries(ctx, []dnotification.EmailDelivery{{ID: deliveryID, TenantID: seedTenantID,
		RecipientID: seedHumanID, ToAddress: "a@example.test", Status: dnotification.EmailPending, MaxAttempts: 3,
		NextAttemptAt: now.Add(-time.Second), CreatedAt: now, UpdatedAt: now}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM email_deliveries WHERE id=$1`, deliveryID)
	})
	svc := appnotification.NewService(repo, policytest.AllowAll{}, appnotification.WithEmailSender(refusingSender{}))
	if _, err := svc.DeliverDueEmails(ctx, 20); err != nil {
		t.Errorf("deliver: %v", err)
	}
	if got := scalar[string](ctx, t, store, `SELECT status||' '||attempts||' '||last_error FROM email_deliveries WHERE id=$1`, deliveryID); got != "retrying 1 bo\uFFFDte pleine" {
		t.Errorf("recorded %q", got)
	}
}

type refusingSender struct{}

func (refusingSender) Send(context.Context, appnotification.EmailMessage) error {
	return errors.New("bo\xeete pleine")
}

func TestMentionInLongNonASCIICommentIsStored(t *testing.T) {
	ctx, store := requireDatabase(t)
	svc := appnotification.NewService(postgres.NewNotificationRepo(store), policytest.AllowAll{})
	for name, tail := range map[string]string{"two-byte": "é", "four-byte": "😀"} {
		t.Run(name, func(t *testing.T) {
			taskID := id.NewID()
			cleanupTask(t, ctx, store, taskID)
			err := svc.DispatchEvent(ctx, map[string]any{"mentions": []any{seedHumanID}, "body": "@ana " + strings.Repeat(tail, 100)},
				seedTenantID, "comment.created", "task", taskID)
			if err != nil {
				t.Errorf("dispatch: %v", err)
			}
			if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM notifications WHERE resource_id=$1`, taskID); n != 1 {
				t.Errorf("mention notifications = %d, want 1", n)
			}
		})
	}
}

package notification

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
)

// claimLease is what the claim queries set; see webhook_repo.go.
const claimLease = 2 * time.Minute

// recorder hands out one batch and keeps the recorded outcomes. Synctest fails
// a test that leaves a goroutine behind, so these tests also cover leaks.
type recorder struct {
	Repository
	webhooks []dnotification.WebhookDelivery
	emails   []dnotification.EmailDelivery

	mu       sync.Mutex
	recorded map[string]string // id -> status
}

func (r *recorder) ClaimWebhookDeliveries(context.Context, time.Time, int) ([]dnotification.WebhookDelivery, error) {
	return r.webhooks, nil
}

func (r *recorder) ClaimEmailDeliveries(context.Context, time.Time, int) ([]dnotification.EmailDelivery, error) {
	return r.emails, nil
}

func (r *recorder) CompleteWebhookDelivery(ctx context.Context, id string, result WebhookAttemptResult) error {
	return r.record(ctx, id, string(result.Status))
}

func (r *recorder) CompleteEmailDelivery(ctx context.Context, id string, result EmailAttemptResult) error {
	return r.record(ctx, id, string(result.Status))
}

func (r *recorder) record(ctx context.Context, id, status string) error {
	if ctx.Err() != nil {
		return ctx.Err() // as the database driver does
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.recorded == nil {
		r.recorded = map[string]string{}
	}
	r.recorded[id] = status
	return nil
}

func webhookBatch(n int) []dnotification.WebhookDelivery {
	out := make([]dnotification.WebhookDelivery, n)
	for i := range out {
		out[i] = dnotification.WebhookDelivery{ID: string(rune('a' + i)), TargetURL: "https://receiver.test", EndpointActive: true, MaxAttempts: 8}
	}
	return out
}

// receiver answers 200 after delay and counts the requests in flight.
type receiver struct {
	delay time.Duration

	mu            sync.Mutex
	inFlight, max int
	started       int
}

func (r *receiver) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.started++
	r.inFlight++
	r.max = max(r.max, r.inFlight)
	r.mu.Unlock()
	defer func() { r.mu.Lock(); r.inFlight--; r.mu.Unlock() }()
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-time.After(r.delay):
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	}
}

func (r *receiver) option() Option { return WithHTTPClient(&http.Client{Transport: r}) }

func TestBatchIsSentWithBoundedConcurrencyInsideItsLease(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &recorder{webhooks: webhookBatch(20)}
		slow := &receiver{delay: DefaultWebhookConfig().HTTPTimeout}
		start := time.Now()
		n, err := NewService(repo, policytest.AllowAll{}, slow.option()).DeliverDueWebhooks(context.Background(), 20)
		if n != 20 || err != nil || len(repo.recorded) != 20 {
			t.Errorf("delivered %d (%v), recorded %d; want 20", n, err, len(repo.recorded))
		}
		if slow.max != webhookConcurrency {
			t.Errorf("requests at once = %d, want %d", slow.max, webhookConcurrency)
		}
		if took := time.Since(start); took != 30*time.Second {
			t.Errorf("batch took %v, want 30s", took)
		}
	})
}

type hangingSender struct{}

func (hangingSender) Send(ctx context.Context, _ EmailMessage) error {
	<-ctx.Done()
	return ctx.Err()
}

// SMTP_TIMEOUT is configurable, so the timeout of one send does not keep a
// batch inside its lease. A send cut off by the limit counts as an attempt.
func TestBatchLimitEndsBeforeTheLeaseAndIsRecorded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &recorder{emails: []dnotification.EmailDelivery{{ID: "a", MaxAttempts: 5}, {ID: "b", MaxAttempts: 5}}}
		start := time.Now()
		if _, err := NewService(repo, policytest.AllowAll{}, WithEmailSender(hangingSender{})).DeliverDueEmails(context.Background(), 20); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took+deliveryRecordTimeout >= claimLease {
			t.Errorf("batch took %v, too close to the %v lease", took, claimLease)
		}
		if repo.recorded["a"] != "retrying" || repo.recorded["b"] != "retrying" {
			t.Errorf("recorded = %v, want both retrying", repo.recorded)
		}
	})
}

func TestShutdownFinishesDeliveriesInFlightAndStartsNoMore(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &recorder{webhooks: webhookBatch(20)}
		slow := &receiver{delay: 3 * time.Second}
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(time.Second, cancel)
		n, err := NewService(repo, policytest.AllowAll{}, slow.option()).DeliverDueWebhooks(ctx, 20)
		if n != webhookConcurrency || err != nil || slow.started != webhookConcurrency {
			t.Errorf("delivered %d of %d started (%v), want %d", n, slow.started, err, webhookConcurrency)
		}
		for id, status := range repo.recorded {
			if status != "delivered" {
				t.Errorf("delivery %s recorded as %s", id, status)
			}
		}
	})
}

func TestShutdownCutsOffHangingDeliveriesWithoutCountingAnAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		repo := &recorder{webhooks: webhookBatch(2), emails: []dnotification.EmailDelivery{{ID: "mail", MaxAttempts: 1}}}
		svc := NewService(repo, policytest.AllowAll{}, (&receiver{delay: time.Hour}).option(), WithEmailSender(hangingSender{}))
		for name, deliver := range map[string]func(context.Context, int) (int, error){
			"webhook": svc.DeliverDueWebhooks, "email": svc.DeliverDueEmails,
		} {
			ctx, cancel := context.WithCancel(context.Background())
			start := time.Now()
			time.AfterFunc(time.Second, cancel)
			_, err := deliver(ctx, 20)
			if took := time.Since(start); took != time.Second+deliveryStopGrace {
				t.Errorf("%s: stopped after %v, want the grace period of %v after the signal", name, took, deliveryStopGrace)
			}
			if !errors.Is(err, errDeliveryStopped) {
				t.Errorf("%s: error = %v", name, err)
			}
		}
		if len(repo.recorded) != 0 {
			t.Errorf("recorded = %v, want nothing", repo.recorded)
		}
	})
}

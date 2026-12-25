package integration

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
)

// Two workers, each with its own connection pool, drain one queue at the same
// time. The leases are longer than the test, so every delivery is sent once.
func TestConcurrentWorkersSendEachWebhookOnce(t *testing.T) {
	ctx, store := requireDatabase(t)
	_, second := requireDatabase(t)
	var mu sync.Mutex
	sent := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		time.Sleep(20 * time.Millisecond) // keep both workers busy together
		mu.Lock()
		defer mu.Unlock()
		sent[r.Header.Get("X-KanbanOS-Delivery")]++
	}))
	defer srv.Close()
	endpoint := webhookFixture(ctx, t, store, srv.URL)
	service := func(s *postgres.Store) *appnotification.Service {
		return appnotification.NewService(postgres.NewNotificationRepo(s), nil, appnotification.WithHTTPClient(srv.Client()))
	}
	const total = 100
	for range total {
		enqueueTestWebhook(ctx, t, service(store))
	}
	var workers sync.WaitGroup
	delivered := make([]int, 2)
	for i, s := range []*postgres.Store{store, second} {
		workers.Go(func() {
			for {
				n, err := service(s).DeliverDueWebhooks(ctx, 20)
				if err != nil {
					t.Errorf("worker %d: %v", i, err)
				}
				if n == 0 {
					return
				}
				delivered[i] += n
			}
		})
	}
	workers.Wait()
	if len(sent) != total {
		t.Errorf("distinct deliveries received = %d, want %d", len(sent), total)
	}
	for deliveryID, n := range sent {
		if n != 1 {
			t.Errorf("delivery %s was sent %d times", deliveryID, n)
		}
	}
	if delivered[0] == 0 || delivered[1] == 0 {
		t.Errorf("deliveries per worker = %v, want both to take part", delivered)
	}
	if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM webhook_deliveries WHERE endpoint_id=$1 AND status='delivered' AND attempts=1`, endpoint); n != total {
		t.Errorf("recorded as delivered = %d, want %d", n, total)
	}
}

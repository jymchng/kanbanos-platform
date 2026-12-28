package integration

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// storedDeliveries adds count deliveries per queue, state and age to a rule and
// an endpoint of the test, and returns how to list the ones that are left.
func storedDeliveries(rule *alertRule, endpoint string, count int, states, ages []string) (left func(queue string) string) {
	rule.t.Helper()
	columns := map[string]string{
		"email_deliveries":            `recipient_id, to_address, event_type, subject, text_body, html_body) SELECT $1, 'a@example.com', 'x', '', $1::text, ''`,
		"webhook_deliveries":          `endpoint_id, event_type) SELECT $1, 'x'`,
		"automation_alert_deliveries": `automation_id, channel, alert) SELECT $1, 'in_app', '{"kind":"failed"}'`,
	}
	key := map[string]string{"email_deliveries": "recipient_id", "webhook_deliveries": "endpoint_id", "automation_alert_deliveries": "automation_id"}
	owner := map[string]string{"email_deliveries": rule.id, "webhook_deliveries": endpoint, "automation_alert_deliveries": rule.id}
	for _, queue := range postgres.DeliveryQueues {
		into, values, _ := strings.Cut(columns[queue], ") SELECT ")
		mustExec(rule.ctx, rule.t, rule.store, `INSERT INTO `+queue+` (id, tenant_id, status, next_attempt_at, `+into+`)
			SELECT gen_random_uuid(), $2, status, now() - age::interval, `+strings.ReplaceAll(values, "$1", "$1::uuid")+`
			FROM unnest($3::text[]) status, unnest($4::text[]) age, generate_series(1, $5)`, owner[queue], seedTenantID, states, ages, count)
	}
	return func(queue string) string {
		return scalar[string](rule.ctx, rule.t, rule.store, `SELECT COALESCE(string_agg(line, ', ' ORDER BY line), '') FROM (
			SELECT concat(status, ' ', extract(day FROM now()-next_attempt_at), 'd x', count(*)) line FROM `+queue+` WHERE `+key[queue]+`=$1 GROUP BY status, extract(day FROM now()-next_attempt_at)) s`, owner[queue])
	}
}

func TestOldFinishedDeliveriesAreDeleted(t *testing.T) {
	rule := newAlertRule(t, fmt.Sprintf(`{"alert_channels":["in_app"],"alert_recipients":[%q]}`, seedAdminID))
	endpoint := alertEndpoint(rule.ctx, t, rule.store)
	rule.run()
	states := []string{"pending", "retrying", "delivering", "delivered", "dead_letter", "cancelled"}
	left := storedDeliveries(rule, endpoint, 2, states, []string{"89 days 1 hour", "90 days 1 hour"})
	// The run history shows a given-up alert until its row is deleted.
	mustExec(rule.ctx, t, rule.store, `UPDATE automation_alert_deliveries SET run_id=(SELECT id FROM automation_runs WHERE automation_id=$1)
		WHERE automation_id=$1 AND status='dead_letter'`, rule.id)
	mustExec(rule.ctx, t, rule.store, `DELETE FROM automation_alert_deliveries WHERE automation_id=$1 AND next_attempt_at > now()-interval '1 day'`, rule.id)
	if n := strings.Count(rule.undelivered(), "failed by"); n != 4 {
		t.Fatalf("undelivered alerts before = %d, want 4", n)
	}

	repo := postgres.NewNotificationRepo(rule.store)
	before := time.Now().Add(-90 * 24 * time.Hour)
	for _, queue := range postgres.DeliveryQueues {
		for {
			n, err := repo.PruneDeliveries(rule.ctx, queue, before, 4)
			if err != nil || n > 4 {
				t.Fatalf("%s: deleted %d, %v; want at most 4", queue, n, err)
			}
			if n == 0 {
				break
			}
		}
		want := "cancelled 89d x2, dead_letter 89d x2, delivered 89d x2, delivering 89d x2, delivering 90d x2, pending 89d x2, pending 90d x2, retrying 89d x2, retrying 90d x2"
		if got := left(queue); got != want {
			t.Errorf("%s:\n got %s\nwant %s", queue, got, want)
		}
	}
	if n := strings.Count(rule.undelivered(), "failed by"); n != 2 {
		t.Errorf("undelivered alerts in the run history = %d, want the 2 newer ones", n)
	}
	items, total, err := repo.ListWebhookDeliveries(rule.ctx, seedTenantID, endpoint, pagination.PageRequest{Limit: 50})
	if err != nil || total != 18 || len(items) != 18 {
		t.Errorf("webhook deliveries = %d of %d, %v; want 18", len(items), total, err)
	}
}

func TestTwoWorkersDeleteDifferentDeliveries(t *testing.T) {
	rule := newAlertRule(t, `{}`)
	left := storedDeliveries(rule, alertEndpoint(rule.ctx, t, rule.store), 300, []string{"delivered"}, []string{"91 days"})
	repo := postgres.NewNotificationRepo(rule.store)
	before := time.Now().Add(-90 * 24 * time.Hour)
	for _, queue := range postgres.DeliveryQueues {
		// The first worker holds its batch while the second one runs.
		err := repo.InTx(rule.ctx, func(first context.Context) error {
			if n, err := repo.PruneDeliveries(first, queue, before, 100); n != 100 || err != nil {
				t.Errorf("%s: first worker deleted %d, %v; want 100", queue, n, err)
			}
			second, cancel := context.WithTimeout(rule.ctx, 10*time.Second)
			defer cancel()
			if n, err := repo.PruneDeliveries(second, queue, before, 1000); n != 200 || err != nil {
				t.Errorf("%s: second worker deleted %d, %v; want the other 200 without waiting", queue, n, err)
			}
			return nil
		})
		if err != nil {
			t.Error(err)
		}
		if got := left(queue); got != "" {
			t.Errorf("%s: left %s", queue, got)
		}
	}
}

func TestWorkerRefusesAnInvalidDeliveryRetention(t *testing.T) {
	ctx, _ := requireDatabase(t)
	cmd := exec.CommandContext(ctx, buildWorker(ctx, t))
	cmd.Env = append(os.Environ(), "DATABASE_URL="+databaseURL(t), "DELIVERY_RETENTION=90d")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "invalid DELIVERY_RETENTION") || !strings.Contains(string(out), "2160h") {
		t.Errorf("worker = %v, want it to stop and say how to write the value:\n%s", err, out)
	}
}

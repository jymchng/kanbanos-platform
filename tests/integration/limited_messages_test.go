package integration

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	httpserver "github.com/kanbanos/platform/internal/transport/http"
	hubws "github.com/kanbanos/platform/internal/transport/websocket"
)

// coveredMessages are the messages about cards. TestReadPaths calls those that
// answer a request; TestLimitedLiveMessages covers the socket and the streams,
// and TestLimitedMessagesOfTheWorker the entries of the worker.
var coveredMessages = []string{
	"GET /inbox", "GET /inbox/counts", "GET /inbox/groups", "GET /notifications", "GET /agent/events", "GET /agent/executions",
	"GET /agent/presence", "GET /automations/{id}/runs", "GET /automations/{id}/runs/{runId}",
	"GET /email/deliveries", "GET /email/deliveries/{id}",
	"GET /agent/subscriptions", "GET /agent/subscriptions/{id}", "tool list_agent_subscriptions", "tool get_agent_subscription",
	"tool list_agent_presence",
	"tool list_inbox", "tool get_inbox_counts", "tool list_agent_events",
	"GET /ws", "GET /inbox/stream", "GET /agent/events/stream",
	"worker: email", "worker: digests", "worker: agent push",
}

// messageRig is a person with one project, a card in it and one outside it.
type messageRig struct {
	*destinations
	policy      *apppolicy.Service
	as          context.Context
	reader      string
	own, hidden *dtask.Task
	missing     string
}

func newMessageRig(t *testing.T) *messageRig {
	d := newDestinations(t)
	r := &messageRig{destinations: d, policy: apppolicy.NewService(postgres.NewPolicyRepo(d.store)),
		own: d.card(t, "", d.second), hidden: d.card(t, "", d.website), missing: id.NewID()}
	r.as = d.as(t, [3]string{"hierarchy_node", projectNode, "member"})
	idn, _ := appctx.IdentityFrom(r.as)
	r.reader = idn.ID
	t.Cleanup(func() {
		r.limit(t, false)
		for _, query := range []string{
			`DELETE FROM notifications WHERE recipient_id=$1`, `DELETE FROM email_deliveries WHERE recipient_id=$1`,
			`DELETE FROM agent_event_subscriptions WHERE identity_id=$1`,
		} {
			_, _ = d.store.Exec(context.Background(), query, r.reader)
		}
		_, _ = d.store.Exec(context.Background(), `DELETE FROM domain_events WHERE aggregate_id = ANY($1)`,
			[]string{r.own.ID, r.hidden.ID, d.website, websiteNode, projectNode, r.reader})
	})
	return r
}

func (r *messageRig) limit(t *testing.T, on bool) {
	mustExec(context.Background(), t, r.store, `UPDATE tenants SET limit_reading=$2 WHERE id=$1`, seedTenantID, on)
}

func (r *messageRig) notify(t *testing.T, resourceType, resourceID string) string {
	t.Helper()
	n := &dnotification.Notification{ID: id.NewID(), TenantID: seedTenantID, RecipientID: r.reader, Channel: dnotification.ChannelInApp,
		Type: dnotification.EventAssigned, Title: "Task assigned to you", ResourceType: resourceType, ResourceID: resourceID, CreatedAt: time.Now()}
	if err := postgres.NewNotificationRepo(r.store).CreateNotification(r.ctx, n); err != nil {
		t.Fatal(err)
	}
	return n.ID
}

func (r *messageRig) grant(t *testing.T, board string) {
	t.Helper()
	mustExec(r.ctx, t, r.store, `INSERT INTO memberships (id, tenant_id, identity_id, resource_type, resource_id, role_keys)
		VALUES ($1,$2,$3,'board',$4,'["viewer"]')`, id.NewID(), seedTenantID, r.reader, board)
}

// sameRefusal checks that a hidden record is refused like a missing one.
func sameRefusal(t *testing.T, what string, hidden, missing error, hiddenID, missingID string) {
	t.Helper()
	if hidden == nil || missing == nil || apperrors.CodeOf(hidden) != apperrors.CodeOf(missing) ||
		strings.ReplaceAll(hidden.Error(), hiddenID, "") != strings.ReplaceAll(missing.Error(), missingID, "") {
		t.Errorf("%s: hidden = %v, missing = %v", what, hidden, missing)
	}
}

func TestLimitedInbox(t *testing.T) {
	r := newMessageRig(t)
	inbox := appnotification.NewService(postgres.NewNotificationRepo(r.store), r.policy)
	shown := []string{
		r.notify(t, "task", r.own.ID), r.notify(t, "board", r.second), r.notify(t, "hierarchy_node", projectNode),
		r.notify(t, "automation", id.NewID()), r.notify(t, "", ""),
	}
	secret := r.notify(t, "task", r.hidden.ID)
	for _, about := range [][2]string{{"board", r.website}, {"hierarchy_node", websiteNode}, {"task", r.missing}, {"task", "no id"}, {"novelty", r.own.ID}} {
		r.notify(t, about[0], about[1])
	}
	const all, groups = 11, 10 // one is about nothing
	check := func(when string, want, wantGroups int) {
		t.Helper()
		page, err := inbox.List(r.as, seedTenantID, r.reader, dnotification.InboxFilter{}, pagination.PageRequest{})
		if err != nil || int(page.Total) != want || len(page.Items) != want {
			t.Errorf("%s: list = %d of %d, %v, want %d", when, len(page.Items), page.Total, err, want)
		}
		if want == len(shown) {
			for _, n := range page.Items {
				if !slices.Contains(shown, n.ID) {
					t.Errorf("%s: shows %s/%s", when, n.ResourceType, n.ResourceID)
				}
			}
		}
		counts, err := inbox.Counts(r.as, seedTenantID, r.reader)
		if err != nil || int(counts.Total) != want || int(counts.Unread) != want || int(counts.Assigned) != want {
			t.Errorf("%s: counts = %+v, %v, want %d", when, counts, err, want)
		}
		byResource, err := inbox.Groups(r.as, seedTenantID, r.reader)
		if err != nil || len(byResource) != wantGroups {
			t.Errorf("%s: %d groups, %v, want %d", when, len(byResource), err, wantGroups)
		}
		since, err := inbox.Since(r.as, seedTenantID, r.reader, time.Now().Add(-time.Hour), 0)
		if err != nil || len(since) != want {
			t.Errorf("%s: since = %d, %v, want %d", when, len(since), err, want)
		}
	}
	check("off", all, groups)
	r.limit(t, true)
	check("on", len(shown), len(shown)-1)

	repo, seeded := postgres.NewNotificationRepo(r.store), dpolicy.ReadScope{Workspaces: []string{seedWorkspaceID}}
	for tenantID, want := range map[string]bool{seedTenantID: true, id.NewID(): false} {
		if ok, err := repo.ReadableResource(r.ctx, tenantID, seeded, "task", r.own.ID); ok != want || err != nil {
			t.Errorf("tenant %s may read the card = %v, %v, want %v", tenantID, ok, err, want)
		}
	}

	sameRefusal(t, "mark read", inbox.MarkRead(r.as, seedTenantID, r.reader, secret),
		inbox.MarkRead(r.as, seedTenantID, r.reader, r.missing), secret, r.missing)
	if n, err := inbox.MarkGroupRead(r.as, seedTenantID, r.reader, "task", r.hidden.ID); n != 0 || err != nil {
		t.Errorf("mark the group of a hidden card = %d, %v", n, err)
	}
	if n, err := inbox.MarkAllRead(r.as, seedTenantID, r.reader); int(n) != len(shown) || err != nil {
		t.Errorf("mark all read = %d, %v, want %d", n, err, len(shown))
	}
	if unread := scalar[int](r.ctx, t, r.store, `SELECT count(*)::int FROM notifications WHERE recipient_id=$1 AND NOT read`, r.reader); unread != all-len(shown) {
		t.Errorf("%d notifications are unread, want the %d hidden ones", unread, all-len(shown))
	}
}

func TestLimitedAgentEvents(t *testing.T) {
	r := newMessageRig(t)
	repo := postgres.NewAgentEventRepo(r.store)
	events := appagentevents.NewService(repo, r.policy)
	execution := func(task string) string {
		executionID := id.NewID()
		mustExec(r.ctx, t, r.store, `INSERT INTO agent_executions (id, tenant_id, agent_id, task_id) VALUES ($1,$2,$3,$4)`,
			executionID, seedTenantID, seedAgentID, task)
		t.Cleanup(func() {
			_, _ = r.store.Exec(context.Background(), `DELETE FROM agent_executions WHERE id=$1`, executionID)
		})
		return executionID
	}
	sub, err := events.Create(r.as, seedTenantID, appagentevents.CreateInput{Name: "all"})
	if err != nil {
		t.Fatal(err)
	}
	seq := sub.Cursor
	emit := func(kind, aggregate, aggregateID string, payload any) int64 {
		t.Helper()
		seq++
		raw, _ := json.Marshal(payload)
		if n, err := repo.FanOut(r.ctx, devent.Event{ID: id.NewID(), Seq: seq, TenantID: seedTenantID, Type: kind,
			AggregateType: aggregate, AggregateID: aggregateID, Payload: raw, OccurredAt: time.Now()}); err != nil || n == 0 {
			t.Fatalf("fan out %s: %d, %v", kind, n, err)
		}
		return seq
	}
	own, hidden := execution(r.own.ID), execution(r.hidden.ID)
	shown := []int64{
		emit("task.updated", "task", r.own.ID, nil),
		emit("agent.execution.started", "agent_execution", own, nil),
		emit("board.updated", "board", r.second, nil),
		emit("hierarchy.node.moved", "hierarchy_node", projectNode, nil),
		emit("agent.presence", "agent", seedAgentID, map[string]any{"task_ids": []string{r.hidden.ID, r.own.ID, "free text"}, "status": "busy"}),
	}
	for _, about := range [][2]string{{"task", r.hidden.ID}, {"task", r.missing}, {"agent_execution", hidden}, {"board", r.website}, {"hierarchy_node", websiteNode}} {
		emit("some.event", about[0], about[1], nil)
	}
	const all = 10
	target := appagentevents.PushTarget{SubscriptionID: sub.ID, TenantID: seedTenantID, IdentityID: r.reader}
	check := func(when string, want int, taskIDs string) {
		t.Helper()
		page, err := events.Events(r.as, seedTenantID, sub.ID, -1, want)
		if err != nil || len(page.Events) != want || page.HasMore {
			t.Fatalf("%s: %d events, more = %v, %v, want %d", when, len(page.Events), page.HasMore, err, want)
		}
		var got struct {
			TaskIDs json.RawMessage `json:"task_ids"`
			Status  string
		}
		if err := json.Unmarshal(page.Events[4].Payload, &got); err != nil || strings.ReplaceAll(string(got.TaskIDs), " ", "") != taskIDs || got.Status != "busy" {
			t.Errorf("%s: presence = %s, %v, want %s", when, page.Events[4].Payload, err, taskIDs)
		}
		stats, err := events.Get(r.as, seedTenantID, sub.ID)
		if err != nil || int(stats.PendingDeliveries) != want || int(stats.LagEvents) != want {
			t.Errorf("%s: subscription = %+v, %v, want %d pending", when, stats, err, want)
		}
		list, err := events.List(r.as, seedTenantID, pagination.PageRequest{})
		if err != nil || len(list.Items) != 1 || int(list.Items[0].PendingDeliveries) != want {
			t.Errorf("%s: subscriptions = %+v, %v, want %d pending", when, list.Items, err, want)
		}
		scope, err := r.policy.ReadScope(r.as, seedTenantID)
		if err != nil {
			t.Fatal(err)
		}
		mustExec(r.ctx, t, r.store, `UPDATE domain_events SET published_at=now() WHERE published_at IS NULL AND tenant_id=$1`, seedTenantID)
		push, err := repo.PendingPushes(r.ctx, target, scope, nil, 100)
		if err != nil || len(push) != want {
			t.Errorf("%s: %d events to push, %v, want %d", when, len(push), err, want)
		}
	}
	check("off", all, fmt.Sprintf(`["%s","%s","freetext"]`, r.hidden.ID, r.own.ID))
	r.limit(t, true)
	check("on", len(shown), fmt.Sprintf(`["%s"]`, r.own.ID))

	page, err := events.Events(r.as, seedTenantID, sub.ID, -1, 2)
	if err != nil || len(page.Events) != 2 || !page.HasMore || page.NextCursor != shown[1] {
		t.Errorf("first page = %+v, %v", page, err)
	}
	delivery := scalar[string](r.ctx, t, r.store, `SELECT id::text FROM agent_event_deliveries WHERE subscription_id=$1 AND aggregate_id=$2`, sub.ID, r.hidden.ID)
	_, refused := events.Ack(r.as, seedTenantID, delivery)
	_, gone := events.Ack(r.as, seedTenantID, r.missing)
	sameRefusal(t, "acknowledge", refused, gone, delivery, r.missing)
	if _, err := events.Ack(r.as, seedTenantID, page.Events[0].ID); err != nil {
		t.Errorf("acknowledge a visible event: %v", err)
	}
	// A filter must not tell whether a hidden record exists.
	for what, input := range map[string][2]appagentevents.CreateInput{
		"card":  {{TaskID: r.hidden.ID}, {TaskID: r.missing}},
		"board": {{BoardID: r.website}, {BoardID: r.missing}},
	} {
		_, refused := events.Create(r.as, seedTenantID, input[0])
		_, gone := events.Create(r.as, seedTenantID, input[1])
		sameRefusal(t, "subscribe to a "+what, refused, gone, "", "")
	}
	if _, err := events.Update(r.as, seedTenantID, sub.ID, appagentevents.UpdateInput{TaskID: &r.hidden.ID}); apperrors.CodeOf(err) != apperrors.CodeValidation {
		t.Errorf("filter by a hidden card: %v", err)
	}
	if _, err := events.Update(r.as, seedTenantID, sub.ID, appagentevents.UpdateInput{TaskID: &r.own.ID}); err != nil {
		t.Errorf("filter by a visible card: %v", err)
	}

	// Executions and presence.
	agents := appagent.NewService(postgres.NewAgentRepo(r.store), nil, nil, nil, r.policy, nil, nil)
	for task, want := range map[string]int{r.own.ID: 1, r.hidden.ID: 0} {
		page, err := agents.ListExecutions(r.as, seedTenantID, appagent.ExecutionFilter{TaskID: task}, pagination.PageRequest{})
		if err != nil || int(page.Total) != want || len(page.Items) != want {
			t.Errorf("executions = %d of %d, %v, want %d", len(page.Items), page.Total, err, want)
		}
	}
	mustExec(r.ctx, t, r.store, `INSERT INTO agent_presence (agent_id, tenant_id, status, task_ids, last_seen_at)
		VALUES ($1,$2,'busy',jsonb_build_array($3::text,$4::text),now()) ON CONFLICT (agent_id) DO UPDATE SET task_ids=EXCLUDED.task_ids, last_seen_at=now()`,
		seedAgentID, seedTenantID, r.hidden.ID, r.own.ID)
	t.Cleanup(func() {
		_, _ = r.store.Exec(context.Background(), `DELETE FROM agent_presence WHERE agent_id=$1`, seedAgentID)
	})
	presence, err := agents.ListActivePresence(r.as, seedTenantID, 0, nil, pagination.PageRequest{})
	// Agents of other tests can still be present.
	i := slices.IndexFunc(presence.Items, func(p dagent.Presence) bool { return p.AgentID == seedAgentID })
	if err != nil || i < 0 || !slices.Equal(presence.Items[i].TaskIDs, []string{r.own.ID}) {
		t.Errorf("presence = %+v, %v", presence.Items, err)
	}
}

func TestLimitedAutomationRuns(t *testing.T) {
	r := newMessageRig(t)
	runs := appautomation.NewService(postgres.NewAutomationRepo(r.store), r.policy, nil)
	ruleID := id.NewID()
	mustExec(r.ctx, t, r.store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, created_by)
		VALUES ($1::uuid,$2,$1::text,'Limited','{"type":"task_created"}','test')`, ruleID, seedTenantID)
	t.Cleanup(func() {
		_, _ = r.store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, ruleID)
	})
	run := func(task any) string {
		runID := id.NewID()
		mustExec(r.ctx, t, r.store, `INSERT INTO automation_runs (id, tenant_id, automation_id, trigger_event, task_id) VALUES ($1,$2,$3,'x',$4)`,
			runID, seedTenantID, ruleID, task)
		return runID
	}
	own, hidden, about := run(r.own.ID), run(r.hidden.ID), run(nil)
	count := func(when string, want int) {
		t.Helper()
		page, err := runs.ListRuns(r.as, seedTenantID, ruleID, dautomation.RunFilter{}, pagination.PageRequest{})
		if err != nil || int(page.Total) != want || len(page.Items) != want {
			t.Errorf("%s: %d runs of %d, %v, want %d", when, len(page.Items), page.Total, err, want)
		}
	}
	count("off", 3)
	r.limit(t, true)
	count("on", 2)
	for _, runID := range []string{own, about} {
		if _, err := runs.GetRun(r.as, seedTenantID, ruleID, runID); err != nil {
			t.Errorf("visible run: %v", err)
		}
	}
	_, refused := runs.GetRun(r.as, seedTenantID, ruleID, hidden)
	_, gone := runs.GetRun(r.as, seedTenantID, ruleID, r.missing)
	sameRefusal(t, "run", refused, gone, hidden, r.missing)
}

// outbox is an EmailSender that keeps what it sends.
type outbox struct{ subjects []string }

func (o *outbox) Send(_ context.Context, m appnotification.EmailMessage) error {
	o.subjects = append(o.subjects, m.Subject)
	return nil
}

func TestLimitedMessagesOfTheWorker(t *testing.T) {
	r := newMessageRig(t)
	repo, sent := postgres.NewNotificationRepo(r.store), &outbox{}
	worker := appnotification.NewService(repo, r.policy, appnotification.WithEmailSender(sent),
		appnotification.WithEmailConfig(appnotification.EmailConfig{Host: "mail.test", From: "board@mail.test"}),
		appnotification.WithEmailResolver(func(context.Context, string, string) (string, error) { return "reader@mail.test", nil }))
	mustExec(r.ctx, t, r.store, `DELETE FROM email_deliveries WHERE status IN ('pending','retrying')`)
	mustExec(r.ctx, t, r.store, `INSERT INTO notification_rules (id, tenant_id, owner_id, event_types, channels, enabled) VALUES ($1,$2,$3,'[]','["in_app","email"]',true)`,
		id.NewID(), seedTenantID, r.reader)
	t.Cleanup(func() {
		_, _ = r.store.Exec(context.Background(), `DELETE FROM notification_rules WHERE owner_id=$1`, r.reader)
	})
	// The worker has no identity in its context.
	assign := func(card *dtask.Task) {
		t.Helper()
		if err := worker.DispatchEvent(r.ctx, map[string]any{"assignee_ids": []string{r.reader}, "title": "secret title"}, seedTenantID, "task.assigned", "task", card.ID); err != nil {
			t.Fatal(err)
		}
	}
	deliver := func(when string, want int) {
		t.Helper()
		sent.subjects = nil
		if _, err := worker.DeliverDueEmails(r.ctx, 100); err != nil || len(sent.subjects) != want {
			t.Errorf("%s: sent %d emails, %v, want %d", when, len(sent.subjects), err, want)
		}
	}
	list := func(when string, want int) []dnotification.EmailDelivery {
		t.Helper()
		page, err := worker.ListEmailDeliveries(r.as, seedTenantID, r.reader, pagination.PageRequest{})
		if err != nil || int(page.Total) != want || len(page.Items) != want {
			t.Errorf("%s: %d emails of %d, %v, want %d", when, len(page.Items), page.Total, err, want)
		}
		return page.Items
	}
	assign(r.own)
	assign(r.hidden)
	deliver("off", 2)
	list("off", 2)

	r.limit(t, true)
	assign(r.own)
	assign(r.hidden)
	deliver("on", 1)
	deliver("a cancelled email", 0)
	list("on", 2) // both about the own card
	email := scalar[string](r.ctx, t, r.store, `SELECT id::text FROM email_deliveries WHERE recipient_id=$1 AND resource_id=$2 AND status='cancelled'`, r.reader, r.hidden.ID)
	_, refused := worker.GetEmailDelivery(r.as, seedTenantID, r.reader, email)
	_, gone := worker.GetEmailDelivery(r.as, seedTenantID, r.reader, r.missing)
	sameRefusal(t, "email", refused, gone, email, r.missing)

	// Alerts and digests are about the rule, but not everybody learns the run.
	// They wait in a queue, for hours when the rule is quiet: what counts is
	// what the recipient may read when they are sent.
	ruleID, runID := id.NewID(), id.NewID()
	mustExec(r.ctx, t, r.store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, created_by)
		VALUES ($1::uuid,$2,$1::text,'Limited','{"type":"task_created"}','test')`, ruleID, seedTenantID)
	t.Cleanup(func() {
		_, _ = r.store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, ruleID)
	})
	queue := func(card *dtask.Task) {
		t.Helper()
		if err := worker.DispatchAutomationAlert(r.ctx, dautomation.Alert{TenantID: seedTenantID, AutomationID: ruleID, RunID: runID, TaskID: card.ID,
			Kind: "digest", Title: "2 alert(s) for rule", Body: "Run " + runID, Link: "/automations?run=" + runID, RuleLink: "/automations",
			Channels: []string{"in_app", "email"}, Recipients: []string{r.reader}}); err != nil {
			t.Fatal(err)
		}
	}
	send := func() string {
		t.Helper()
		if n, err := worker.DeliverDueAlerts(r.ctx, 100); err != nil || n < 2 {
			t.Fatalf("sent %d alerts, %v", n, err)
		}
		return scalar[string](r.ctx, t, r.store, `SELECT n.body||'|'||e.text_body FROM (SELECT body FROM notifications WHERE recipient_id=$1 AND type='automation_digest' ORDER BY created_at DESC LIMIT 1) n,
			(SELECT text_body FROM email_deliveries WHERE recipient_id=$1 AND event_type='automation_digest' ORDER BY created_at DESC LIMIT 1) e`, r.reader)
	}
	wantRun := func(when string, text string, want bool) {
		t.Helper()
		if n := strings.Count(text, runID); want && n != 4 || !want && (n != 0 || strings.Count(text, "/automations") != 2) {
			t.Errorf("%s: %s", when, text)
		}
	}
	queue(r.own)
	wantRun("alert about a visible card", send(), true)
	queue(r.hidden)
	wantRun("alert about a hidden card", send(), false)
	deliver("alerts", 2)
	queue(r.own)
	assign(r.own)
	mustExec(r.ctx, t, r.store, `DELETE FROM memberships WHERE identity_id=$1`, r.reader)
	wantRun("alert that waited while access was lost", send(), false)

	// An email about the card itself is not sent any more, the alert is.
	deliver("without a role", 1)
}

func TestLimitedLiveMessages(t *testing.T) {
	r := newMessageRig(t)
	r.limit(t, true)
	runCtx, stop := context.WithCancel(r.ctx)
	defer stop()
	listener := r.store.NewListener(quietLogger(), postgres.EventsChannel, postgres.NotificationsChannel, postgres.ReadScopesChannel)
	go listener.Run(runCtx)
	hub := hubws.NewHub(quietLogger(), authSecret, nil, r.store, r.policy)
	scopes := listener.Subscribe(postgres.ReadScopesChannel, nil)
	reloaded := make(chan struct{}, 100)
	go func() {
		for {
			select {
			case <-runCtx.Done():
				return
			case <-scopes.C():
				hub.ReloadScopes()
				reloaded <- struct{}{}
			}
		}
	}()
	go hub.Run(runCtx, listener.Subscribe(postgres.EventsChannel, nil).C(), listener.Subscribe(postgres.NotificationsChannel, nil).C())
	repo := postgres.NewAgentEventRepo(r.store)
	events := appagentevents.NewService(repo, r.policy)
	srv := httptest.NewServer(httpserver.NewServer(httpserver.Config{AuthSecret: authSecret}, httpserver.ServerDeps{
		Logger: quietLogger(), Hub: hub, Store: r.store, AgentEvents: events,
		Notifications: appnotification.NewService(postgres.NewNotificationRepo(r.store), r.policy),
	}).Handler())
	defer srv.Close()
	defer func() { _ = hub.Shutdown(r.ctx) }()
	defer stop()

	token, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: r.reader, authx.ClaimTenant: seedTenantID, authx.ClaimType: "human"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	conn, _, err := websocket.DefaultDialer.DialContext(r.ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/ws?token="+token, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	type message struct {
		Type    string
		Removed bool
		Event   devent.Event
		Payload dnotification.Notification
	}
	next := func(wantType string) message {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(20 * time.Second))
		var m message
		if err := conn.ReadJSON(&m); err != nil || m.Type != wantType {
			t.Fatalf("got %+v, %v, want %s", m, err, wantType)
		}
		return m
	}
	if err := conn.WriteJSON(map[string]any{"type": "subscribe", "types": []string{"all"}}); err != nil {
		t.Fatal(err)
	}
	next("subscribed")
	publish := func(kind, aggregate, aggregateID string, payload any) {
		t.Helper()
		raw, _ := json.Marshal(payload)
		if err := postgres.NewOutboxPublisher(r.store).Publish(r.ctx, devent.New(seedTenantID, kind, aggregate, aggregateID, "human", "somebody", raw)); err != nil {
			t.Fatal(err)
		}
	}
	// wantEvent checks the next event; whatever was hidden before it did not come.
	wantEvent := func(kind, aggregateID string, removed bool) {
		t.Helper()
		if m := next("event"); m.Event.Type != kind || m.Event.AggregateID != aggregateID || m.Removed != removed {
			t.Errorf("got %+v, want %s of %s, removed = %v", m, kind, aggregateID, removed)
		}
	}
	execution := func(task string) string {
		executionID := id.NewID()
		mustExec(r.ctx, t, r.store, `INSERT INTO agent_executions (id, tenant_id, agent_id, task_id) VALUES ($1,$2,$3,$4)`, executionID, seedTenantID, seedAgentID, task)
		t.Cleanup(func() {
			_, _ = r.store.Exec(context.Background(), `DELETE FROM agent_executions WHERE id=$1`, executionID)
			_, _ = r.store.Exec(context.Background(), `DELETE FROM domain_events WHERE aggregate_id=$1`, executionID)
		})
		return executionID
	}
	ownRun := execution(r.own.ID)
	publish("task.updated", "task", r.hidden.ID, nil)
	publish("agent.execution.started", "agent_execution", execution(r.hidden.ID), nil)
	publish("board.updated", "board", r.website, nil)
	publish("hierarchy.node.moved", "hierarchy_node", websiteNode, map[string]any{"old_parent_id": nil})
	publish("agent.execution.started", "agent_execution", ownRun, nil)
	wantEvent("agent.execution.started", ownRun, false)
	publish("board.updated", "board", r.second, nil)
	wantEvent("board.updated", r.second, false)
	publish("hierarchy.node.moved", "hierarchy_node", websiteNode, map[string]any{"old_parent_id": projectNode})
	wantEvent("hierarchy.node.moved", websiteNode, true)

	// The person who moves the card may read both boards.
	mover := seededCtx(r.ctx, id.NewID(), appctx.ActorSystem)
	card, err := r.tasks.Get(mover, seedTenantID, r.own.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.tasks.Update(mover, seedTenantID, card.ID, dtask.UpdateInput{BoardID: &r.website, ExpectedVersion: card.Version}); err != nil {
		t.Fatal(err)
	}
	wantEvent("task.updated", r.own.ID, true)
	publish("task.updated", "task", r.own.ID, nil) // hidden from now on

	visible := r.card(t, "", r.second)
	wantEvent("task.created", visible.ID, false)
	r.notify(t, "task", r.hidden.ID)
	r.notify(t, "task", visible.ID)
	if m := next("notification"); m.Payload.ResourceID != visible.ID {
		t.Errorf("notified about %s", m.Payload.ResourceID)
	}

	// Both streams ask again in every round, so that a new role counts at once.
	sub, err := events.Create(r.as, seedTenantID, appagentevents.CreateInput{Name: "stream"})
	if err != nil {
		t.Fatal(err)
	}
	stream := func(path string) func() string {
		t.Helper()
		req, _ := http.NewRequestWithContext(runCtx, http.MethodGet, srv.URL+"/api/v1"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %+v, %v", path, resp, err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		lines := bufio.NewScanner(resp.Body)
		return func() string {
			for lines.Scan() {
				if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok {
					return data
				}
			}
			t.Fatalf("%s ended: %v", path, lines.Err())
			return ""
		}
	}
	seq := sub.Cursor
	fanOut := func(card string) {
		t.Helper()
		seq++
		if _, err := repo.FanOut(r.ctx, devent.Event{ID: id.NewID(), Seq: seq, TenantID: seedTenantID, Type: "task.updated", AggregateType: "task", AggregateID: card, OccurredAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	inbox, agentEvents := stream("/inbox/stream"), stream("/agent/events/stream?subscription_id="+sub.ID)
	for _, card := range []string{r.hidden.ID, visible.ID} {
		r.notify(t, "task", card)
		fanOut(card)
	}
	next("notification")
	for name, read := range map[string]func() string{"inbox": inbox, "agent events": agentEvents} {
		if data := read(); !strings.Contains(data, visible.ID) {
			t.Errorf("%s stream shows %s", name, data)
		}
	}

	for len(reloaded) > 0 {
		<-reloaded
	}
	r.grant(t, r.website)
	select {
	case <-reloaded:
	case <-time.After(10 * time.Second):
		t.Fatal("the new role was not announced")
	}
	publish("task.updated", "task", r.hidden.ID, nil)
	wantEvent("task.updated", r.hidden.ID, false)
	r.notify(t, "task", r.hidden.ID)
	fanOut(r.hidden.ID)
	next("notification")
	for name, read := range map[string]func() string{"inbox": inbox, "agent events": agentEvents} {
		if data := read(); !strings.Contains(data, r.hidden.ID) {
			t.Errorf("%s stream after the new role shows %s", name, data)
		}
	}
}

// TestReadScopesAreAnnouncedOnlyWhenLimited covers the triggers of migration
// 000061: no tenant pays for them while none limits reading.
func TestReadScopesAreAnnouncedOnlyWhenLimited(t *testing.T) {
	r := newMessageRig(t)
	runCtx, stop := context.WithCancel(r.ctx)
	defer stop()
	listener := r.store.NewListener(quietLogger(), postgres.ReadScopesChannel, postgres.NotificationsChannel)
	scopes, marks := listener.Subscribe(postgres.ReadScopesChannel, nil), listener.Subscribe(postgres.NotificationsChannel, nil)
	go listener.Run(runCtx)
	waitFor(t, 10*time.Second, "the listener", func() bool { return len(scopes.C()) > 0 && len(marks.C()) > 0 })
	announced := func(change func()) bool {
		t.Helper()
		for len(scopes.C()) > 0 {
			<-scopes.C()
		}
		for len(marks.C()) > 0 {
			<-marks.C()
		}
		change()
		r.notify(t, "", "") // announced after it, in order
		select {
		case <-marks.C():
		case <-time.After(10 * time.Second):
			t.Fatal("no notification arrived")
		}
		return len(scopes.C()) > 0
	}
	changes := map[string]func(){
		"membership": func() { r.grant(t, r.website) },
		"role":       func() { mustExec(r.ctx, t, r.store, `UPDATE roles SET name=name WHERE key='viewer'`) },
		"board":      func() { r.board(t, seedWorkspaceID, websiteNode) },
		"board owner": func() {
			mustExec(r.ctx, t, r.store, `UPDATE board_definitions SET owner_node_id=owner_node_id WHERE id=$1`, r.website)
		},
		"node": func() {
			mustExec(r.ctx, t, r.store, `UPDATE hierarchy_nodes SET parent_id=parent_id WHERE id=$1`, websiteNode)
		},
	}
	for name, change := range changes {
		if announced(change) {
			t.Errorf("%s: announced although no tenant limits reading", name)
		}
	}
	r.limit(t, true)
	for name, change := range changes {
		if !announced(change) {
			t.Errorf("%s: not announced", name)
		}
	}
	if announced(func() {
		mustExec(r.ctx, t, r.store, `UPDATE board_definitions SET name=name WHERE id=$1`, r.website)
	}) {
		t.Error("a new board name is announced")
	}
}

// TestMessagesAskNoMoreWithTheSettingOff counts the statements of each read:
// the setting comes from memory, and no query names a card. Three of those for
// the subscriptions authorize the caller.
func TestMessagesAskNoMoreWithTheSettingOff(t *testing.T) {
	counter := &statementCounter{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(counter))
	policy := apppolicy.NewService(postgres.NewPolicyRepo(store), apppolicy.WithReadLimits(limitedTenants{}))
	as := seededCtx(ctx, seedHumanID, appctx.ActorHuman)
	inbox := appnotification.NewService(postgres.NewNotificationRepo(store), policy)
	events := appagentevents.NewService(postgres.NewAgentEventRepo(store), policy)
	page := pagination.PageRequest{}
	for name, read := range map[string]struct {
		statements int
		run        func() error
	}{
		"inbox": {2, func() error {
			_, err := inbox.List(as, seedTenantID, seedHumanID, dnotification.InboxFilter{}, page)
			return err
		}},
		"counts":        {1, func() error { _, err := inbox.Counts(as, seedTenantID, seedHumanID); return err }},
		"groups":        {1, func() error { _, err := inbox.Groups(as, seedTenantID, seedHumanID); return err }},
		"since":         {1, func() error { _, err := inbox.Since(as, seedTenantID, seedHumanID, time.Now(), 0); return err }},
		"emails":        {2, func() error { _, err := inbox.ListEmailDeliveries(as, seedTenantID, seedHumanID, page); return err }},
		"subscriptions": {5, func() error { _, err := events.List(as, seedTenantID, page); return err }},
	} {
		counter.reset()
		if err := read.run(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		statements := counter.snapshot()
		if len(statements) != read.statements || countStatements(statements, "tasks") > 0 {
			t.Errorf("%s: %d statements, want %d:\n%s", name, len(statements), read.statements, strings.Join(statements, "\n"))
		}
	}
}

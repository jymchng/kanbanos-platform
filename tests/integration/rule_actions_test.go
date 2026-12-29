package integration

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appnotification "github.com/kanbanos/platform/internal/application/notification"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

func migrationSQL(t *testing.T, name string) string {
	t.Helper()
	sql, err := os.ReadFile("../../migrations/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(sql)
}

// TestMigrationMovesTagsToTheCard: no tag is lost, and nothing but the tags and
// the version of a card changes. A card has no limit for tags.
func TestMigrationMovesTagsToTheCard(t *testing.T) {
	ctx, store := requireDatabase(t)
	up, down := migrationSQL(t, "000068_rule_tags_and_comments.up.sql"), migrationSQL(t, "000068_rule_tags_and_comments.down.sql")
	_, cards := fixtureBoard(t, ctx, store, 5)
	mixed, had, full, plain, foreign, gone := cards[0], cards[1], cards[2], cards[3], cards[4], id.NewID()
	long := strings.Repeat("x", 3000)
	mustExec(ctx, t, store, `UPDATE tasks SET updated_at='2026-01-01', version=7 WHERE id=ANY($1::uuid[])`, cards)
	mustExec(ctx, t, store, `UPDATE tasks SET tags='["typed","both"]' WHERE id=ANY($1::uuid[])`, []string{mixed, had})
	mustExec(ctx, t, store, `UPDATE tasks SET tags=(SELECT jsonb_agg('t'||n) FROM generate_series(1,500) n) WHERE id=$1`, full)
	bind := func(tenant, card, tag string) {
		mustExec(ctx, t, store, `INSERT INTO tag_bindings (id, tenant_id, tag_key, target_type, target_id, created_by) VALUES ($1,$2,$3,'task',$4,'system')`,
			id.NewID(), tenant, tag, card)
	}
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM tag_bindings WHERE target_id=ANY($1::uuid[])`, append(cards, gone))
	})
	for _, tag := range []string{"both", "rule", "second"} {
		bind(seedTenantID, mixed, tag)
	}
	bind(seedTenantID, had, "both")
	bind(seedTenantID, full, long)
	bind(seedTenantID, gone, "rule")
	bind(id.NewID(), foreign, "rule")
	entity := id.NewID()
	mustExec(ctx, t, store, `INSERT INTO tag_bindings (id, tenant_id, tag_key, target_type, target_id, created_by) VALUES ($1,$2,'rule','entity',$1,'system')`, entity, seedTenantID)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM tag_bindings WHERE id=$1`, entity) })
	events := scalar[int64](ctx, t, store, `SELECT count(*) FROM domain_events`)

	state := func(card string) string {
		return scalar[string](ctx, t, store, `SELECT concat_ws(' ', CASE WHEN jsonb_array_length(tags)>400 THEN jsonb_array_length(tags)::text || ' ' || length(tags->>-1) ELSE tags::text END,
			'v'||version, updated_at='2026-01-01', (SELECT count(*) FROM tag_bindings WHERE target_id=t.id)) FROM tasks t WHERE id=$1`, card)
	}
	for range 2 { // the second run finds nothing to do
		mustExec(ctx, t, store, up)
		for card, want := range map[string]string{
			mixed:   `["typed", "both", "rule", "second"] v8 t 0`,
			had:     `["typed", "both"] v7 t 0`,
			full:    `501 3000 v8 t 0`,
			plain:   `[] v7 t 0`,
			foreign: `[] v7 t 1`,
		} {
			if got := state(card); got != want {
				t.Errorf("card = %s, want %s", got, want)
			}
		}
		if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM tag_bindings WHERE target_id=ANY($1::uuid[])`, []string{gone, entity}); n != 2 {
			t.Errorf("%d bindings of a missing card and an entity are left, want 2", n)
		}
	}
	if n := scalar[int64](ctx, t, store, `SELECT count(*) FROM domain_events`); n != events {
		t.Errorf("the migration published %d events", n-events)
	}

	// Back and forth: the tags stay on the card, and a tag of the vocabulary gets a binding.
	mustExec(ctx, t, store, `INSERT INTO tags (id, tenant_id, key, name) VALUES ($1,$2,'second','Second') ON CONFLICT DO NOTHING`, id.NewID(), seedTenantID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM tags WHERE tenant_id=$1 AND key='second'`, seedTenantID)
	})
	mustExec(ctx, t, store, down)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), up) })
	if got := state(mixed); got != `["typed", "both", "rule", "second"] v8 t 1` {
		t.Errorf("card after the down migration = %s", got)
	}
	mustExec(ctx, t, store, up)
	if got := state(mixed); got != `["typed", "both", "rule", "second"] v8 t 0` {
		t.Errorf("card after the second up migration = %s", got)
	}
}

// TestMigrationOfRuleComments: only what a rule wrote changes, and an event from
// before the upgrade that is tried again does not comment twice.
func TestMigrationOfRuleComments(t *testing.T) {
	ctx, store := requireDatabase(t)
	up, down := migrationSQL(t, "000068_rule_tags_and_comments.up.sql"), migrationSQL(t, "000068_rule_tags_and_comments.down.sql")
	_, cards := fixtureBoard(t, ctx, store, 1)
	card, run, rule := cards[0], id.NewID(), dautomation.Definition{ID: id.NewID(), Key: "greet_" + id.NewID(), Name: "Greet everybody"}
	mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, created_by) VALUES ($1,$2,$3,$4,'{"type":"entity_updated"}','test')`,
		rule.ID, seedTenantID, rule.Key, rule.Name)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, rule.ID)
	})

	marker := "[automation:" + rule.Key + ":" + run + ":0] "
	comments := []struct{ author, body, want string }{
		{"system", marker + "Hello [you]", "Greet everybody: Hello [you]"},
		{"system", "[automation:deleted_rule:" + run + ":1] Bye\nnow", "Automation: Bye\nnow"},
		{"system", "[automation:" + rule.Key + ":unknown:0] One", "Greet everybody: One"},
		{"system", "[automation:" + rule.Key + ":unknown:0] Two", "Greet everybody: Two"},
		{"system", marker + marker + "twice", "Greet everybody: " + marker + "twice"},
		{"human", marker + "typed by a person", "- " + marker + "typed by a person"},
		{"system", "Card cancelled.\n\nReason: " + marker + "quoted", "- Card cancelled.\n\nReason: " + marker + "quoted"},
		{"system", "[automation:" + rule.Key + ":run-1:0] other format", "- [automation:" + rule.Key + ":run-1:0] other format"},
		{"system", "[automation:" + rule.Key + ":" + run + ":0]no space", "- [automation:" + rule.Key + ":" + run + ":0]no space"},
	}
	// The same body twice has another action, or it would be the same comment.
	comments[4].body = strings.Replace(marker, ":0]", ":5]", 1) + marker + "twice"
	ids := make([]string, len(comments))
	for i, c := range comments {
		ids[i] = id.NewID()
		author := "system"
		if c.author == "human" {
			author = seedHumanID
		}
		mustExec(ctx, t, store, `INSERT INTO task_comments (id, tenant_id, task_id, author_id, author_type, body, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,now()+make_interval(secs => $7),'2026-01-01')`, ids[i], seedTenantID, card, author, c.author, c.body, i)
	}
	repo := postgres.NewTaskRepo(store)
	check := func(when string) {
		t.Helper()
		for i, c := range comments {
			got, err := repo.GetComment(ctx, seedTenantID, card, ids[i])
			if err != nil {
				t.Fatal(err)
			}
			name := "-"
			if got.Automation != nil {
				name = got.Automation.RuleName + ":"
			}
			if text := name + " " + got.Body; text != c.want {
				t.Errorf("%s: comment %d = %q, want %q", when, i, text, c.want)
			}
		}
	}
	for _, when := range []string{"migrated", "migrated again"} {
		mustExec(ctx, t, store, up)
		check(when)
	}
	if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM task_comments WHERE task_id=$1 AND updated_at<>'2026-01-01'`, card); n != 0 {
		t.Errorf("%d comments look edited", n)
	}

	exec := appautomation.NewExecutor(cardService(store, policytest.AllowAll{}), nil, nil, nil, nil, nil)
	comment := func(origin string, index int) {
		t.Helper()
		payload, _ := json.Marshal(map[string]any{"_automation_origin": origin, "_automation_action": index})
		if err := exec.Execute(ctx, &rule, dautomation.Action{Type: dautomation.ActionCreateComment, Config: json.RawMessage(`{"body":"Hello [you]"}`)},
			devent.Event{TenantID: seedTenantID, AggregateType: "task", AggregateID: card, Payload: payload}); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int {
		return scalar[int](ctx, t, store, `SELECT count(*)::int FROM task_comments WHERE task_id=$1`, card)
	}
	comment(run, 0) // the same run and action as the first old comment
	if n := count(); n != len(comments) {
		t.Errorf("%d comments after a retry of an old run, want %d", n, len(comments))
	}
	next := id.NewID()
	comment(next, 0)
	comment(next, 0)
	comment(next, 1)
	if n := count(); n != len(comments)+2 {
		t.Errorf("%d comments after a new run with two actions, tried again, want %d", n, len(comments)+2)
	}

	mustExec(ctx, t, store, down)
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), up) })
	for i, c := range comments {
		if got := scalar[string](ctx, t, store, `SELECT body FROM task_comments WHERE id=$1`, ids[i]); got != c.body {
			t.Errorf("comment %d after the down migration = %q, want %q", i, got, c.body)
		}
	}
	mustExec(ctx, t, store, up)
	check("migrated after a rollback")
}

// TestTagOfARuleOnAnEditedCard: the tag is an edit, but the rule does not start
// itself again, and that is not reported as a failure.
func TestTagOfARuleOnAnEditedCard(t *testing.T) {
	ctx, store := requireDatabase(t)
	_, cards := fixtureBoard(t, ctx, store, 1)
	card, rule, tag := cards[0], id.NewID(), "edited_"+id.NewID()[:8]
	mustExec(ctx, t, store, `INSERT INTO tags (id, tenant_id, key, name) VALUES ($1,$2,$3,$3)`, id.NewID(), seedTenantID, tag)
	mustExec(ctx, t, store, `INSERT INTO automation_definitions (id, tenant_id, key, name, trigger, conditions, actions, execution_policy, created_by)
		VALUES ($1::uuid,$2,$1::text,'Tag it','{"type":"entity_updated"}','[]',jsonb_build_array(
			jsonb_build_object('type','add_tag','config',jsonb_build_object('tag_key',$3::text))),'{"max_runs_per_hour":15}',$4)`, rule, seedTenantID, tag, seedHumanID)
	t.Cleanup(func() {
		_, _ = store.Exec(context.Background(), `DELETE FROM automation_definitions WHERE id=$1`, rule)
		_, _ = store.Exec(context.Background(), `DELETE FROM tags WHERE key=$1`, tag)
	})
	startLoopWorker(ctx, t)
	if err := postgres.NewOutboxPublisher(store).Publish(ctx,
		devent.New(seedTenantID, devent.TypeTaskUpdated, "task", card, "human", seedHumanID, json.RawMessage(`{"changed_fields":["title"]}`))); err != nil {
		t.Fatal(err)
	}
	settle(ctx, t, store, card)
	if got := scalar[string](ctx, t, store, `SELECT tags::text||' v'||version FROM tasks WHERE id=$1`, card); got != `["`+tag+`"] v2` {
		t.Errorf("card = %s, want the tag once at version 2", got)
	}
	if n := scalar[int](ctx, t, store, `SELECT count(*)::int FROM domain_events WHERE aggregate_id=$1 AND type='task.updated'`, card); n != 2 {
		t.Errorf("%d updates, want the edit and the tag", n)
	}
	if failed, done := countRuns(ctx, t, store, "failed", rule), countRuns(ctx, t, store, "completed", rule); failed != 0 || done != 1 {
		t.Errorf("%d runs completed and %d failed, want one completed", done, failed)
	}
	// It is where the tags of cards are filtered.
	found, _, err := postgres.NewTaskRepo(store).List(ctx, seedTenantID, dtask.Filter{Tags: []string{tag}}, pagination.PageRequest{})
	if err != nil || len(found) != 1 || found[0].ID != card {
		t.Errorf("filter by the tag = %v, %v, want the card", found, err)
	}
}

// TestReporterWhoMayNotSeeTheCard: a rule that tells the reporter tells nobody
// about a card that they may not see.
func TestReporterWhoMayNotSeeTheCard(t *testing.T) {
	r := newMessageRig(t)
	repo, sent := postgres.NewNotificationRepo(r.store), &outbox{}
	inbox := appnotification.NewService(repo, r.policy, appnotification.WithEmailSender(sent),
		appnotification.WithEmailConfig(appnotification.EmailConfig{Host: "mail.test", From: "board@mail.test"}),
		appnotification.WithEmailResolver(func(context.Context, string, string) (string, error) { return "reader@mail.test", nil }))
	mustExec(r.ctx, t, r.store, `DELETE FROM email_deliveries WHERE status IN ('pending','retrying')`)
	mustExec(r.ctx, t, r.store, `INSERT INTO notification_rules (id, tenant_id, owner_id, event_types, channels, enabled) VALUES ($1,$2,$3,'[]','["in_app","email"]',true)`,
		id.NewID(), seedTenantID, r.reader)
	t.Cleanup(func() {
		_, _ = r.store.Exec(context.Background(), `DELETE FROM notification_rules WHERE owner_id=$1`, r.reader)
	})
	mustExec(r.ctx, t, r.store, `UPDATE tasks SET reporter_id=$2 WHERE id=ANY($1::uuid[])`, []string{r.own.ID, r.hidden.ID}, r.reader)
	r.limit(t, true)

	exec := appautomation.NewExecutor(cardService(r.store, policytest.AllowAll{}), nil, inbox, nil, nil, nil)
	for _, card := range []*dtask.Task{r.own, r.hidden} {
		if err := exec.Execute(r.ctx, &dautomation.Definition{Key: "done", Name: "Done"},
			dautomation.Action{Type: dautomation.ActionSendNotification, Config: json.RawMessage(`{"identity_id":"reporter"}`)},
			devent.Event{TenantID: seedTenantID, AggregateType: "task", AggregateID: card.ID, ActorType: string(appctx.ActorHuman), ActorID: seedHumanID}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := inbox.List(r.as, seedTenantID, r.reader, dnotification.InboxFilter{}, pagination.PageRequest{})
	if err != nil || len(page.Items) != 1 || page.Items[0].ResourceID != r.own.ID {
		t.Errorf("inbox = %+v, %v, want the visible card only", page.Items, err)
	}
	if _, err := inbox.DeliverDueEmails(r.ctx, 100); err != nil || len(sent.subjects) != 1 {
		t.Errorf("sent %d emails, %v, want the one about the visible card", len(sent.subjects), err)
	}
}

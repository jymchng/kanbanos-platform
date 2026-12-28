package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptenant "github.com/kanbanos/platform/internal/application/tenant"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/shared/authx"
	"github.com/kanbanos/platform/internal/shared/id"
)

// failWrites makes the database refuse one kind of write (INSERT or UPDATE) to
// a table for rows that contain the marker, until the returned function runs.
func failWrites(ctx context.Context, t *testing.T, store *postgres.Store, write, table, marker string) (stop func()) {
	t.Helper()
	mustExec(ctx, t, store, `CREATE OR REPLACE FUNCTION test_fail_write() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF strpos(to_jsonb(NEW)::text, TG_ARGV[0]) > 0 THEN RAISE EXCEPTION 'refused by the test'; END IF;
			RETURN NEW;
		END $$`)
	mustExec(ctx, t, store, `CREATE OR REPLACE TRIGGER test_fail_write BEFORE `+write+` ON `+table+`
		FOR EACH ROW EXECUTE FUNCTION test_fail_write('`+marker+`')`)
	stop = func() {
		_, _ = store.Exec(context.Background(), `DROP TRIGGER IF EXISTS test_fail_write ON `+table)
	}
	t.Cleanup(stop)
	return stop
}

// leftovers runs the operators' query on a read-only connection.
func leftovers(ctx context.Context, t *testing.T, store *postgres.Store) string {
	t.Helper()
	query, err := os.ReadFile(filepath.Join("..", "..", "scripts", "incomplete-writes.sql"))
	if err != nil {
		t.Fatal(err)
	}
	return scalar[string](ctx, t, store, `SELECT COALESCE(string_agg(concat_ws(' ', problem, row_id), E'\n'), '')
		FROM (`+strings.TrimSuffix(strings.TrimSpace(string(query)), ";")+`) q`)
}

// TestOperationsAreAllOrNothing makes a later write of each operation fail. The
// request must then change nothing, and the same request must work afterwards.
func TestOperationsAreAllOrNothing(t *testing.T) {
	ctx, store := requireDatabase(t)
	url := startServer(ctx, t)
	prefix := "atomic_" + strings.ReplaceAll(id.NewID(), "-", "")[:10]

	admin := adminToken(t, nil)
	send := func(token, method, path, body string) (int, map[string]any, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, url+"/api/v1"+path, bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out struct{ Data any }
		_ = json.Unmarshal(raw, &out)
		data, _ := out.Data.(map[string]any)
		return resp.StatusCode, data, string(raw)
	}
	must := func(token, method, path, body string) map[string]any {
		t.Helper()
		code, data, raw := send(token, method, path, body)
		if code >= 300 {
			t.Fatalf("%s %s = %d %s", method, path, code, raw)
		}
		return data
	}
	newID := func(path, body string) string {
		t.Helper()
		return must(admin, "POST", path, body)["id"].(string)
	}

	agentBody := func(name string) string {
		return `{"username":"` + prefix + name + `","display_name":"Agent","model":"` + prefix + name + `","capabilities":["code"],"max_concurrent_tasks":9,"max_concurrent_executions":9}`
	}
	agent := must(admin, "POST", "/agents", agentBody("_worker"))["profile"].(map[string]any)["id"].(string)
	must(admin, "POST", "/memberships", `{"identity_id":"`+agent+`","resource_type":"tenant","role_keys":["tenant_admin"]}`)
	agentToken, err := authx.IssueToken([]byte(authSecret), map[string]any{
		authx.ClaimSub: agent, authx.ClaimTenant: seedTenantID, authx.ClaimType: "agent"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	place := newPlace(ctx, t, store, seedTenantID)
	board := newID("/boards", `{"workspace_id":"`+place.workspace+`","key":"`+prefix+`","name":"B","workflow_key":"software_dev","columns":[{"key":"todo","label":"To do","state_keys":["backlog"]}]}`)
	task := newID("/tasks", `{"workspace_id":"`+place.workspace+`","type_key":"task","title":"Atomic","priority":"medium","board_id":"`+board+`"}`)
	cycle := newID("/boards/"+board+"/cycles", `{"name":"one","starts_at":"2026-01-01T00:00:00Z","ends_at":"2026-01-08T00:00:00Z"}`)
	newID("/boards/"+board+"/cycles", `{"name":"two","starts_at":"2026-01-08T00:00:00Z","ends_at":"2026-01-15T00:00:00Z"}`)
	must(admin, "POST", "/cycles/"+cycle+"/tasks", `{"task_id":"`+task+`"}`)
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = store.Exec(clean, `DELETE FROM identities WHERE username LIKE $1`, prefix+"%")
		_, _ = store.Exec(clean, `DELETE FROM configuration_definitions WHERE key LIKE $1`, prefix+"%")
		_, _ = store.Exec(clean, `DELETE FROM workflow_definitions WHERE key LIKE $1`, prefix+"%")
		_, _ = store.Exec(clean, `DELETE FROM task_type_definitions WHERE key LIKE $1`, prefix+"%")
		_, _ = store.Exec(clean, `DELETE FROM notification_preferences WHERE event_type LIKE $1`, prefix+"%")
	})

	version := func() string {
		return scalar[string](ctx, t, store, `SELECT version::text FROM tasks WHERE id=$1`, task)
	}
	configuration := func(key string) string {
		return `SELECT COALESCE(string_agg(concat_ws(' ', d.key, d.status, d.latest_version, v.version, v.status), '; ' ORDER BY d.key, v.version), 'none')
			FROM configuration_definitions d LEFT JOIN configuration_versions v ON v.definition_id = d.id WHERE d.key LIKE '` + prefix + key + `%'`
	}
	identity := func(name string) string {
		return `SELECT count(*)::text FROM identities WHERE username = '` + prefix + name + `'`
	}
	execution := func(executionID string) string {
		return `SELECT concat_ws(' ', e.status, e.logs, p.active_tasks) FROM agent_executions e JOIN agent_profiles p ON p.id = e.agent_id WHERE e.id = '` + executionID + `'`
	}
	reviews := `SELECT concat_ws(' ', count(*), string_agg(status, ' ')) FROM task_reviews WHERE task_id = '` + task + `'`
	claimed := `SELECT concat_ws(' ', t.version, t.assignee_ids, p.active_tasks, (SELECT count(*) FROM agent_executions WHERE agent_id = p.id))
		FROM tasks t, agent_profiles p WHERE t.id = '` + task + `' AND p.id = '` + agent + `'`
	taskType := `{"name":"Type","workflow_key":"software_dev"}`
	imported := func(key, name string) string {
		return `{"domain":"template","key":"` + prefix + key + `","name":"T","versions":[{"version":1,"status":"draft","document":{"name":"` + name + `"}}]}`
	}

	// check makes writes that match fail, sends the request twice (the second time
	// without the failure) and compares what state selects. It returns the answer.
	check := func(name, write, table, marker, state, token, method, path, body string) (answer map[string]any) {
		t.Helper()
		t.Run(name, func(t *testing.T) {
			before := scalar[string](ctx, t, store, state)
			stop := failWrites(ctx, t, store, write, table, marker)
			if code, _, raw := send(token, method, path, body); code != http.StatusInternalServerError {
				t.Errorf("with a failing write = %d %s, want 500", code, raw)
			}
			stop()
			if after := scalar[string](ctx, t, store, state); after != before {
				t.Errorf("the failed request left %q, want %q as before it", after, before)
			}
			code, data, raw := send(token, method, path, body)
			if code >= 300 {
				t.Errorf("the same request afterwards = %d %s", code, raw)
			}
			answer = data
		})
		return answer
	}

	created := check("create a configuration", "INSERT", "configuration_versions", prefix+"_doc", configuration("_type"), admin,
		"POST", "/configurations", `{"domain":"task_type","key":"`+prefix+`_type","name":"T","document":{"name":"`+prefix+`_doc","workflow_key":"software_dev"}}`)
	check("import configurations", "INSERT", "configuration_versions", prefix+"_second", configuration("_imp"), admin,
		"POST", "/configurations/import", `{"format":"kanbanos.config/v1","definitions":[`+imported("_imp1", "first")+`,`+imported("_imp2", prefix+"_second")+`]}`)
	if definition, ok := created["id"].(string); ok {
		check("publish a configuration", "INSERT", "task_type_definitions", prefix+"_type", configuration("_type"), admin,
			"POST", "/configurations/"+definition+"/publish", `{}`)
		check("redraft a configuration", "UPDATE", "configuration_definitions", prefix+"_type", configuration("_type"), admin,
			"PUT", "/configurations/"+definition+"/draft", `{"document":`+taskType+`}`)
	}
	// The engine tables take every kind of document, first and later versions.
	for _, domain := range []string{"workflow", "hierarchy_schema", "task_type"} {
		document := scalar[string](ctx, t, store, `SELECT COALESCE((SELECT v.document::text FROM configuration_versions v JOIN configuration_definitions d ON d.id = v.definition_id
			WHERE d.domain=$1 AND d.tenant_id=$2 AND v.status='published' LIMIT 1), $3)`, domain, seedTenantID, taskType)
		definition := newID("/configurations", `{"domain":"`+domain+`","key":"`+prefix+`_`+domain+`","name":"C","document":`+document+`}`)
		must(admin, "POST", "/configurations/"+definition+"/publish", `{}`)
		must(admin, "PUT", "/configurations/"+definition+"/draft", `{"document":`+document+`}`)
		must(admin, "POST", "/configurations/"+definition+"/publish", `{}`)
	}
	check("register a person", "INSERT", "credentials", "login password", identity("_person"), admin,
		"POST", "/identities", `{"username":"`+prefix+`_person","display_name":"P","password":"long enough"}`)
	check("register an agent: profile", "INSERT", "agent_profiles", prefix+"_a1", identity("_a1"), admin, "POST", "/agents", agentBody("_a1"))
	check("register an agent: token", "INSERT", "credentials", "agent token", identity("_a2"), admin, "POST", "/agents", agentBody("_a2"))
	check("change notification preferences", "INSERT", "notification_preferences", prefix+".two",
		`SELECT count(*)::text FROM notification_preferences WHERE event_type LIKE '`+prefix+`%'`, admin, "PUT", "/notification-preferences",
		`[{"event_type":"`+prefix+`.one","channel":"in_app","enabled":true},{"event_type":"`+prefix+`.two","channel":"in_app","enabled":true}]`)
	check("roll a cycle forward", "UPDATE", "cycles", cycle, `SELECT concat_ws(' ', t.cycle_id, c.status) FROM tasks t, cycles c WHERE t.id='`+task+`' AND c.id='`+cycle+`'`,
		admin, "POST", "/cycles/"+cycle+"/roll-forward", ``)
	check("request reviews", "INSERT", "domain_events", task, reviews, admin, "POST", "/tasks/"+task+"/review-requests", `{"reviewer_ids":["`+agent+`","`+seedHumanID+`"]}`)
	check("give a review verdict", "INSERT", "domain_events", task, reviews, agentToken, "POST", "/tasks/"+task+"/review-verdicts", `{"verdict":"approve"}`)
	check("hand a card off", "INSERT", "domain_events", task, `SELECT count(*)::text FROM task_handoffs WHERE task_id='`+task+`'`, admin,
		"POST", "/tasks/"+task+"/handoffs", `{"summary":"Please go on."}`)
	check("report presence", "INSERT", "domain_events", agent,
		`SELECT concat_ws(' ', (SELECT count(*) FROM agent_presence WHERE agent_id='`+agent+`'), (SELECT count(*) FROM agent_presence_events WHERE agent_id='`+agent+`'))`,
		agentToken, "POST", "/agent/presence", `{"status":"busy","task_ids":["`+task+`"]}`)

	claim := `{"expected_version":` + version() + `}`
	first := check("claim a card", "INSERT", "agent_executions", task, claimed, agentToken, "POST", "/agent/tasks/"+task+"/claim", claim)
	second, _, _ := func() (map[string]any, int, string) {
		code, data, raw := send(agentToken, "POST", "/agent/tasks/"+task+"/claim", `{"expected_version":`+version()+`}`)
		return data, code, raw
	}()
	run := func(answer map[string]any) string {
		t.Helper()
		execution, _ := answer["execution"].(map[string]any)
		executionID, _ := execution["id"].(string)
		if executionID == "" {
			t.Fatalf("no execution in %v", answer)
		}
		return executionID
	}
	one, two := run(first), run(second)
	check("report progress", "INSERT", "domain_events", one, execution(one), agentToken, "POST", "/agent/executions/"+one+"/progress", `{"log":"half way"}`)
	check("complete an execution", "INSERT", "domain_events", one, execution(one), agentToken, "POST", "/agent/executions/"+one+"/complete", `{}`)
	check("fail an execution", "INSERT", "domain_events", two, execution(two), agentToken, "POST", "/agent/executions/"+two+"/fail", `{"error":"no"}`)
	must(agentToken, "POST", "/agent/tasks/"+task+"/claim", `{"expected_version":`+version()+`}`)
	check("release a card", "UPDATE", "agent_profiles", agent, claimed, agentToken, "POST", "/agent/tasks/"+task+"/release", `{"expected_version":`+version()+`}`)
}

func TestTenantIsCreatedWithItsWorkspace(t *testing.T) {
	ctx, store := requireDatabase(t)
	slug := "atomic_" + strings.ReplaceAll(id.NewID(), "-", "")[:10]
	t.Cleanup(func() { _, _ = store.Exec(context.Background(), `DELETE FROM tenants WHERE slug=$1`, slug) })
	svc := apptenant.NewService(postgres.NewTenantRepo(store), apppolicy.NewService(postgres.NewPolicyRepo(store)))
	in := apptenant.CreateTenantInput{Name: "Atomic", Slug: slug}

	stop := failWrites(ctx, t, store, "INSERT", "workspaces", "Default Workspace")
	if _, _, err := svc.ProvisionTenant(ctx, in); err == nil {
		t.Error("a tenant without a workspace was created")
	}
	stop()
	if n := scalar[int](ctx, t, store, `SELECT count(*) FROM tenants WHERE slug=$1`, slug); n != 0 {
		t.Errorf("the failed creation left %d tenants", n)
	}
	tenant, workspace, err := svc.ProvisionTenant(ctx, in)
	if err != nil || workspace.TenantID != tenant.ID {
		t.Errorf("creation afterwards = %+v, %+v, %v", tenant, workspace, err)
	}
}

// Earlier versions could leave a configuration without a version. Its key can be
// used again, and the operators' query finds it and the other leftovers.
func TestLeftoversOfFailedWrites(t *testing.T) {
	ctx, store := requireDatabase(t)
	url := startServer(ctx, t)
	_, readOnly := requireDatabase(t, postgres.ReadOnly())
	prefix := "atomic_" + strings.ReplaceAll(id.NewID(), "-", "")[:10]
	config, published, person, agent, tenant := id.NewID(), id.NewID(), id.NewID(), id.NewID(), id.NewID()
	t.Cleanup(func() {
		clean := context.Background()
		_, _ = store.Exec(clean, `DELETE FROM configuration_definitions WHERE key LIKE $1`, prefix+"%")
		_, _ = store.Exec(clean, `DELETE FROM identities WHERE username LIKE $1`, prefix+"%")
		_, _ = store.Exec(clean, `DELETE FROM tenants WHERE id=$1`, tenant)
	})
	mustExec(ctx, t, store, `INSERT INTO configuration_definitions (id, tenant_id, domain, key, name, latest_version, status, created_by)
		VALUES ($1,$2,'template',$3::text||'_left','Old',1,'draft','test'), ($4,$2,'task_type',$3::text||'_type','Old',1,'published','test')`, config, seedTenantID, prefix, published)
	mustExec(ctx, t, store, `INSERT INTO configuration_versions (id, definition_id, tenant_id, version, status, document, created_by) VALUES ($1,$2,$3,1,'published','{}','test')`, id.NewID(), published, seedTenantID)
	mustExec(ctx, t, store, `INSERT INTO identities (id, tenant_id, type, username, display_name)
		VALUES ($1,$2,'human',$3::text||'_p','P'), ($4,$2,'agent',$3::text||'_a','A')`, person, seedTenantID, prefix, agent)
	mustExec(ctx, t, store, `INSERT INTO tenants (id, name, slug) VALUES ($1,'T',$2)`, tenant, prefix)

	found := leftovers(ctx, t, readOnly)
	for _, want := range []string{config, published, person, agent, tenant} {
		if !strings.Contains(found, want) {
			t.Errorf("the query does not list %s in:\n%s", want, found)
		}
	}

	body := `{"domain":"template","key":"` + prefix + `_left","name":"New","document":{"a":1}}`
	for _, want := range []int{http.StatusCreated, http.StatusConflict} {
		req, _ := http.NewRequestWithContext(ctx, "POST", url+"/api/v1/configurations", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+adminToken(t, nil))
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("create with the key = %d %s, want %d", resp.StatusCode, raw, want)
		}
	}
	if name := scalar[string](ctx, t, store, `SELECT string_agg(d.name || v.version, ',') FROM configuration_definitions d
		JOIN configuration_versions v ON v.definition_id=d.id WHERE d.id=$1`, config); name != "New1" {
		t.Errorf("the leftover became %q, want it to be taken over", name)
	}
	if strings.Contains(leftovers(ctx, t, readOnly), config) {
		t.Error("the query still lists a configuration that was created again")
	}
}

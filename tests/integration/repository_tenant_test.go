package integration

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dtag "github.com/kanbanos/platform/internal/domain/tag"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

//go:embed testdata/tenant_sweep.sql
var tenantSweepSQL string

// withoutTenant lists the repository methods that get no tenant, with the
// reason. They cannot be run for a foreign tenant; a new one fails the sweep
// until it is added here or given a tenant.
var withoutTenant = map[string]string{
	"AgentEventRepo.NotifyPushes":              "worker: serves the subscriptions of all tenants",
	"AgentEventRepo.ClaimPushTargets":          "worker: serves the subscriptions of all tenants",
	"AgentEventRepo.PruneExpiredSubscriptions": "retention, all tenants by age",
	"AgentEventRepo.PruneDeliveries":           "retention, all tenants by age",
	"AgentMessageRepo.PruneAgentMessages":      "retention, all tenants by age",
	"BoardRepo.InTx":                           "runs the caller's function in a transaction",
	"ConfigRepo.InTx":                          "runs the caller's function in a transaction",
	"CycleRepo.InTx":                           "runs the caller's function in a transaction",
	"IdentityRepo.InTx":                        "runs the caller's function in a transaction",
	"NotificationRepo.InTx":                    "runs the caller's function in a transaction",
	"TenantRepo.InTx":                          "runs the caller's function in a transaction",
	"AutomationRepo.PruneRoutingAudit":         "retention, all tenants by age",
	"AutomationRepo.ListEnabledByTrigger":      "worker: automations of all tenants",
	"AutomationRepo.ForEachPendingDigestState": "worker: automations of all tenants",
	"AutomationRepo.CountRunsSince":            "engine: id of a loaded automation",
	"AutomationRepo.ClaimAlertNotification":    "engine: id of a loaded automation",
	"AutomationRepo.ResolveAlert":              "engine: id of a loaded automation",
	"AutomationRepo.IncrementPendingAlert":     "engine: id of a loaded automation",
	"AutomationRepo.ClaimDigest":               "engine: id of a loaded automation",
	"AutomationRepo.ClaimEscalation":           "engine: id of a loaded automation",
	"EventStepRepo.InPart":                     "runs the caller's function in a transaction",
	"EventStepRepo.InSteps":                    "runs the caller's function in a transaction",
	"EventStepRepo.MissingSchema":              "the tables of the database, no rows",
	"EventStepRepo.KeepStepFailure":            "worker: the event determines the tenant",
	"EventStepRepo.ClaimStepFailure":           "worker: events of all tenants",
	"EventStepRepo.PostponeStepFailure":        "worker: events of all tenants",
	"EventStepRepo.DeleteStepFailure":          "worker: events of all tenants",
	"EventStepRepo.CountGivenUpSteps":          "metric: events of all tenants",
	"NotificationRepo.ListDueReminders":        "worker: due cards of all tenants",
	"NotificationRepo.ClaimEmailDeliveries":    "worker: deliveries of all tenants",
	"NotificationRepo.CompleteEmailDelivery":   "worker: deliveries of all tenants",
	"AutomationRepo.InTx":                      "runs the caller's function in a transaction",
	"NotificationRepo.PruneDeliveries":         "retention, all tenants by age",
	"NotificationRepo.CreateAlertDeliveries":   "engine: alert of a loaded automation",
	"NotificationRepo.ClaimAlertDeliveries":    "worker: alerts of all tenants",
	"NotificationRepo.CompleteAlertDelivery":   "worker: alerts of all tenants",
	"NotificationRepo.ClaimWebhookDeliveries":  "worker: deliveries of all tenants",
	"NotificationRepo.CompleteWebhookDelivery": "worker: deliveries of all tenants",
	"IdentityRepo.GetCredential":               "authentication: the credential determines the tenant",
	"IdentityRepo.GetCredentialByPrefix":       "authentication: the credential determines the tenant",
	"IdentityRepo.TouchCredential":             "authentication: the credential determines the tenant",
	"TaskRepo.StorageKeyReferenced":            "blob storage: keys are shared by all tenants",
	"TaskRepo.LockStorageKey":                  "blob storage: keys are shared by all tenants",
	"TaskRepo.RemoveUnreferenced":              "blob storage: keys are shared by all tenants",
	"PolicyRepo.ScopedIdentities":              "access report of the operator, all tenants",
	"PolicyRepo.StaleMemberships":              "access report of the operator, all tenants",
	"TaskRepo.ReferencedStorageKeys":           "blob storage: keys are shared by all tenants",
	"TenantRepo.CreateTenant":                  "the tenant record itself",
	"TenantRepo.GetTenantBySlug":               "the tenant record itself",
	"TenantRepo.ListTenants":                   "the tenant record itself",
	"TenantRepo.UpdateTenant":                  "the tenant record itself",
}

// notReached lists the methods that neither return nor store anything in the
// sweep, with the reason; it proves nothing about them.
var notReached = map[string]string{
	"NotificationRepo.ReadableResource": "answers true to everybody who reads everything; TestLimitedInbox asks for another tenant",
	"AgentRepo.LockAgent":               "locks the row of the agent, returns and changes nothing",
	"HierarchyRepo.InTreeTx":            "advisory lock per tenant, runs the caller's function",
	"TaskRepo.LockTaskTree":             "advisory lock per tenant, touches no row",
	"PolicyRepo.LimitsReading":          "false for an unknown tenant, and for one without the setting",
	"TenantRepo.GetLimitReading":        "false for a tenant without the setting; TestLimitReadingCanAlwaysBeTurnedOff reads it",
	"TenantRepo.GetTenant":              "returns the record of the given tenant",
	"WorkflowRepo.CreateInstance":       "one instance per task, created in the transaction that creates the task",
}

// sweepArguments replaces single arguments, by position after the context,
// where the shared value would stop the method early.
var sweepArguments = map[string]map[int]any{
	"AgentEventRepo.CountPushTargets": {3: id.NewID()}, // the subscription to leave out
	"AgentEventRepo.PendingPushes":    {3: []string{}}, // the deliveries to leave out
	"AnalyticsRepo.Completions":       {2: time.Now().Add(-time.Hour)},
	"AutomationRepo.ListDueTasks":     {3: time.Now().Add(-time.Hour), 4: time.Now().Add(time.Hour)},
	"AutomationRepo.ListStaleTasks":   {4: (*dautomation.StaleTask)(nil), 5: 50},
	"TagRepo.TargetResource":          {2: "entity"},
	"TaskRepo.ClaimAtomic":            {2: unassignedTask},
	"TaskRepo.Watch":                  {3: id.NewID()}, // the shared identity watches already
	"TaskRepo.Vote":                   {3: id.NewID()},
}

// sweepFields holds values for record fields with a fixed vocabulary.
var sweepFields = map[string]string{
	"CommentAutomation.Action": id.NewID(), // the stored comment has the shared value
	"DeliveryTarget.Type":      "uds",
	"Endpoint.Kind":            "uds",
	"FiledCard.Kind":           "follow_up",
	"Reaction.TargetType":      "task",
	"RoutingAudit.ID":          id.NewID(), // its automation is the stored one
	"Task.Resolution":          "",
	"Worklog.WorkDate":         "2026-01-01",
}

// unassignedTask is the owner's card that nobody holds.
var unassignedTask = id.NewID()

// absentAgent is the owner's agent that has no presence.
var absentAgent = id.NewID()

// sweepNewKeys holds values for the fields that, besides the id, keep a new
// record from conflicting with the stored one.
var sweepNewKeys = map[string]string{
	"BoardDefinition.Key":      id.NewID(),
	"Component.Key":            id.NewID(),
	"Definition.Key":           id.NewID(), // automations and configurations
	"Presence.AgentID":         absentAgent,
	"ReviewRequest.ReviewerID": id.NewID(),
}

// connTracer remembers the connection of the last statement, to look at an
// open transaction from outside the store.
type connTracer struct{ conn *pgx.Conn }

func (c *connTracer) TraceQueryStart(ctx context.Context, conn *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	c.conn = conn
	return ctx
}

func (c *connTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

// storesReference lists the methods that insert a row for the caller's tenant
// with the ids they are given, and the columns that can name a record of
// another tenant. The sweep proves that the owner's rows do not change; whether
// the caller may name the record is decided in the service.
// A method that refuses one of the ids stores nothing and is not listed, so the
// sweep does not show whether it checks the others.
var storesReference = map[string]string{
	"CycleRepo.Create":                         "cycles.board_id",
	"ConfigRepo.CreateVersion":                 "configuration_versions.definition_id",
	"AgentMessageRepo.Send":                    "agent_message_senders.identity_id",
	"AgentMessageRepo.SubscribeTopic":          "agent_topic_subscriptions.identity_id",
	"AgentMessageRepo.UpsertEndpoint":          "agent_endpoints.identity_id",
	"AgentRepo.CreateDelegation":               "agent_delegations.coordinator_agent_id, agent_delegations.delegate_agent_id, agent_delegations.task_id",
	"AgentRepo.CreateFiledCard":                "agent_filed_cards.agent_id, agent_filed_cards.board_id, agent_filed_cards.origin_task_id, agent_filed_cards.task_id",
	"AgentRepo.CreateHandoff":                  "task_handoffs.task_id",
	"AgentRepo.InsertPresenceEvent":            "agent_presence_events.agent_id",
	"AgentRepo.UpsertPresence":                 "agent_presence.agent_id",
	"AutomationRepo.AddAlertHistory":           "automation_alert_history.automation_id",
	"AutomationRepo.CreateRun":                 "automation_runs.automation_id",
	"EntityRepo.CreateEntity":                  "entities.hierarchy_node_id, entities.workspace_id",
	"EntityRepo.CreateRelationship":            "entity_relationships.source_id, entity_relationships.target_id",
	"HierarchyRepo.AddNodeRelationship":        "hierarchy_node_relationships.from_node_id, hierarchy_node_relationships.to_node_id",
	"HierarchyRepo.CreateNode":                 "hierarchy_nodes.parent_id, hierarchy_nodes.workspace_id",
	"IdentityRepo.CreateCredential":            "credentials.identity_id",
	"NotificationRepo.CreateWebhookDeliveries": "webhook_deliveries.endpoint_id",
	"TaskRepo.AddAttachment":                   "task_attachments.task_id",
	"TaskRepo.AddComment":                      "task_comments.parent_id, task_comments.task_id",
	"TaskRepo.CreateRelationship":              "task_relationships.from_task_id, task_relationships.to_task_id",
	"TaskRepo.CreateWorklog":                   "task_worklogs.task_id",
	"TaskRepo.SaveReview":                      "task_reviews.task_id",
	"TaskRepo.Vote":                            "task_votes.task_id",
	"TaskRepo.Watch":                           "task_watchers.task_id",
}

type sweepResult struct {
	returned   string // results and arguments after the call, ids and times normalized
	rows       string // the owner's rows
	otherRows  string // the rows of the other tenant
	references string // columns in which the caller's rows refer to the owner's
	err        error
}

// TestRepositoryMethodsAreScopedToTheTenant runs every repository method that
// takes a tenant against a tenant that has one row in each table: as the
// owner, which must find or change something, as another tenant with the
// owner's ids, which must change none of the owner's rows, and as that other
// tenant with unknown ids, which must give the same answer as before the
// owner had any row. Methods that take a record run once with the id of the stored record and once with a new id.
func TestRepositoryMethodsAreScopedToTheTenant(t *testing.T) {
	tracer := &connTracer{}
	ctx, store := requireDatabase(t, postgres.WithQueryTracer(tracer))
	owner, other, unknown := id.NewID(), id.NewID(), id.NewID()
	tables := map[string]string{} // name to tenant column
	rows, err := store.Query(ctx, `
		SELECT t.relname::text, CASE WHEN t.relname = 'tenants' THEN 'id' ELSE COALESCE(a.attname, '')::text END
		FROM pg_class t LEFT JOIN pg_attribute a ON a.attrelid = t.oid AND a.attname = 'tenant_id'
		WHERE t.relnamespace = 'public'::regnamespace AND t.relkind = 'r' AND t.relname <> 'schema_migrations'`)
	if err != nil {
		t.Fatal(err)
	}
	var table, column string
	if _, err := pgx.ForEachRow(rows, []any{&table, &column}, func() error {
		tables[table] = column
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for table, column := range tables {
			if column == "" {
				continue // removed with its parent row
			}
			if _, err := store.Exec(context.Background(),
				`DELETE FROM `+table+` WHERE `+column+` = ANY($1::uuid[])`, []string{owner, other}); err != nil {
				t.Errorf("clean up %s: %v", table, err)
			}
		}
	})
	mustExec(ctx, t, store, `INSERT INTO tenants (id, name, slug) VALUES ($1::uuid, $2, $2)`, other, other)

	rowsOf := func(tenantID string) string {
		var parts []string
		for table, column := range tables {
			where := column + ` = '` + tenantID + `'`
			if column == "" {
				where = `r::text LIKE '%` + tenantID + `%'`
			}
			// xmin changes with every write, also one that stores equal values.
			parts = append(parts, `SELECT '`+table+` ' || r.xmin::text || ' ' || r::text AS line FROM `+table+` r WHERE `+where)
		}
		return `SELECT COALESCE(string_agg(line, E'\n' ORDER BY line), '') FROM (` + strings.Join(parts, " UNION ALL ") + `) s`
	}
	rowsSQL, otherRowsSQL := rowsOf(owner), rowsOf(other)
	referencesSQL := scalar[string](ctx, t, store, `
		SELECT 'SELECT COALESCE(string_agg(ref, '', '' ORDER BY ref), '''') FROM (' || string_agg(format(
			'SELECT %L AS ref FROM %s c JOIN %s p ON p.%I = c.%I WHERE c.tenant_id = %L AND p.tenant_id = %L',
			child.relname || '.' || a.attname, child.oid::regclass, parent.oid::regclass, key.attname, a.attname, $1::text, $2::text), ' UNION ALL ') || ') s'
		FROM pg_constraint f
		JOIN pg_class child ON child.oid = f.conrelid
		JOIN pg_class parent ON parent.oid = f.confrelid
		JOIN pg_attribute a ON a.attrelid = f.conrelid AND a.attnum = f.conkey[1]
		JOIN pg_attribute key ON key.attrelid = f.confrelid AND key.attnum = f.confkey[1]
		WHERE f.contype = 'f' AND child.relnamespace = 'public'::regnamespace AND cardinality(f.conkey) = 1
		  AND EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = child.oid AND attname = 'tenant_id')
		  AND EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = parent.oid AND attname = 'tenant_id')`, other, owner)

	errRollback := errors.New("roll back")
	run := func(t *testing.T, name string, call reflect.Value, byArgument, newID bool, tenantID, value string) sweepResult {
		var result sweepResult
		err := store.InTx(ctx, func(txCtx context.Context) error {
			args := []reflect.Value{reflect.ValueOf(txCtx)}
			for n := 1; n < call.Type().NumIn(); n++ {
				args = append(args, sweepArgument(call.Type().In(n), tenantID, value, newID, 0))
			}
			if byArgument {
				args[1] = reflect.ValueOf(tenantID)
			}
			for position, argument := range sweepArguments[name] {
				args[position] = reflect.ValueOf(argument)
			}
			var out []reflect.Value
			if call.Type().IsVariadic() {
				out = call.CallSlice(args)
			} else {
				out = call.Call(args)
			}
			var b strings.Builder
			for _, v := range append(out, args[1:]...) {
				if v.Type() == reflect.TypeFor[error]() {
					result.err, _ = v.Interface().(error)
					continue
				}
				flatten(&b, v)
			}
			result.returned = uuidPattern.ReplaceAllString(b.String(), "<id>")
			// A failed statement ends the transaction, so nothing was stored.
			if err := tracer.conn.QueryRow(txCtx, rowsSQL).Scan(&result.rows); err != nil {
				result.rows = "aborted"
			} else if err := tracer.conn.QueryRow(txCtx, referencesSQL).Scan(&result.references); err != nil {
				t.Fatalf("references: %v", err)
			} else if err := tracer.conn.QueryRow(txCtx, otherRowsSQL).Scan(&result.otherRows); err != nil {
				t.Fatalf("rows of the other tenant: %v", err)
			}
			return errRollback
		})
		if !errors.Is(err, errRollback) {
			t.Fatalf("transaction: %v", err)
		}
		return result
	}
	firstParameter := repositoryParameters(t)
	// each calls visit for every repository method that takes a context.
	each := func(visit func(name string, call reflect.Value, byArgument, record bool)) {
		for _, repo := range repositories(store) {
			value := reflect.ValueOf(repo)
			for i := range value.NumMethod() {
				name := value.Type().Elem().Name() + "." + value.Type().Method(i).Name
				call := value.Method(i)
				if call.Type().NumIn() > 0 && call.Type().In(0) == reflect.TypeFor[context.Context]() {
					visit(name, call, firstParameter[name] == "tenantID", call.Type().NumIn() > 1 && hasTenantField(call.Type().In(1)))
				}
			}
		}
	}
	// The other tenant's answers before the owner has any row. An answer that
	// depends on the owner's rows without naming them, like a total, differs.
	alone := map[string]string{}
	each(func(name string, call reflect.Value, byArgument, record bool) {
		if byArgument || record {
			alone[name] = run(t, name, call, byArgument, false, other, unknown).returned
		}
	})
	mustExec(ctx, t, store, strings.NewReplacer(":owner", owner, ":absent", absentAgent, ":unassigned", unassignedTask).Replace(tenantSweepSQL))

	before := scalar[string](ctx, t, store, rowsSQL)
	otherBefore := scalar[string](ctx, t, store, otherRowsSQL)
	unchanged := func(rows string) bool { return rows == before || rows == "aborted" }

	seen := map[string]bool{}
	each(func(name string, call reflect.Value, byArgument, record bool) {
		t.Run(name, func(t *testing.T) {
			seen[name] = true
			reason, listed := withoutTenant[name]
			if listed != (!byArgument && !record) {
				t.Fatalf("takes a tenant = %v, listed as taking none = %v", byArgument || record, listed)
			}
			if listed {
				t.Skip("takes no tenant: " + reason)
			}
			reached, references, ownErr := false, map[string]bool{}, error(nil)
			for _, newID := range []bool{false, true} {
				if newID && !record {
					continue
				}
				own := run(t, name, call, byArgument, newID, owner, owner)
				foreign := run(t, name, call, byArgument, newID, other, owner)
				missing := run(t, name, call, byArgument, newID, other, unknown)
				if !unchanged(foreign.rows) {
					t.Errorf("another tenant changed the owner's rows:\n%s", changedLines(before, foreign.rows))
				}
				// With an error nothing is returned; with a stored reference the
				// method is on the list below.
				if foreign.returned != missing.returned && foreign.err == nil && foreign.references == "" {
					t.Errorf("another tenant got something else than for an unknown id:\n%s\n%s", foreign.returned, missing.returned)
				}
				if !newID && missing.returned != alone[name] {
					t.Errorf("the answer to another tenant depends on the owner's rows:\n%s\n%s", alone[name], missing.returned)
				}
				// A new record counts when the other tenant could store it.
				stored := foreign.err == nil && foreign.otherRows != otherBefore
				reached = reached || stored || !unchanged(own.rows) || own.returned != missing.returned
				for _, column := range strings.Split(foreign.references, ", ") {
					references[column] = column != ""
				}
				ownErr = errors.Join(ownErr, own.err)
			}
			if _, listed := notReached[name]; listed == reached {
				t.Errorf("the owner's call reached a row = %v, listed as not reached = %v; error: %v", reached, listed, ownErr)
			}
			delete(references, "")
			stored := strings.Join(slices.Sorted(maps.Keys(references)), ", ")
			if stored != storesReference[name] {
				t.Errorf("stored references to another tenant in %q, listed %q", stored, storesReference[name])
			}
		})
	})
	for _, list := range []map[string]string{withoutTenant, notReached, storesReference} {
		for name := range list {
			if !seen[name] {
				t.Errorf("%s is listed but does not exist", name)
			}
		}
	}
}

// TestTagBindingOfAnotherTenant covers a target that already has the tag in
// another tenant: the binding is refused instead of dropped without a word.
func TestTagBindingOfAnotherTenant(t *testing.T) {
	ctx, store := requireDatabase(t)
	repo, target := postgres.NewTagRepo(store), id.NewID()
	t.Cleanup(func() { mustExec(ctx, t, store, `DELETE FROM tag_bindings WHERE target_id=$1`, target) })
	bind := func(tenantID string) error {
		return repo.Bind(ctx, &dtag.Binding{ID: id.NewID(), TenantID: tenantID, TagKey: "bug", TargetType: dtag.TargetEntity,
			TargetID: target, CreatedBy: "test", CreatedAt: time.Now()})
	}
	if first, again := bind(seedTenantID), bind(seedTenantID); first != nil || again != nil {
		t.Errorf("bind twice = %v, %v, want no error", first, again)
	}
	if err := bind(id.NewID()); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("bind for another tenant = %v, want not found", err)
	}
}

var uuidPattern = regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)

// repositoryParameters reads the name of the first parameter after the
// context of every repository method; reflection does not know names.
func repositoryParameters(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("../../internal/infrastructure/postgres/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("repository sources: %d files, %v", len(files), err)
	}
	out := map[string]string{}
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Type.Params.List) < 2 || len(fn.Type.Params.List[1].Names) == 0 {
				continue
			}
			if star, ok := fn.Recv.List[0].Type.(*ast.StarExpr); ok {
				out[fmt.Sprint(star.X)+"."+fn.Name.Name] = fn.Type.Params.List[1].Names[0].Name
			}
		}
	}
	return out
}

func hasTenantField(typ reflect.Type) bool {
	for typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return false
	}
	_, ok := typ.FieldByName("TenantID")
	return ok
}

// sweepArgument builds an argument in which every string is value, except the
// tenant of a record and, with newID, its own id and keys. Filters and optional
// arguments stay empty and pages start at the first row.
func sweepArgument(typ reflect.Type, tenantID, value string, newID bool, depth int) reflect.Value {
	out := reflect.New(typ).Elem()
	switch {
	case typ == reflect.TypeFor[time.Time](), typ.Kind() == reflect.Func:
		return placeholder(typ, depth)
	case typ == reflect.TypeFor[json.RawMessage]():
		out.SetBytes([]byte(`{"task_id":"` + value + `","board_id":"` + value + `"}`))
		return out
	case strings.HasSuffix(typ.Name(), "Filter"), depth == 0 && typ.Kind() == reflect.Pointer && typ.Elem().Kind() == reflect.String:
		return out
	case strings.HasSuffix(typ.PkgPath(), "/pagination"):
		if limit := out.FieldByName("Limit"); limit.IsValid() {
			limit.SetInt(50)
		}
		return out
	}
	switch typ.Kind() {
	case reflect.String:
		out.SetString(value)
	case reflect.Pointer:
		if depth < 4 {
			out.Set(reflect.New(typ.Elem()))
			out.Elem().Set(sweepArgument(typ.Elem(), tenantID, value, newID, depth+1))
		}
	case reflect.Slice:
		if depth < 4 {
			out.Set(reflect.Append(out, sweepArgument(typ.Elem(), tenantID, value, newID, depth+1)))
		}
	case reflect.Struct:
		for i := range typ.NumField() {
			field := typ.Field(i)
			switch {
			case !field.IsExported():
			case field.Name == "TenantID":
				out.Field(i).SetString(tenantID)
			case slices.Contains([]string{"ID", "Name", "TagKey", "TypeKey", "Prefix"}, field.Name) && newID:
				out.Field(i).SetString(id.NewID())
			case newID && sweepNewKeys[typ.Name()+"."+field.Name] != "":
				out.Field(i).SetString(sweepNewKeys[typ.Name()+"."+field.Name])
			case field.Name == "Version" && newID && field.Type.Kind() == reflect.Int:
				out.Field(i).SetInt(7) // the fixture has versions 1 and 2
			case field.Name == "EndsAt":
				out.Field(i).Set(reflect.ValueOf(time.Now().Add(time.Hour)))
			default:
				if fixed, ok := sweepFields[typ.Name()+"."+field.Name]; ok && field.Type.Kind() == reflect.String {
					out.Field(i).SetString(fixed)
					continue
				}
				out.Field(i).Set(sweepArgument(field.Type, tenantID, value, newID, depth+1))
			}
		}
	default:
		return placeholder(typ, depth)
	}
	return out
}

// flatten writes a value without what differs from call to call.
func flatten(b *strings.Builder, v reflect.Value) {
	if v.Type() == reflect.TypeFor[time.Time]() {
		fmt.Fprintf(b, "time:%v ", !v.Interface().(time.Time).IsZero())
		return
	}
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			b.WriteString("nil ")
			return
		}
		flatten(b, v.Elem())
	case reflect.Slice:
		if raw, ok := v.Interface().(json.RawMessage); ok {
			fmt.Fprintf(b, "%s ", raw)
			return
		}
		fmt.Fprintf(b, "[%d: ", v.Len())
		for i := range v.Len() {
			flatten(b, v.Index(i))
		}
		b.WriteString("] ")
	case reflect.Struct:
		b.WriteString("{")
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				flatten(b, v.Field(i))
			}
		}
		b.WriteString("} ")
	case reflect.Func:
	default:
		fmt.Fprintf(b, "%v ", v.Interface())
	}
}

func changedLines(before, after string) string {
	var out []string
	for _, line := range strings.Split(before, "\n") {
		if !strings.Contains(after, line) {
			out = append(out, "- "+line)
		}
	}
	for _, line := range strings.Split(after, "\n") {
		if !strings.Contains(before, line) {
			out = append(out, "+ "+line)
		}
	}
	return strings.Join(out, "\n")
}

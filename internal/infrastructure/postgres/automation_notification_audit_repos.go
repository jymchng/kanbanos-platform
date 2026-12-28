package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	appaudit "github.com/kanbanos/platform/internal/application/audit"
	daudit "github.com/kanbanos/platform/internal/domain/audit"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// AutomationRepo implements application/automation.Repository.
type AutomationRepo struct {
	store *Store
}

func NewAutomationRepo(store *Store) *AutomationRepo { return &AutomationRepo{store: store} }

// requireBoards checks the boards that the rule's settings name. Those the rule
// already had are left alone: a board may be gone, and the rule must stay
// editable.
func (r *AutomationRepo) requireBoards(ctx context.Context, a *dautomation.Definition, stored []string) error {
	var refs []reference
	for _, boardID := range a.BoardIDs() {
		if !slices.Contains(stored, boardID) {
			refs = append(refs, reference{aBoard, "board_id", &boardID})
		}
	}
	return r.store.requireReferences(ctx, a.TenantID, refs...)
}

func (r *AutomationRepo) CreateDefinition(ctx context.Context, a *dautomation.Definition) error {
	if err := r.store.requireWorkspace(ctx, a.TenantID, a.WorkspaceID); err != nil {
		return err
	}
	if err := r.requireBoards(ctx, a, nil); err != nil {
		return err
	}
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO automation_definitions (id, tenant_id, workspace_id, key, name, description, enabled, trigger, conditions, actions, execution_policy, created_by, created_at, updated_at, updated_by, scheduled_from)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$14)`,
		a.ID, a.TenantID, interfaceOrNil(a.WorkspaceID), a.Key, a.Name, a.Description, a.Enabled,
		jsonOrObject(mustJSON(a.Trigger)), jsonArray(mustJSON(a.Conditions)), jsonArray(mustJSON(a.Actions)),
		jsonOrObject(mustJSON(a.Policy)), a.CreatedBy, a.CreatedAt, a.UpdatedAt, a.UpdatedBy)
	if uniqueViolation(err) {
		return apperrors.Conflict("automation key already exists")
	}
	return wrapQuery(err, "create automation")
}

func scanAutomation(row pgxRow) (*dautomation.Definition, error) {
	var a dautomation.Definition
	var workspaceID *string
	var trigger, conditions, actions, policy []byte
	if err := row.Scan(&a.ID, &a.TenantID, &workspaceID, &a.Key, &a.Name, &a.Description, &a.Enabled,
		&trigger, &conditions, &actions, &policy, &a.CreatedBy, &a.CreatedAt, &a.UpdatedAt, &a.Version, &a.UpdatedBy, &a.ScheduledFrom); err != nil {
		return nil, wrapQuery(err, "automation definition")
	}
	a.WorkspaceID = workspaceID
	_ = jsonUnmarshal(trigger, &a.Trigger)
	_ = jsonUnmarshal(conditions, &a.Conditions)
	_ = jsonUnmarshal(actions, &a.Actions)
	_ = jsonUnmarshal(policy, &a.Policy)
	return &a, nil
}

const autoCols = `id, tenant_id, workspace_id, key, name, description, enabled, trigger, conditions, actions, execution_policy, created_by, created_at, updated_at, version, updated_by, scheduled_from`

func (r *AutomationRepo) GetDefinition(ctx context.Context, tenantID, automationID string) (*dautomation.Definition, error) {
	return scanAutomation(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+autoCols+` FROM automation_definitions WHERE tenant_id=$1 AND id=$2`, tenantID, automationID))
}

func (r *AutomationRepo) GetDefinitionByKey(ctx context.Context, tenantID, key string) (*dautomation.Definition, error) {
	return scanAutomation(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+autoCols+` FROM automation_definitions WHERE tenant_id=$1 AND key=$2`, tenantID, key))
}

func (r *AutomationRepo) ListDefinitions(ctx context.Context, tenantID string, page pagination.PageRequest) ([]dautomation.Definition, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM automation_definitions WHERE tenant_id=$1`, tenantID).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count automations")
	}
	rows, err := db.Query(ctx, `SELECT `+autoCols+` FROM automation_definitions WHERE tenant_id=$1
		ORDER BY created_at LIMIT $2 OFFSET $3`, tenantID, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "list automations")
	}
	defer rows.Close()
	var out []dautomation.Definition
	for rows.Next() {
		a, err := scanAutomation(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *a)
	}
	return out, total, wrapQuery(rows.Err(), "list automations")
}

func (r *AutomationRepo) updateDefinition(ctx context.Context, a *dautomation.Definition) error {
	if len(a.BoardIDs()) > 0 {
		stored, err := r.GetDefinition(ctx, a.TenantID, a.ID)
		if err != nil {
			return err
		}
		if err := r.requireBoards(ctx, a, stored.BoardIDs()); err != nil {
			return err
		}
	}
	db := r.store.db(ctx)
	err := db.QueryRow(ctx, `
		UPDATE automation_definitions SET name=$3, description=$4, enabled=$5, trigger=$6, conditions=$7,
			actions=$8, execution_policy=$9, updated_at=$10, version=version+1, updated_by=$11,
			scheduled_from=CASE WHEN trigger IS DISTINCT FROM $6::jsonb OR ($5 AND NOT enabled) THEN $10 ELSE scheduled_from END
		WHERE tenant_id=$1 AND id=$2 RETURNING version`,
		a.TenantID, a.ID, a.Name, a.Description, a.Enabled, jsonOrObject(mustJSON(a.Trigger)),
		jsonArray(mustJSON(a.Conditions)), jsonArray(mustJSON(a.Actions)), jsonOrObject(mustJSON(a.Policy)), a.UpdatedAt, a.UpdatedBy).Scan(&a.Version)
	return wrapQuery(err, "update automation")
}

func (r *AutomationRepo) UpdateDefinition(ctx context.Context, a *dautomation.Definition) error {
	return r.updateDefinition(ctx, a)
}

// UpdateDefinitionWithRoutingAudit saves the policy and its audit row together,
// so a recorded change always matches the stored routing.
func (r *AutomationRepo) UpdateDefinitionWithRoutingAudit(ctx context.Context, a *dautomation.Definition, entry *dautomation.RoutingAudit) error {
	return r.store.InTx(ctx, func(txCtx context.Context) error {
		if err := r.updateDefinition(txCtx, a); err != nil {
			return err
		}
		before, _ := json.Marshal(entry.Before)
		after, _ := json.Marshal(entry.After)
		_, err := r.store.db(txCtx).Exec(txCtx, `
			INSERT INTO automation_routing_audit
				(id, tenant_id, automation_id, actor_id, actor_type, before, after, changed_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
			entry.ID, entry.TenantID, entry.AutomationID, entry.ActorID, entry.ActorType, before, after, entry.ChangedAt)
		return wrapQuery(err, "record routing audit")
	})
}

// PruneRoutingAudit deletes entries older than `before`, bounded by limit,
// while always keeping the newest entry of each automation (even when that
// newest entry is itself older than the cutoff).
func (r *AutomationRepo) PruneRoutingAudit(ctx context.Context, before time.Time, limit int) (int64, error) {
	if limit <= 0 {
		limit = 1000
	}
	ct, err := r.store.db(ctx).Exec(ctx, `
		DELETE FROM automation_routing_audit
		WHERE id IN (
			SELECT id FROM (
				SELECT id, changed_at, row_number() OVER (
					PARTITION BY tenant_id, automation_id
					ORDER BY changed_at DESC, id DESC
				) AS rn
				FROM automation_routing_audit
			) ranked
			WHERE rn > 1 AND changed_at < $1
			LIMIT $2
		)`, before, limit)
	if err != nil {
		return 0, wrapQuery(err, "prune routing audit")
	}
	return ct.RowsAffected(), nil
}

func (r *AutomationRepo) ListRoutingAudit(ctx context.Context, tenantID, automationID string, filter dautomation.RoutingAuditFilter, page pagination.PageRequest) ([]dautomation.RoutingAudit, int64, error) {
	where := `tenant_id=$1 AND automation_id=$2`
	args := []any{tenantID, automationID}
	if filter.ActorID != "" {
		args = append(args, filter.ActorID)
		where += fmt.Sprintf(` AND actor_id=$%d`, len(args))
	}
	if filter.From != nil {
		args = append(args, *filter.From)
		where += fmt.Sprintf(` AND changed_at >= $%d`, len(args))
	}
	if filter.To != nil {
		args = append(args, *filter.To)
		where += fmt.Sprintf(` AND changed_at <= $%d`, len(args))
	}
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM automation_routing_audit WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count routing audit")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `
		SELECT id, tenant_id, automation_id, actor_id, actor_type, before, after, changed_at
		FROM automation_routing_audit WHERE `+where+`
		ORDER BY changed_at DESC, id DESC LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list routing audit")
	}
	defer rows.Close()
	out := []dautomation.RoutingAudit{}
	for rows.Next() {
		var entry dautomation.RoutingAudit
		var before, after []byte
		if err := rows.Scan(&entry.ID, &entry.TenantID, &entry.AutomationID, &entry.ActorID, &entry.ActorType, &before, &after, &entry.ChangedAt); err != nil {
			return nil, 0, err
		}
		_ = json.Unmarshal(before, &entry.Before)
		_ = json.Unmarshal(after, &entry.After)
		out = append(out, entry)
	}
	return out, total, wrapQuery(rows.Err(), "list routing audit")
}

func (r *AutomationRepo) DeleteDefinition(ctx context.Context, tenantID, automationID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `DELETE FROM automation_definitions WHERE tenant_id=$1 AND id=$2`, tenantID, automationID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("automation")
	}
	return wrapQuery(err, "delete automation")
}

// ListEnabled returns the rules in a fixed order. Workers hold the rows of the
// rules they run until the event is done, so they must take them in one order.
func (r *AutomationRepo) ListEnabled(ctx context.Context, tenantID string) ([]dautomation.Definition, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+autoCols+` FROM automation_definitions WHERE tenant_id=$1 AND enabled=TRUE ORDER BY created_at, id`, tenantID)
	if err != nil {
		return nil, wrapQuery(err, "list enabled automations")
	}
	defer rows.Close()
	out := []dautomation.Definition{}
	for rows.Next() {
		a, err := scanAutomation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, wrapQuery(rows.Err(), "list enabled automations")
}

// ListEnabledByTrigger returns every enabled rule of a trigger type across
// tenants; the worker's stale scan has no tenant to scope to.
func (r *AutomationRepo) ListEnabledByTrigger(ctx context.Context, trigger string) ([]dautomation.Definition, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+autoCols+` FROM automation_definitions
		 WHERE enabled=TRUE AND trigger->>'type'=$1 ORDER BY created_at`, trigger)
	if err != nil {
		return nil, wrapQuery(err, "list enabled automations")
	}
	defer rows.Close()
	out := []dautomation.Definition{}
	for rows.Next() {
		a, err := scanAutomation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, wrapQuery(rows.Err(), "list enabled automations")
}

func (r *AutomationRepo) CreateRun(ctx context.Context, run *dautomation.Run) error {
	db := r.store.db(ctx)
	var taskID any
	if run.TaskID != "" {
		taskID = run.TaskID
	}
	ct, err := db.Exec(ctx, `
		INSERT INTO automation_runs (id, tenant_id, automation_id, trigger_event, trigger_type, task_id,
			status, actions_run, error, dry_run, action_results, origin_run_id, kind, actor_id, started_at, finished_at,
			automation_key, saved_by)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)
		ON CONFLICT DO NOTHING`,
		run.ID, run.TenantID, run.AutomationID, run.TriggerEvent, run.TriggerType, taskID,
		run.Status, run.ActionsRun, run.Error, run.DryRun, jsonArray(mustJSON(run.ActionResults)),
		interfaceOrNilRun(run.OriginRunID), defaultKind(run.Kind), run.ActorID, run.StartedAt, timePtr(run.FinishedAt), run.AutomationKey, run.SavedBy)
	if err != nil {
		return wrapQuery(err, "create automation run")
	}
	if ct.RowsAffected() == 0 {
		// Another worker recorded this stale run first, or a retry/replay of
		// the same run is already in flight (partial unique indexes).
		return apperrors.Conflict("automation run already recorded")
	}
	return nil
}

func interfaceOrNilRun(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func defaultKind(kind string) string {
	if kind == "" {
		return "run"
	}
	return kind
}

func (r *AutomationRepo) FinishRun(ctx context.Context, run *dautomation.Run) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		UPDATE automation_runs SET status=$3, actions_run=$4, error=$5, action_results=$6, finished_at=$7
		WHERE tenant_id=$1 AND id=$2`,
		run.TenantID, run.ID, run.Status, run.ActionsRun, run.Error,
		jsonArray(mustJSON(run.ActionResults)), timePtr(run.FinishedAt))
	if err != nil {
		return wrapQuery(err, "finish automation run")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("automation run")
	}
	return nil
}

// FailAbandonedRuns ends child runs whose process died before recording them.
// Until then the partial unique index refuses every retry of the origin run.
func (r *AutomationRepo) FailAbandonedRuns(ctx context.Context, tenantID, originRunID string, startedBefore time.Time) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		UPDATE automation_runs SET status='failed', error='the process stopped before it recorded this run', finished_at=now()
		WHERE tenant_id=$1 AND origin_run_id=$2 AND status='running' AND started_at < $3`,
		tenantID, originRunID, startedBefore)
	return wrapQuery(err, "end abandoned automation runs")
}

// CountRunsSince counts for max_runs_per_hour; a dry run does nothing and does
// not use up the limit.
func (r *AutomationRepo) CountRunsSince(ctx context.Context, automationID string, since time.Time) (int, error) {
	var n int
	err := r.store.db(ctx).QueryRow(ctx,
		`SELECT count(*) FROM automation_runs WHERE automation_id=$1 AND started_at >= $2 AND NOT dry_run`, automationID, since).Scan(&n)
	return n, wrapQuery(err, "count automation runs")
}

func (r *AutomationRepo) ListRuns(
	ctx context.Context,
	tenantID, automationID string,
	filter dautomation.RunFilter,
	scope dpolicy.ReadScope,
	page pagination.PageRequest,
) ([]dautomation.Run, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1 AND automation_id=$2`
	args := []any{tenantID, automationID}
	add := func(clause string, value any) {
		args = append(args, value)
		where += fmt.Sprintf(clause, len(args))
	}
	if filter.Status != "" {
		add(` AND status=$%d`, filter.Status)
	}
	if filter.Trigger != "" {
		add(` AND (trigger_type=$%[1]d OR trigger_event ILIKE '%%'||$%[1]d||'%%')`, filter.Trigger)
	}
	if filter.TaskID != "" {
		add(` AND task_id=$%d::uuid`, filter.TaskID)
	}
	if filter.DryRun != nil {
		add(` AND dry_run=$%d`, *filter.DryRun)
	}
	if filter.From != nil {
		add(` AND started_at >= $%d`, *filter.From)
	}
	if filter.To != nil {
		add(` AND started_at < $%d`, *filter.To)
	}
	where += readableTaskRef(scope, "automation_runs", &args)

	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM automation_runs WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count automation runs")
	}
	pageArgs := append(append([]any{}, args...), page.Limit, page.Offset)
	rows, err := db.Query(ctx, `
		SELECT `+runCols+`
		FROM automation_runs WHERE `+where+`
		ORDER BY started_at DESC, id DESC LIMIT $`+fmt.Sprint(len(pageArgs)-1)+` OFFSET $`+fmt.Sprint(len(pageArgs)), pageArgs...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list automation runs")
	}
	defer rows.Close()
	out := []dautomation.Run{}
	for rows.Next() {
		run, err := scanRun(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *run)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, wrapQuery(err, "list automation runs")
	}
	rows.Close()
	return out, total, r.addUndeliveredAlerts(ctx, tenantID, out)
}

// privateParts matches email addresses, which only the recipient may see, and
// the quoted URL of a webhook, which only administrators may see. Everybody who
// can open the rule sees its runs.
var privateParts = regexp.MustCompile(`((?:Get|Post) )"[^"]*"|[^\s<>"]+@[^\s<>"]+`)

// addUndeliveredAlerts tells each run which of its alerts were given up. An
// email or webhook alert has left the alert queue when its own queue gives up.
func (r *AutomationRepo) addUndeliveredAlerts(ctx context.Context, tenantID string, runs []dautomation.Run) error {
	if len(runs) == 0 {
		return nil
	}
	ids := make([]string, len(runs))
	byID := map[string]*dautomation.Run{}
	for i := range runs {
		ids[i] = runs[i].ID
		byID[runs[i].ID] = &runs[i]
	}
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT d.run_id, d.alert->>'kind', d.channel, COALESCE(w.endpoint_id::text, d.recipient),
		       COALESCE(e.last_error, w.last_error || CASE WHEN w.response_status > 0 THEN ' (' || w.response_status || ')' ELSE '' END, d.last_error)
		FROM automation_alert_deliveries d
		LEFT JOIN email_deliveries e ON e.id = d.id AND e.status = 'dead_letter'
		LEFT JOIN webhook_deliveries w ON w.event_id = d.id::text AND w.status = 'dead_letter'
		WHERE d.tenant_id = $1 AND d.run_id = ANY($2::uuid[])
		  AND (d.status = 'dead_letter' OR e.id IS NOT NULL OR w.id IS NOT NULL)
		ORDER BY d.created_at, d.id, w.id`, tenantID, ids)
	if err != nil {
		return wrapQuery(err, "undelivered automation alerts")
	}
	defer rows.Close()
	for rows.Next() {
		var runID string
		var alert dautomation.UndeliveredAlert
		if err := rows.Scan(&runID, &alert.Kind, &alert.Channel, &alert.Recipient, &alert.Reason); err != nil {
			return wrapQuery(err, "undelivered automation alert row")
		}
		alert.Reason = privateParts.ReplaceAllString(alert.Reason, "$1(hidden)")
		byID[runID].UndeliveredAlerts = append(byID[runID].UndeliveredAlerts, alert)
	}
	return wrapQuery(rows.Err(), "undelivered automation alert row")
}

const runCols = `id, tenant_id, automation_id, trigger_event, trigger_type, task_id, status, actions_run,
	error, dry_run, action_results, origin_run_id, kind, actor_id, started_at, finished_at, automation_key, saved_by`

func scanRun(row pgxRow) (*dautomation.Run, error) {
	var run dautomation.Run
	var taskID, originRunID *string
	var finishedAt *time.Time
	var actionResults []byte
	if err := row.Scan(&run.ID, &run.TenantID, &run.AutomationID, &run.TriggerEvent, &run.TriggerType,
		&taskID, &run.Status, &run.ActionsRun, &run.Error, &run.DryRun, &actionResults,
		&originRunID, &run.Kind, &run.ActorID, &run.StartedAt, &finishedAt, &run.AutomationKey, &run.SavedBy); err != nil {
		return nil, wrapQuery(err, "automation run row")
	}
	if taskID != nil {
		run.TaskID = *taskID
	}
	if originRunID != nil {
		run.OriginRunID = *originRunID
	}
	run.FinishedAt = finishedAt
	_ = jsonUnmarshal(actionResults, &run.ActionResults)
	return &run, nil
}

func (r *AutomationRepo) GetRun(ctx context.Context, tenantID, runID string, scope dpolicy.ReadScope) (*dautomation.Run, error) {
	args := []any{tenantID, runID}
	run, err := scanRun(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+runCols+` FROM automation_runs WHERE tenant_id=$1 AND id=$2`+readableTaskRef(scope, "automation_runs", &args), args...))
	if err != nil {
		return nil, err
	}
	runs := []dautomation.Run{*run}
	return &runs[0], r.addUndeliveredAlerts(ctx, tenantID, runs)
}

func scanAlertState(row pgxRow) (*dautomation.AlertState, error) {
	var state dautomation.AlertState
	var lastRunID *string
	var openedAt, lastNotifiedAt, resolvedAt, mutedUntil, lastDigestAt, escalatedAt *time.Time
	if err := row.Scan(&state.AutomationID, &state.TenantID, &state.Status, &state.ConsecutiveFailures,
		&lastRunID, &openedAt, &lastNotifiedAt, &resolvedAt, &mutedUntil, &state.MuteReason,
		&state.PendingAlerts, &lastDigestAt, &escalatedAt, &state.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "automation alert state")
	}
	if lastRunID != nil {
		state.LastRunID = *lastRunID
	}
	state.OpenedAt, state.LastNotifiedAt, state.ResolvedAt = openedAt, lastNotifiedAt, resolvedAt
	state.MutedUntil, state.LastDigestAt, state.EscalatedAt = mutedUntil, lastDigestAt, escalatedAt
	return &state, nil
}

// RecordAlertFailure atomically increments the consecutive-failure counter and
// (re)opens the alert. The returned state is the one the caller must threshold.
func (r *AutomationRepo) RecordAlertFailure(
	ctx context.Context,
	tenantID, automationID, runID string,
	now time.Time,
) (*dautomation.AlertState, error) {
	return scanAlertState(r.store.db(ctx).QueryRow(ctx, `
		INSERT INTO automation_alert_state
			(id, tenant_id, automation_id, status, consecutive_failures, last_run_id, opened_at, updated_at)
		SELECT gen_random_uuid(), d.tenant_id, d.id, 'open', 1, $3::uuid, $4::timestamptz, $4::timestamptz
		FROM automation_definitions d WHERE d.tenant_id=$1 AND d.id=$2
		ON CONFLICT (automation_id) DO UPDATE SET
			tenant_id = EXCLUDED.tenant_id,
			status = 'open',
			consecutive_failures = automation_alert_state.consecutive_failures + 1,
			last_run_id = EXCLUDED.last_run_id,
			opened_at = COALESCE(automation_alert_state.opened_at, EXCLUDED.opened_at),
			resolved_at = NULL,
			updated_at = EXCLUDED.updated_at
		RETURNING automation_id, tenant_id, status, consecutive_failures, last_run_id,
		          opened_at, last_notified_at, resolved_at, muted_until, mute_reason, pending_alerts, last_digest_at, escalated_at, updated_at`,
		tenantID, automationID, runID, now))
}

// ClaimAlertNotification takes the one notification slot in the cooldown
// window. Several workers can race; only one UPDATE matches.
func (r *AutomationRepo) ClaimAlertNotification(
	ctx context.Context,
	automationID string,
	notBefore, now time.Time,
) (bool, error) {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE automation_alert_state SET last_notified_at=$3, updated_at=$3
		WHERE automation_id=$1 AND status='open'
		  AND (last_notified_at IS NULL OR last_notified_at <= $2)`, automationID, notBefore, now)
	if err != nil {
		return false, wrapQuery(err, "claim automation alert")
	}
	return ct.RowsAffected() > 0, nil
}

// ResolveAlert closes an open alert exactly once; true means the caller sends
// the recovery notice.
func (r *AutomationRepo) ResolveAlert(ctx context.Context, automationID string, now time.Time) (bool, error) {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE automation_alert_state
		SET status='resolved', resolved_at=$2, updated_at=$2, consecutive_failures=0,
		    pending_alerts=0, escalated_at=NULL
		WHERE automation_id=$1 AND status='open'`, automationID, now)
	if err != nil {
		return false, wrapQuery(err, "resolve automation alert")
	}
	return ct.RowsAffected() > 0, nil
}

func (r *AutomationRepo) GetAlertState(ctx context.Context, tenantID, automationID string) (*dautomation.AlertState, error) {
	return scanAlertState(r.store.db(ctx).QueryRow(ctx, `
		SELECT automation_id, tenant_id, status, consecutive_failures, last_run_id,
		       opened_at, last_notified_at, resolved_at, muted_until, mute_reason, pending_alerts, last_digest_at, escalated_at, updated_at
		FROM automation_alert_state WHERE tenant_id=$1 AND automation_id=$2`, tenantID, automationID))
}

// SetAlertMute upserts the snooze of one of the tenant's automations; any
// other id is not found. A nil until clears it.
func (r *AutomationRepo) SetAlertMute(
	ctx context.Context,
	tenantID, automationID string,
	until *time.Time,
	reason string,
	now time.Time,
) (*dautomation.AlertState, error) {
	state, err := scanAlertState(r.store.db(ctx).QueryRow(ctx, `
		INSERT INTO automation_alert_state (id, tenant_id, automation_id, status, muted_until, mute_reason, updated_at)
		SELECT gen_random_uuid(), d.tenant_id, d.id, 'resolved', $3::timestamptz, $4, $5
		FROM automation_definitions d WHERE d.tenant_id=$1 AND d.id=$2
		ON CONFLICT (automation_id) DO UPDATE SET
			tenant_id = EXCLUDED.tenant_id,
			muted_until = EXCLUDED.muted_until,
			mute_reason = EXCLUDED.mute_reason,
			updated_at = EXCLUDED.updated_at
		RETURNING automation_id, tenant_id, status, consecutive_failures, last_run_id,
		          opened_at, last_notified_at, resolved_at, muted_until, mute_reason, pending_alerts, last_digest_at, escalated_at, updated_at`,
		tenantID, automationID, until, reason, now))
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, errNotFound("automation definition")
	}
	return state, err
}

func (r *AutomationRepo) AddAlertHistory(ctx context.Context, entry *dautomation.AlertHistory) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO automation_alert_history
			(id, tenant_id, automation_id, run_id, kind, channels, recipients, suppressed, detail, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		entry.ID, entry.TenantID, entry.AutomationID, interfaceOrNilRun(entry.RunID), entry.Kind,
		entry.Channels, entry.Recipients, entry.Suppressed, entry.Detail, entry.CreatedAt)
	return wrapQuery(err, "record automation alert history")
}

func (r *AutomationRepo) ListAlertHistory(
	ctx context.Context,
	tenantID, automationID string,
	page pagination.PageRequest,
) ([]dautomation.AlertHistory, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx,
		`SELECT count(*) FROM automation_alert_history WHERE tenant_id=$1 AND automation_id=$2`,
		tenantID, automationID).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count automation alert history")
	}
	rows, err := db.Query(ctx, `
		SELECT id, tenant_id, automation_id, run_id, kind, channels, recipients, suppressed, detail, created_at
		FROM automation_alert_history
		WHERE tenant_id=$1 AND automation_id=$2
		ORDER BY created_at DESC, id DESC LIMIT $3 OFFSET $4`,
		tenantID, automationID, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "list automation alert history")
	}
	defer rows.Close()
	out := []dautomation.AlertHistory{}
	for rows.Next() {
		var entry dautomation.AlertHistory
		var runID *string
		if err := rows.Scan(&entry.ID, &entry.TenantID, &entry.AutomationID, &runID, &entry.Kind,
			&entry.Channels, &entry.Recipients, &entry.Suppressed, &entry.Detail, &entry.CreatedAt); err != nil {
			return nil, 0, wrapQuery(err, "automation alert history row")
		}
		if runID != nil {
			entry.RunID = *runID
		}
		out = append(out, entry)
	}
	return out, total, wrapQuery(rows.Err(), "automation alert history row")
}

// InTx runs fn in one transaction that the repository joins through ctx.
func (r *AutomationRepo) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return r.store.InTx(ctx, fn)
}

// IncrementPendingAlert adds one batched alert and returns the pending count.
func (r *AutomationRepo) IncrementPendingAlert(ctx context.Context, automationID string) (int, error) {
	var pending int
	err := r.store.db(ctx).QueryRow(ctx, `
		UPDATE automation_alert_state SET pending_alerts = pending_alerts + 1, updated_at = now()
		WHERE automation_id=$1 RETURNING pending_alerts`, automationID).Scan(&pending)
	return pending, wrapQuery(err, "increment pending alerts")
}

// ClaimDigest takes the pending alerts for a due digest window and sends them,
// all or nothing. The row stays locked until then: another worker waits and
// finds nothing due, and an alert that arrives meanwhile counts for the next
// digest. So send must only write to the database, through its context.
func (r *AutomationRepo) ClaimDigest(
	ctx context.Context,
	automationID string,
	windowStart, now time.Time,
	send func(ctx context.Context, count int) error,
) (bool, error) {
	claimed := false
	err := r.store.InTx(ctx, func(ctx context.Context) error {
		var count int
		err := r.store.db(ctx).QueryRow(ctx, `
			WITH due AS (
				SELECT automation_id, pending_alerts FROM automation_alert_state
				WHERE automation_id=$1 AND pending_alerts > 0
				  AND (last_digest_at IS NULL OR last_digest_at < $2)
				FOR UPDATE
			), claimed AS (
				UPDATE automation_alert_state s
				SET pending_alerts=0, last_digest_at=$3, updated_at=$3
				FROM due WHERE s.automation_id = due.automation_id
				RETURNING due.pending_alerts
			)
			SELECT pending_alerts FROM claimed`, automationID, windowStart, now).Scan(&count)
		if err == pgx.ErrNoRows {
			return nil
		}
		if err != nil {
			return wrapQuery(err, "claim alert digest")
		}
		claimed = true
		return send(ctx, count)
	})
	return claimed && err == nil, err
}

// ClaimEscalation takes the once-per-open-alert escalation slot.
func (r *AutomationRepo) ClaimEscalation(ctx context.Context, automationID string, now time.Time) (bool, error) {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE automation_alert_state SET escalated_at=$2, updated_at=$2
		WHERE automation_id=$1 AND status='open' AND escalated_at IS NULL`, automationID, now)
	if err != nil {
		return false, wrapQuery(err, "claim alert escalation")
	}
	return ct.RowsAffected() > 0, nil
}

// TaskAlertContext loads the task attributes used by alert routing.
func (r *AutomationRepo) TaskAlertContext(ctx context.Context, tenantID, taskID string) (*dautomation.AlertTaskContext, error) {
	var task dautomation.AlertTaskContext
	var assignees []byte
	err := r.store.db(ctx).QueryRow(ctx, `
		SELECT id, COALESCE(board_id::text, ''), COALESCE(priority, ''), type_key, assignee_ids
		FROM tasks WHERE tenant_id=$1 AND id=$2`, tenantID, taskID).
		Scan(&task.TaskID, &task.BoardID, &task.Priority, &task.TypeKey, &assignees)
	if err != nil {
		return nil, wrapQuery(err, "task alert context")
	}
	_ = jsonUnmarshal(assignees, &task.AssigneeIDs)
	return &task, nil
}

// ForEachPendingDigestState calls fn for each state with batched notices
// waiting. It reads them all first, because fn needs a connection of its own.
func (r *AutomationRepo) ForEachPendingDigestState(ctx context.Context, fn func(dautomation.AlertState) error) error {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT automation_id, tenant_id, status, consecutive_failures, last_run_id,
		       opened_at, last_notified_at, resolved_at, muted_until, mute_reason,
		       pending_alerts, last_digest_at, escalated_at, updated_at
		FROM automation_alert_state
		WHERE pending_alerts > 0 AND status='open'
		ORDER BY updated_at`)
	if err != nil {
		return wrapQuery(err, "list pending digest states")
	}
	defer rows.Close()
	var states []dautomation.AlertState
	for rows.Next() {
		state, err := scanAlertState(rows)
		if err != nil {
			return err
		}
		states = append(states, *state)
	}
	if err := rows.Err(); err != nil {
		return wrapQuery(err, "list pending digest states")
	}
	rows.Close()
	for _, state := range states {
		if err := fn(state); err != nil {
			return err
		}
	}
	return nil
}

// NotificationRepo implements application/notification.Repository.
type NotificationRepo struct {
	store *Store
}

func NewNotificationRepo(store *Store) *NotificationRepo { return &NotificationRepo{store: store} }

func (r *NotificationRepo) CreateNotification(ctx context.Context, n *dnotification.Notification) error {
	db := r.store.db(ctx)
	// pg_notify wakes the server's WebSocket hub if and when the row commits.
	_, err := db.Exec(ctx, `
		WITH inserted AS (
			INSERT INTO notifications (id, tenant_id, recipient_id, channel, type, title, body, resource_type, resource_id, read, created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
			ON CONFLICT (id) DO NOTHING
			RETURNING id)
		SELECT pg_notify('`+NotificationsChannel+`', '') FROM inserted`,
		n.ID, n.TenantID, n.RecipientID, n.Channel, n.Type, n.Title, n.Body, n.ResourceType, n.ResourceID, n.Read, n.CreatedAt)
	return wrapQuery(err, "create notification")
}

func (r *NotificationRepo) ListNotifications(ctx context.Context, tenantID, recipientID string, filter dnotification.InboxFilter, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dnotification.Notification, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1 AND recipient_id=$2`
	args := []any{tenantID, recipientID}
	switch filter.Category {
	case dnotification.InboxUnread:
		where += ` AND read=FALSE`
	case dnotification.InboxMentioned:
		args = append(args, []string{dnotification.EventMentioned, dnotification.EventCommentCreated})
		where += ` AND type = ANY($` + itoaArg(len(args)) + `)`
	case dnotification.InboxAssigned:
		args = append(args, dnotification.EventAssigned)
		where += ` AND type = $` + itoaArg(len(args))
	case dnotification.InboxReviewRequested:
		args = append(args, dnotification.EventApprovalReq)
		where += ` AND type = $` + itoaArg(len(args))
	}
	if filter.UnreadOnly && filter.Category != dnotification.InboxUnread {
		where += ` AND read=FALSE`
	}
	where += readableResource(scope, "notifications", &args)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count notifications")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `
		SELECT id, tenant_id, recipient_id, channel, type, title, body, resource_type, resource_id, read, read_at, created_at
		FROM notifications WHERE `+where+` ORDER BY created_at DESC LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list notifications")
	}
	defer rows.Close()
	var out []dnotification.Notification
	for rows.Next() {
		var n dnotification.Notification
		var readAt *time.Time
		if err := rows.Scan(&n.ID, &n.TenantID, &n.RecipientID, &n.Channel, &n.Type, &n.Title, &n.Body,
			&n.ResourceType, &n.ResourceID, &n.Read, &readAt, &n.CreatedAt); err != nil {
			return nil, 0, wrapQuery(err, "notification row")
		}
		n.ReadAt = readAt
		out = append(out, n)
	}
	return out, total, wrapQuery(rows.Err(), "notification row")
}

func (r *NotificationRepo) MarkRead(ctx context.Context, tenantID, recipientID, notificationID string, scope dpolicy.ReadScope, at time.Time) error {
	args := []any{tenantID, recipientID, notificationID, at}
	ct, err := r.store.db(ctx).Exec(ctx, `UPDATE notifications SET read=TRUE, read_at=$4
		WHERE tenant_id=$1 AND recipient_id=$2 AND id=$3`+readableResource(scope, "notifications", &args), args...)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("notification")
	}
	return wrapQuery(err, "mark notification read")
}

func (r *NotificationRepo) MarkAllRead(ctx context.Context, tenantID, recipientID string, scope dpolicy.ReadScope, at time.Time) (int64, error) {
	args := []any{tenantID, recipientID, at}
	ct, err := r.store.db(ctx).Exec(ctx, `UPDATE notifications SET read=TRUE, read_at=$3
		WHERE tenant_id=$1 AND recipient_id=$2 AND read=FALSE`+readableResource(scope, "notifications", &args), args...)
	return ct.RowsAffected(), wrapQuery(err, "mark all notifications read")
}

func (r *NotificationRepo) CountInbox(ctx context.Context, tenantID, recipientID string, scope dpolicy.ReadScope) (dnotification.InboxCounts, error) {
	var counts dnotification.InboxCounts
	args := []any{
		tenantID, recipientID,
		[]string{dnotification.EventMentioned, dnotification.EventCommentCreated},
		dnotification.EventAssigned, dnotification.EventApprovalReq,
	}
	err := r.store.db(ctx).QueryRow(ctx, `
		SELECT count(*),
		       count(*) FILTER (WHERE read=FALSE),
		       count(*) FILTER (WHERE type = ANY($3)),
		       count(*) FILTER (WHERE type = $4),
		       count(*) FILTER (WHERE type = $5)
		FROM notifications WHERE tenant_id=$1 AND recipient_id=$2`+readableResource(scope, "notifications", &args), args...).
		Scan(&counts.Total, &counts.Unread, &counts.Mentioned, &counts.Assigned, &counts.ReviewRequested)
	return counts, wrapQuery(err, "count inbox")
}

func (r *NotificationRepo) UpsertRule(ctx context.Context, rule *dnotification.Rule) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO notification_rules (id, tenant_id, owner_id, event_types, channels, enabled, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (id) DO NOTHING`,
		rule.ID, rule.TenantID, rule.OwnerID, jsonArray(mustJSON(rule.EventTypes)),
		jsonArray(mustJSON(rule.Channels)), rule.Enabled, rule.CreatedAt, rule.UpdatedAt)
	return wrapQuery(err, "upsert notification rule")
}

func (r *NotificationRepo) DeleteRule(ctx context.Context, tenantID, ruleID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `DELETE FROM notification_rules WHERE tenant_id=$1 AND id=$2`, tenantID, ruleID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("notification rule")
	}
	return wrapQuery(err, "delete notification rule")
}

func (r *NotificationRepo) ListRules(ctx context.Context, tenantID, ownerID string) ([]dnotification.Rule, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, owner_id, event_types, channels, enabled, created_at, updated_at
		FROM notification_rules WHERE tenant_id=$1 AND owner_id=$2 ORDER BY created_at`, tenantID, ownerID)
	if err != nil {
		return nil, wrapQuery(err, "list notification rules")
	}
	defer rows.Close()
	out := []dnotification.Rule{}
	for rows.Next() {
		var rule dnotification.Rule
		var eventTypes, channels []byte
		if err := rows.Scan(&rule.ID, &rule.TenantID, &rule.OwnerID, &eventTypes, &channels, &rule.Enabled, &rule.CreatedAt, &rule.UpdatedAt); err != nil {
			return nil, wrapQuery(err, "notification rule row")
		}
		rule.EventTypes = scanStrings(eventTypes)
		_ = jsonUnmarshal(channels, &rule.Channels)
		out = append(out, rule)
	}
	return out, wrapQuery(rows.Err(), "notification rule row")
}

func (r *NotificationRepo) CreateWebhook(ctx context.Context, w *dnotification.WebhookEndpoint) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO webhook_endpoints (id, tenant_id, url, secret, secret_hash, events, active, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		w.ID, w.TenantID, w.URL, w.Secret, sha256Hex(w.Secret), jsonArray(mustJSON(w.Events)), w.Active, w.CreatedAt, w.UpdatedAt)
	return wrapQuery(err, "create webhook")
}

func (r *NotificationRepo) GetWebhook(ctx context.Context, tenantID, webhookID string) (*dnotification.WebhookEndpoint, error) {
	row := r.store.db(ctx).QueryRow(ctx, `
		SELECT id, tenant_id, url, secret, events, active, created_at, updated_at
		FROM webhook_endpoints WHERE tenant_id=$1 AND id=$2`, tenantID, webhookID)
	var w dnotification.WebhookEndpoint
	var events []byte
	if err := row.Scan(&w.ID, &w.TenantID, &w.URL, &w.Secret, &events, &w.Active, &w.CreatedAt, &w.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "webhook")
	}
	w.Events = scanStrings(events)
	return &w, nil
}

func (r *NotificationRepo) UpdateWebhook(ctx context.Context, w *dnotification.WebhookEndpoint) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		UPDATE webhook_endpoints SET url=$3, events=$4, active=$5, updated_at=$6
		WHERE tenant_id=$1 AND id=$2`,
		w.TenantID, w.ID, w.URL, jsonArray(mustJSON(w.Events)), w.Active, w.UpdatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("webhook")
	}
	return wrapQuery(err, "update webhook")
}

func (r *NotificationRepo) DeleteWebhook(ctx context.Context, tenantID, webhookID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `DELETE FROM webhook_endpoints WHERE tenant_id=$1 AND id=$2`, tenantID, webhookID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("webhook")
	}
	return wrapQuery(err, "delete webhook")
}

func (r *NotificationRepo) ListWebhooks(ctx context.Context, tenantID string) ([]dnotification.WebhookEndpoint, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, url, events, active, created_at, updated_at
		FROM webhook_endpoints WHERE tenant_id=$1 ORDER BY created_at`, tenantID)
	if err != nil {
		return nil, wrapQuery(err, "list webhooks")
	}
	defer rows.Close()
	out := []dnotification.WebhookEndpoint{}
	for rows.Next() {
		var w dnotification.WebhookEndpoint
		var events []byte
		if err := rows.Scan(&w.ID, &w.TenantID, &w.URL, &events, &w.Active, &w.CreatedAt, &w.UpdatedAt); err != nil {
			return nil, wrapQuery(err, "webhook row")
		}
		w.Events = scanStrings(events)
		out = append(out, w)
	}
	return out, wrapQuery(rows.Err(), "webhook row")
}

// ListSince returns notifications at or after since, oldest first, for the
// live inbox stream.
func (r *NotificationRepo) ListSince(ctx context.Context, tenantID, recipientID string, since time.Time, scope dpolicy.ReadScope, limit int) ([]dnotification.Notification, error) {
	args := []any{tenantID, recipientID, since, limit}
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, recipient_id, channel, type, title, body, resource_type, resource_id, read, read_at, created_at
		FROM notifications
		WHERE tenant_id=$1 AND recipient_id=$2 AND created_at >= $3`+readableResource(scope, "notifications", &args)+`
		ORDER BY created_at ASC, id ASC LIMIT $4`, args...)
	if err != nil {
		return nil, wrapQuery(err, "list notifications since")
	}
	defer rows.Close()
	var out []dnotification.Notification
	for rows.Next() {
		var n dnotification.Notification
		var readAt *time.Time
		if err := rows.Scan(&n.ID, &n.TenantID, &n.RecipientID, &n.Channel, &n.Type, &n.Title, &n.Body,
			&n.ResourceType, &n.ResourceID, &n.Read, &readAt, &n.CreatedAt); err != nil {
			return nil, wrapQuery(err, "notification row")
		}
		n.ReadAt = readAt
		out = append(out, n)
	}
	return out, wrapQuery(rows.Err(), "notification row")
}

// MarkGroupRead marks every unread notification in one resource group read.
func (r *NotificationRepo) MarkGroupRead(ctx context.Context, tenantID, recipientID, resourceType, resourceID string, scope dpolicy.ReadScope, at time.Time) (int64, error) {
	args := []any{tenantID, recipientID, resourceType, resourceID, at}
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE notifications SET read=TRUE, read_at=$5
		WHERE tenant_id=$1 AND recipient_id=$2 AND resource_type=$3 AND resource_id=$4 AND read=FALSE`+readableResource(scope, "notifications", &args), args...)
	return ct.RowsAffected(), wrapQuery(err, "mark notification group read")
}

// ListGroups aggregates a recipient's notifications by resource.
func (r *NotificationRepo) ListGroups(ctx context.Context, tenantID, recipientID string, scope dpolicy.ReadScope) ([]dnotification.InboxGroup, error) {
	args := []any{tenantID, recipientID}
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT resource_type, resource_id, count(*),
		       count(*) FILTER (WHERE read=FALSE), max(created_at)
		FROM notifications
		WHERE tenant_id=$1 AND recipient_id=$2 AND resource_id <> ''`+readableResource(scope, "notifications", &args)+`
		GROUP BY resource_type, resource_id
		ORDER BY max(created_at) DESC`, args...)
	if err != nil {
		return nil, wrapQuery(err, "list notification groups")
	}
	defer rows.Close()
	out := []dnotification.InboxGroup{}
	for rows.Next() {
		var g dnotification.InboxGroup
		if err := rows.Scan(&g.ResourceType, &g.ResourceID, &g.Total, &g.Unread, &g.LatestAt); err != nil {
			return nil, wrapQuery(err, "notification group row")
		}
		out = append(out, g)
	}
	return out, wrapQuery(rows.Err(), "notification group row")
}

// Preferences.

func (r *NotificationRepo) ListPreferences(ctx context.Context, tenantID, ownerID string) ([]dnotification.Preference, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT event_type, channel, enabled, updated_at
		FROM notification_preferences WHERE tenant_id=$1 AND owner_id=$2
		ORDER BY event_type, channel`, tenantID, ownerID)
	if err != nil {
		return nil, wrapQuery(err, "list notification preferences")
	}
	defer rows.Close()
	out := []dnotification.Preference{}
	for rows.Next() {
		var p dnotification.Preference
		if err := rows.Scan(&p.EventType, &p.Channel, &p.Enabled, &p.UpdatedAt); err != nil {
			return nil, wrapQuery(err, "notification preference row")
		}
		out = append(out, p)
	}
	return out, wrapQuery(rows.Err(), "notification preference row")
}

func (r *NotificationRepo) UpsertPreference(ctx context.Context, tenantID, ownerID string, p *dnotification.Preference) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO notification_preferences (tenant_id, owner_id, event_type, channel, enabled, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6)
		ON CONFLICT (tenant_id, owner_id, event_type, channel)
		DO UPDATE SET enabled=EXCLUDED.enabled, updated_at=EXCLUDED.updated_at`,
		tenantID, ownerID, p.EventType, p.Channel, p.Enabled, p.UpdatedAt)
	return wrapQuery(err, "upsert notification preference")
}

func (r *NotificationRepo) DeletePreference(ctx context.Context, tenantID, ownerID, eventType string, channel dnotification.Channel) error {
	ct, err := r.store.db(ctx).Exec(ctx, `
		DELETE FROM notification_preferences WHERE tenant_id=$1 AND owner_id=$2 AND event_type=$3 AND channel=$4`,
		tenantID, ownerID, eventType, channel)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("notification preference")
	}
	return wrapQuery(err, "delete notification preference")
}

// Mutes and snoozes.

func (r *NotificationRepo) ListMutes(ctx context.Context, tenantID, ownerID string) ([]dnotification.Mute, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, owner_id, resource_type, resource_id, until, created_at
		FROM notification_mutes WHERE tenant_id=$1 AND owner_id=$2
		ORDER BY created_at DESC`, tenantID, ownerID)
	if err != nil {
		return nil, wrapQuery(err, "list notification mutes")
	}
	defer rows.Close()
	out := []dnotification.Mute{}
	for rows.Next() {
		var m dnotification.Mute
		var until *time.Time
		if err := rows.Scan(&m.ID, &m.TenantID, &m.OwnerID, &m.ResourceType, &m.ResourceID, &until, &m.CreatedAt); err != nil {
			return nil, wrapQuery(err, "notification mute row")
		}
		m.Until = until
		out = append(out, m)
	}
	return out, wrapQuery(rows.Err(), "notification mute row")
}

func (r *NotificationRepo) UpsertMute(ctx context.Context, m *dnotification.Mute) error {
	// Return the surviving row id: on conflict the original id is kept, so the
	// caller must not report the freshly generated one.
	err := r.store.db(ctx).QueryRow(ctx, `
		INSERT INTO notification_mutes (id, tenant_id, owner_id, resource_type, resource_id, until, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (tenant_id, owner_id, resource_type, resource_id)
		DO UPDATE SET until=EXCLUDED.until, created_at=EXCLUDED.created_at
		RETURNING id`,
		m.ID, m.TenantID, m.OwnerID, m.ResourceType, m.ResourceID, m.Until, m.CreatedAt).Scan(&m.ID)
	return wrapQuery(err, "upsert notification mute")
}

func (r *NotificationRepo) DeleteMute(ctx context.Context, tenantID, ownerID, muteID string) error {
	ct, err := r.store.db(ctx).Exec(ctx, `
		DELETE FROM notification_mutes WHERE tenant_id=$1 AND owner_id=$2 AND id=$3`, tenantID, ownerID, muteID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("notification mute")
	}
	return wrapQuery(err, "delete notification mute")
}

// ActiveMute reports whether an unexpired mute exists for the resource.
func (r *NotificationRepo) ActiveMute(ctx context.Context, tenantID, ownerID, resourceType, resourceID string, at time.Time) (bool, error) {
	var active bool
	err := r.store.db(ctx).QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM notification_mutes
			WHERE tenant_id=$1 AND owner_id=$2 AND resource_type=$3 AND resource_id=$4
			  AND (until IS NULL OR until > $5)
		)`, tenantID, ownerID, resourceType, resourceID, at).Scan(&active)
	return active, wrapQuery(err, "check notification mute")
}

// AuditRepo implements application/audit.Repository (append-only).
type AuditRepo struct {
	store *Store
}

func NewAuditRepo(store *Store) *AuditRepo { return &AuditRepo{store: store} }

func (r *AuditRepo) Append(ctx context.Context, e *daudit.Event) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO audit_events (id, tenant_id, workspace_id, actor_type, actor_id, action, resource_type, resource_id, before, after, correlation_id, source, ip, at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		e.ID, e.TenantID, interfaceOrNil(e.WorkspaceID), e.ActorType, e.ActorID, e.Action, e.ResourceType, e.ResourceID,
		jsonOrObject(e.Before), jsonOrObject(e.After), e.CorrelationID, e.Source, e.IP, e.At)
	return wrapQuery(err, "append audit event")
}

// readableAuditEvents limits audit_events to records in the scope. A type that
// is not listed here is left out: it may name a card, board or node.
func readableAuditEvents(scope dpolicy.ReadScope, args *[]any) string {
	if scope.All {
		return ""
	}
	const same = ` r WHERE r.tenant_id=audit_events.tenant_id AND r.id=
		CASE WHEN pg_input_is_valid(audit_events.resource_id, 'uuid') THEN audit_events.resource_id::uuid END`
	return ` AND CASE resource_type
		WHEN 'task' THEN EXISTS (SELECT 1 FROM tasks` + same + ReadableCards(scope, "r", args) + `)
		WHEN 'board' THEN EXISTS (SELECT 1 FROM board_definitions` + same + ReadableBoards(scope, "r", args) + `)
		WHEN 'hierarchy_node' THEN EXISTS (SELECT 1 FROM hierarchy_nodes` + same + ReadableNodes(scope, "r", args) + `)
		WHEN 'cycle' THEN EXISTS (SELECT 1 FROM cycles` + same + ` AND EXISTS (
			SELECT 1 FROM board_definitions b WHERE b.id=r.board_id` + ReadableBoards(scope, "b", args) + `))
		ELSE resource_type IN ('agent', 'configuration', 'identity', 'membership', 'saved_search', 'tenant') END`
}

func (r *AuditRepo) List(ctx context.Context, tenantID string, f appaudit.Filter, scope dpolicy.ReadScope, page pagination.PageRequest) ([]daudit.Event, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1`
	args := []any{tenantID}
	if f.ActorID != "" {
		args = append(args, f.ActorID)
		where += ` AND actor_id=$` + itoaArg(len(args))
	}
	if f.ResourceType != "" {
		args = append(args, f.ResourceType)
		where += ` AND resource_type=$` + itoaArg(len(args))
	}
	if f.ResourceID != "" {
		args = append(args, f.ResourceID)
		where += ` AND resource_id=$` + itoaArg(len(args))
	}
	if f.Action != "" {
		args = append(args, f.Action)
		where += ` AND action=$` + itoaArg(len(args))
	}
	if f.Source != "" {
		args = append(args, f.Source)
		where += ` AND source=$` + itoaArg(len(args))
	}
	where += readableAuditEvents(scope, &args)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count audit events")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `
		SELECT id, tenant_id, workspace_id, actor_type, actor_id, action, resource_type, resource_id, before, after, correlation_id, source, ip, at
		FROM audit_events WHERE `+where+` ORDER BY at DESC LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list audit events")
	}
	defer rows.Close()
	var out []daudit.Event
	for rows.Next() {
		var e daudit.Event
		var workspaceID *string
		var before, after []byte
		if err := rows.Scan(&e.ID, &e.TenantID, &workspaceID, &e.ActorType, &e.ActorID, &e.Action,
			&e.ResourceType, &e.ResourceID, &before, &after, &e.CorrelationID, &e.Source, &e.IP, &e.At); err != nil {
			return nil, 0, wrapQuery(err, "audit event row")
		}
		e.WorkspaceID = workspaceID
		e.Before = rawOrNull(before)
		e.After = rawOrNull(after)
		out = append(out, e)
	}
	return out, total, wrapQuery(rows.Err(), "audit event row")
}

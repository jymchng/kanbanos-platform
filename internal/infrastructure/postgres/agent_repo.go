package postgres

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	"github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// AgentRepo implements application/agent.Repository.
type AgentRepo struct {
	store *Store
}

func NewAgentRepo(store *Store) *AgentRepo { return &AgentRepo{store: store} }

const agentProfileCols = `id, tenant_id, provider, model, runtime, capabilities, supported_tools, endpoint, status, max_concurrent_tasks, max_concurrent_executions, max_active_delegations, active_tasks, metadata, created_at, updated_at`

func scanProfile(row pgxRow) (*dagent.Profile, error) {
	var p dagent.Profile
	var caps, tools, meta []byte
	if err := row.Scan(&p.ID, &p.TenantID, &p.Provider, &p.Model, &p.Runtime, &caps, &tools, &p.Endpoint,
		&p.Status, &p.MaxConcurrentTasks, &p.MaxConcurrentExecutions, &p.MaxActiveDelegations, &p.ActiveTasks,
		&meta, &p.CreatedAt, &p.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "agent profile")
	}
	p.Capabilities = scanStrings(caps)
	p.SupportedTools = scanStrings(tools)
	p.Metadata = rawOrNull(meta)
	return &p, nil
}

func (r *AgentRepo) UpsertProfile(ctx context.Context, p *dagent.Profile) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
                INSERT INTO agent_profiles (id, tenant_id, provider, model, runtime, capabilities, supported_tools, endpoint,
                        status, max_concurrent_tasks, max_concurrent_executions, max_active_delegations, active_tasks, metadata, created_at, updated_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
                ON CONFLICT (id) DO UPDATE SET
                        provider=EXCLUDED.provider, model=EXCLUDED.model, runtime=EXCLUDED.runtime,
                        capabilities=EXCLUDED.capabilities, supported_tools=EXCLUDED.supported_tools, endpoint=EXCLUDED.endpoint,
                        status=EXCLUDED.status, max_concurrent_tasks=EXCLUDED.max_concurrent_tasks,
                        max_concurrent_executions=EXCLUDED.max_concurrent_executions,
                        max_active_delegations=EXCLUDED.max_active_delegations, metadata=EXCLUDED.metadata, updated_at=now()
                WHERE agent_profiles.tenant_id=EXCLUDED.tenant_id`,
		p.ID, p.TenantID, p.Provider, p.Model, p.Runtime, jsonArray(mustJSON(p.Capabilities)),
		jsonArray(mustJSON(p.SupportedTools)), p.Endpoint, p.Status,
		p.MaxConcurrentTasks, p.MaxConcurrentExecutions, p.MaxActiveDelegations, p.ActiveTasks,
		jsonOrObject(p.Metadata), p.CreatedAt, p.UpdatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("agent profile")
	}
	return wrapQuery(err, "upsert agent profile")
}

func (r *AgentRepo) GetProfile(ctx context.Context, tenantID, agentID string) (*dagent.Profile, error) {
	return scanProfile(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+agentProfileCols+` FROM agent_profiles WHERE tenant_id=$1 AND id=$2`, tenantID, agentID))
}

func (r *AgentRepo) ListProfiles(ctx context.Context, tenantID string, status *dagent.Status, page pagination.PageRequest) ([]dagent.Profile, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1`
	args := []any{tenantID}
	if status != nil {
		args = append(args, *status)
		where += ` AND status=$` + itoaArg(len(args))
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM agent_profiles WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count agent profiles")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `SELECT `+agentProfileCols+` FROM agent_profiles WHERE `+where+
		` ORDER BY created_at LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list agent profiles")
	}
	defer rows.Close()
	var out []dagent.Profile
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *p)
	}
	return out, total, wrapQuery(rows.Err(), "list agent profiles")
}

// IncrementActiveTasks atomically enforces the concurrency limit (PRD 18.7).
func (r *AgentRepo) IncrementActiveTasks(ctx context.Context, tenantID, agentID string) (bool, error) {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
                UPDATE agent_profiles SET active_tasks = active_tasks + 1
                WHERE tenant_id=$1 AND id=$2 AND active_tasks < max_concurrent_tasks`, tenantID, agentID)
	if err != nil {
		return false, wrapQuery(err, "increment agent tasks")
	}
	return ct.RowsAffected() > 0, nil
}

func (r *AgentRepo) RecountActiveTasks(ctx context.Context, tenantID, agentID string) error {
	_, err := r.store.db(ctx).Exec(ctx, `
                UPDATE agent_profiles SET active_tasks = (
                        SELECT count(DISTINCT task_id) FROM agent_executions
                        WHERE tenant_id=$1 AND agent_id=$2 AND status IN ('running','queued'))
                WHERE tenant_id=$1 AND id=$2`, tenantID, agentID)
	return wrapQuery(err, "recount agent tasks")
}

// LockAgent takes the profile row. NO KEY leaves inserts that refer to the
// agent alone.
func (r *AgentRepo) LockAgent(ctx context.Context, tenantID, agentID string) error {
	_, err := r.store.db(ctx).Exec(ctx,
		`SELECT 1 FROM agent_profiles WHERE tenant_id=$1 AND id=$2 FOR NO KEY UPDATE`, tenantID, agentID)
	return wrapQuery(err, "lock agent")
}

func (r *AgentRepo) CountRunningExecutions(ctx context.Context, tenantID, agentID string) (int, error) {
	var n int
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT count(*) FROM agent_executions
                WHERE tenant_id=$1 AND agent_id=$2 AND status IN ('running','queued')`, tenantID, agentID).Scan(&n)
	return n, wrapQuery(err, "count running executions")
}

func (r *AgentRepo) UpsertCapability(ctx context.Context, tenantID string, c *dagent.Capability) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
                INSERT INTO agent_capabilities (id, tenant_id, key, name, description)
                VALUES (gen_random_uuid(), $1, $2, $3, $4)
                ON CONFLICT (tenant_id, key) DO UPDATE SET name=EXCLUDED.name, description=EXCLUDED.description`,
		tenantID, c.Key, c.Name, c.Description)
	return wrapQuery(err, "upsert capability")
}

func (r *AgentRepo) ListCapabilities(ctx context.Context, tenantID string) ([]dagent.Capability, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT key, name, description FROM agent_capabilities WHERE tenant_id=$1 ORDER BY key`, tenantID)
	if err != nil {
		return nil, wrapQuery(err, "list capabilities")
	}
	defer rows.Close()
	out := []dagent.Capability{}
	for rows.Next() {
		var c dagent.Capability
		if err := rows.Scan(&c.Key, &c.Name, &c.Description); err != nil {
			return nil, wrapQuery(err, "capability row")
		}
		out = append(out, c)
	}
	return out, wrapQuery(rows.Err(), "capability row")
}

const execCols = `id, tenant_id, agent_id, task_id, parent_id, status, input_refs, output_refs, error, token_usage, cost_info, logs, started_at, finished_at, created_at, updated_at`

func scanExecution(row pgxRow) (*dagent.Execution, error) {
	var e dagent.Execution
	var taskID, parentID *string
	var inputRefs, outputRefs, tokenUsage, costInfo, logs []byte
	var startedAt, finishedAt *time.Time
	if err := row.Scan(&e.ID, &e.TenantID, &e.AgentID, &taskID, &parentID, &e.Status, &inputRefs, &outputRefs,
		&e.Error, &tokenUsage, &costInfo, &logs, &startedAt, &finishedAt, &e.CreatedAt, &e.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "agent execution")
	}
	e.TaskID = ""
	if taskID != nil {
		e.TaskID = *taskID
	}
	e.ParentID = parentID
	e.InputRefs = scanStrings(inputRefs)
	e.OutputRefs = scanStrings(outputRefs)
	e.TokenUsage = rawOrNull(tokenUsage)
	e.CostInfo = rawOrNull(costInfo)
	e.Logs = scanStrings(logs)
	e.StartedAt = startedAt
	e.FinishedAt = finishedAt
	return &e, nil
}

func (r *AgentRepo) CreateExecution(ctx context.Context, e *dagent.Execution) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
                INSERT INTO agent_executions (id, tenant_id, agent_id, task_id, parent_id, status, input_refs, output_refs, error, token_usage, cost_info, logs, started_at, finished_at, created_at, updated_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		e.ID, e.TenantID, e.AgentID, interfaceOrNil(stringPtr(e.TaskID)), interfaceOrNil(e.ParentID), e.Status,
		jsonArray(mustJSON(e.InputRefs)), jsonArray(mustJSON(e.OutputRefs)), e.Error,
		jsonOrObject(e.TokenUsage), jsonOrObject(e.CostInfo), jsonArray(mustJSON(e.Logs)),
		timePtr(e.StartedAt), timePtr(e.FinishedAt), e.CreatedAt, e.UpdatedAt)
	return wrapQuery(err, "create agent execution")
}

func stringPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (r *AgentRepo) GetExecution(ctx context.Context, tenantID, executionID string) (*dagent.Execution, error) {
	return scanExecution(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+execCols+` FROM agent_executions WHERE tenant_id=$1 AND id=$2`, tenantID, executionID))
}

func (r *AgentRepo) UpdateExecution(ctx context.Context, e *dagent.Execution) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
                UPDATE agent_executions SET status=$3, input_refs=$4, output_refs=$5, error=$6,
                        token_usage=$7, cost_info=$8, logs=$9, started_at=$10, finished_at=$11, updated_at=$12
                WHERE tenant_id=$1 AND id=$2`,
		e.TenantID, e.ID, e.Status, jsonArray(mustJSON(e.InputRefs)), jsonArray(mustJSON(e.OutputRefs)),
		e.Error, jsonOrObject(e.TokenUsage), jsonOrObject(e.CostInfo), jsonArray(mustJSON(e.Logs)),
		timePtr(e.StartedAt), timePtr(e.FinishedAt), e.UpdatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("agent execution")
	}
	return wrapQuery(err, "update agent execution")
}

func (r *AgentRepo) OpenExecution(ctx context.Context, tenantID, agentID, taskID string) (*dagent.Execution, error) {
	e, err := scanExecution(r.store.db(ctx).QueryRow(ctx, `SELECT `+execCols+` FROM agent_executions
                WHERE tenant_id=$1 AND agent_id=$2 AND task_id=$3 AND status IN ('running','queued')
                ORDER BY created_at DESC, id DESC LIMIT 1`, tenantID, agentID, taskID))
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return nil, nil
	}
	return e, err
}

func (r *AgentRepo) CancelOpenExecutions(ctx context.Context, tenantID, agentID, taskID string) error {
	_, err := r.store.db(ctx).Exec(ctx, `
                UPDATE agent_executions SET status='cancelled', finished_at=now(), updated_at=now()
                WHERE tenant_id=$1 AND agent_id=$2 AND task_id=$3 AND status IN ('running','queued')`,
		tenantID, agentID, taskID)
	return wrapQuery(err, "cancel agent executions")
}

func (r *AgentRepo) ListExecutions(ctx context.Context, tenantID string, f appagent.ExecutionFilter, scope policy.ReadScope, page pagination.PageRequest) ([]dagent.Execution, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1`
	args := []any{tenantID}
	if f.AgentID != "" {
		args = append(args, f.AgentID)
		where += ` AND agent_id=$` + itoaArg(len(args))
	}
	if f.TaskID != "" {
		args = append(args, f.TaskID)
		where += ` AND task_id=$` + itoaArg(len(args))
	}
	if f.Status != "" {
		args = append(args, f.Status)
		where += ` AND status=$` + itoaArg(len(args))
	}
	where += readableTaskRef(scope, "agent_executions", &args)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM agent_executions WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count executions")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `SELECT `+execCols+` FROM agent_executions WHERE `+where+
		` ORDER BY created_at DESC LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list executions")
	}
	defer rows.Close()
	var out []dagent.Execution
	for rows.Next() {
		e, err := scanExecution(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *e)
	}
	return out, total, wrapQuery(rows.Err(), "list executions")
}

func (r *AgentRepo) CreateDelegation(ctx context.Context, d *dagent.Delegation) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
                INSERT INTO agent_delegations (id, tenant_id, coordinator_agent_id, delegate_agent_id, task_id, parent_execution_id, execution_id, status, note, created_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		d.ID, d.TenantID, d.CoordinatorAgentID, d.DelegateAgentID, interfaceOrNil(stringPtr(d.TaskID)),
		interfaceOrNil(stringPtr(d.ParentExecutionID)), interfaceOrNil(stringPtr(d.ExecutionID)),
		d.Status, d.Note, d.CreatedAt)
	return wrapQuery(err, "create delegation")
}

func scanDelegation(row pgxRow) (*dagent.Delegation, error) {
	var d dagent.Delegation
	var taskID, parentExec, execID *string
	if err := row.Scan(&d.ID, &d.TenantID, &d.CoordinatorAgentID, &d.DelegateAgentID, &taskID, &parentExec, &execID,
		&d.Status, &d.Note, &d.CreatedAt); err != nil {
		return nil, wrapQuery(err, "delegation")
	}
	d.TaskID = deref(taskID)
	d.ParentExecutionID = deref(parentExec)
	d.ExecutionID = deref(execID)
	return &d, nil
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (r *AgentRepo) GetDelegation(ctx context.Context, tenantID, delegationID string) (*dagent.Delegation, error) {
	return scanDelegation(r.store.db(ctx).QueryRow(ctx, `
                SELECT id, tenant_id, coordinator_agent_id, delegate_agent_id, task_id, parent_execution_id, execution_id, status, note, created_at
                FROM agent_delegations WHERE tenant_id=$1 AND id=$2`, tenantID, delegationID))
}

func (r *AgentRepo) ListDelegations(ctx context.Context, tenantID string, coordinatorID *string, page pagination.PageRequest) ([]dagent.Delegation, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1`
	args := []any{tenantID}
	if coordinatorID != nil {
		args = append(args, *coordinatorID)
		where += ` AND coordinator_agent_id=$` + itoaArg(len(args))
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM agent_delegations WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count delegations")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `
                SELECT id, tenant_id, coordinator_agent_id, delegate_agent_id, task_id, parent_execution_id, execution_id, status, note, created_at
                FROM agent_delegations WHERE `+where+` ORDER BY created_at DESC LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list delegations")
	}
	defer rows.Close()
	var out []dagent.Delegation
	for rows.Next() {
		d, err := scanDelegation(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *d)
	}
	return out, total, wrapQuery(rows.Err(), "list delegations")
}

// Handoff notes (KOS-IMP-05).

const handoffCols = `id, tenant_id, task_id, from_identity_id, from_role, to_identity_id, to_role, summary, decisions, artifact_links, open_questions, task_state, source, created_by, created_at`

func scanHandoff(row pgxRow) (*dagent.Handoff, error) {
	var h dagent.Handoff
	var decisions, artifacts, questions []byte
	if err := row.Scan(&h.ID, &h.TenantID, &h.TaskID, &h.FromIdentityID, &h.FromRole, &h.ToIdentityID, &h.ToRole,
		&h.Summary, &decisions, &artifacts, &questions, &h.TaskState, &h.Source, &h.CreatedBy, &h.CreatedAt); err != nil {
		return nil, wrapQuery(err, "task handoff")
	}
	h.Decisions = scanStrings(decisions)
	h.ArtifactLinks = scanStrings(artifacts)
	h.OpenQuestions = scanStrings(questions)
	return &h, nil
}

func (r *AgentRepo) CreateHandoff(ctx context.Context, h *dagent.Handoff) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
                INSERT INTO task_handoffs (id, tenant_id, task_id, from_identity_id, from_role, to_identity_id, to_role,
                        summary, decisions, artifact_links, open_questions, task_state, source, created_by, created_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		h.ID, h.TenantID, h.TaskID, h.FromIdentityID, h.FromRole, h.ToIdentityID, h.ToRole,
		h.Summary, jsonArray(mustJSON(h.Decisions)), jsonArray(mustJSON(h.ArtifactLinks)),
		jsonArray(mustJSON(h.OpenQuestions)), h.TaskState, h.Source, h.CreatedBy, h.CreatedAt)
	return wrapQuery(err, "create handoff")
}

func (r *AgentRepo) ListHandoffs(ctx context.Context, tenantID, taskID string) ([]dagent.Handoff, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT `+handoffCols+` FROM task_handoffs
                WHERE tenant_id=$1 AND task_id=$2 ORDER BY created_at ASC`, tenantID, taskID)
	if err != nil {
		return nil, wrapQuery(err, "list handoffs")
	}
	defer rows.Close()
	out := []dagent.Handoff{}
	for rows.Next() {
		h, err := scanHandoff(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *h)
	}
	return out, wrapQuery(rows.Err(), "list handoffs")
}

// Presence.

func (r *AgentRepo) UpsertPresence(ctx context.Context, p *dagent.Presence) error {
	ct, err := r.store.db(ctx).Exec(ctx, `
                INSERT INTO agent_presence (agent_id, tenant_id, status, active_task_count, task_ids, metadata, last_seen_at, created_at, updated_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$7,$8)
                ON CONFLICT (agent_id) DO UPDATE SET
                        status=EXCLUDED.status, active_task_count=EXCLUDED.active_task_count,
                        task_ids=EXCLUDED.task_ids, metadata=EXCLUDED.metadata,
                        last_seen_at=EXCLUDED.last_seen_at, updated_at=EXCLUDED.updated_at
                WHERE agent_presence.tenant_id=EXCLUDED.tenant_id`,
		p.AgentID, p.TenantID, p.Status, p.ActiveTaskCount, jsonArray(mustJSON(p.TaskIDs)),
		jsonOrObject(p.Metadata), p.LastSeenAt, p.UpdatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("agent profile")
	}
	return wrapQuery(err, "upsert agent presence")
}

func (r *AgentRepo) BoardIDsForTasks(ctx context.Context, tenantID string, taskIDs []string) ([]string, error) {
	out := []string{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT DISTINCT board_id::text FROM tasks
                WHERE tenant_id=$1 AND board_id IS NOT NULL AND id::text = ANY($2)`, tenantID, taskIDs)
	if err != nil {
		return nil, wrapQuery(err, "board ids for presence")
	}
	defer rows.Close()
	for rows.Next() {
		var boardID string
		if err := rows.Scan(&boardID); err != nil {
			return nil, wrapQuery(err, "presence board id")
		}
		out = append(out, boardID)
	}
	return out, wrapQuery(rows.Err(), "presence board id")
}

func (r *AgentRepo) InsertPresenceEvent(ctx context.Context, e *dagent.PresenceEvent) error {
	_, err := r.store.db(ctx).Exec(ctx, `
                INSERT INTO agent_presence_events (id, tenant_id, agent_id, status, active_task_count, task_ids, board_ids, at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		e.ID, e.TenantID, e.AgentID, e.Status, e.ActiveTaskCount,
		jsonArray(mustJSON(e.TaskIDs)), jsonArray(mustJSON(e.BoardIDs)), e.At)
	return wrapQuery(err, "insert agent presence event")
}

func scanPresence(row pgxRow) (*dagent.Presence, error) {
	var p dagent.Presence
	var taskIDs, metadata []byte
	if err := row.Scan(&p.AgentID, &p.TenantID, &p.AgentName, &p.Username, &p.Status,
		&p.ActiveTaskCount, &taskIDs, &metadata, &p.LastSeenAt, &p.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "agent presence")
	}
	p.TaskIDs = scanStrings(taskIDs)
	p.Metadata = rawOrNull(metadata)
	return &p, nil
}

func (r *AgentRepo) ListPresence(ctx context.Context, tenantID string, activeSince time.Time, status *dagent.Status, scope policy.ReadScope, page pagination.PageRequest) ([]dagent.Presence, int64, error) {
	db := r.store.db(ctx)
	where := `p.tenant_id=$1 AND p.last_seen_at >= $2`
	args := []any{tenantID, activeSince}
	if status != nil {
		args = append(args, *status)
		where += ` AND p.status=$` + itoaArg(len(args))
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM agent_presence p WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count agent presence")
	}
	args = append(args, page.Limit, page.Offset)
	limitArg, offsetArg := itoaArg(len(args)-1), itoaArg(len(args))
	rows, err := db.Query(ctx, `
                SELECT p.agent_id, p.tenant_id, COALESCE(i.display_name,''), COALESCE(i.username,''),
                       p.status, p.active_task_count, `+readableTaskIDs(scope, "p.task_ids", "p.tenant_id", &args)+`, p.metadata, p.last_seen_at, p.updated_at
                FROM agent_presence p
                LEFT JOIN identities i ON i.id = p.agent_id AND i.tenant_id = p.tenant_id
                WHERE `+where+`
                ORDER BY p.last_seen_at DESC LIMIT $`+limitArg+` OFFSET $`+offsetArg, args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list agent presence")
	}
	defer rows.Close()
	out := []dagent.Presence{}
	for rows.Next() {
		p, err := scanPresence(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *p)
	}
	return out, total, wrapQuery(rows.Err(), "list agent presence")
}

var _ = json.Marshal

// CreateFiledCard records the provenance of a card an agent filed.
func (r *AgentRepo) CreateFiledCard(ctx context.Context, c *dagent.FiledCard) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO agent_filed_cards (id, tenant_id, agent_id, task_id, origin_task_id, board_id, kind, blocked_reason, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		c.ID, c.TenantID, c.AgentID, c.TaskID, interfaceOrNil(c.OriginTaskID), interfaceOrNil(c.BoardID),
		string(c.Kind), c.BlockedReason, c.CreatedAt)
	return wrapQuery(err, "create agent filed card")
}

// ListFiledCards returns the cards one agent filed, newest first, with their
// task payloads. The tenant and agent filters are applied in SQL.
func (r *AgentRepo) ListFiledCards(ctx context.Context, tenantID, agentID string, scope policy.ReadScope, page pagination.PageRequest) ([]appagent.FiledCardView, int64, error) {
	db := r.store.db(ctx)
	args := []any{tenantID, agentID}
	where := `f.tenant_id=$1 AND f.agent_id=$2`
	if !scope.All {
		where += ` AND EXISTS (SELECT 1 FROM tasks t WHERE t.id=f.task_id AND t.tenant_id=f.tenant_id` + ReadableCards(scope, "t", &args) + `)`
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM agent_filed_cards f WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count agent filed cards")
	}
	pageArgs := append(slices.Clone(args), page.Limit, page.Offset)
	rows, err := db.Query(ctx, `
		SELECT id, tenant_id, agent_id, task_id, origin_task_id, board_id, kind, blocked_reason, created_at
		FROM agent_filed_cards f
		WHERE `+where+`
		ORDER BY created_at DESC, id
		LIMIT $`+itoaArg(len(pageArgs)-1)+` OFFSET $`+itoaArg(len(pageArgs)), pageArgs...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list agent filed cards")
	}
	defer rows.Close()
	filed := []dagent.FiledCard{}
	for rows.Next() {
		var c dagent.FiledCard
		var origin, board *string
		var kind string
		if err := rows.Scan(&c.ID, &c.TenantID, &c.AgentID, &c.TaskID, &origin, &board, &kind, &c.BlockedReason, &c.CreatedAt); err != nil {
			return nil, 0, wrapQuery(err, "agent filed card row")
		}
		c.OriginTaskID, c.BoardID, c.Kind = origin, board, dagent.FiledKind(kind)
		filed = append(filed, c)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, wrapQuery(err, "agent filed card rows")
	}
	if len(filed) == 0 {
		return []appagent.FiledCardView{}, total, nil
	}

	// Load the tasks for this page in one query.
	ids := make([]string, 0, len(filed))
	for _, c := range filed {
		ids = append(ids, c.TaskID)
	}
	args = []any{tenantID}
	ph := make([]string, 0, len(ids))
	for i, taskID := range ids {
		args = append(args, taskID)
		ph = append(ph, "$"+itoaArg(i+2)+"::uuid")
	}
	taskRows, err := db.Query(ctx, `SELECT `+taskCols+` FROM tasks WHERE tenant_id=$1 AND id IN (`+strings.Join(ph, ",")+`)`, args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "load filed card tasks")
	}
	defer taskRows.Close()
	byID := map[string]*dtask.Task{}
	for taskRows.Next() {
		t, err := scanTask(taskRows)
		if err != nil {
			return nil, 0, err
		}
		byID[t.ID] = t
	}
	if err := taskRows.Err(); err != nil {
		return nil, 0, wrapQuery(err, "filed card task rows")
	}

	out := make([]appagent.FiledCardView, 0, len(filed))
	for _, c := range filed {
		out = append(out, appagent.FiledCardView{FiledCard: c, Task: byID[c.TaskID]})
	}
	return out, total, nil
}

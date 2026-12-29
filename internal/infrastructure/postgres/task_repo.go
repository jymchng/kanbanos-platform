package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	dentity "github.com/kanbanos/platform/internal/domain/entity"
	"github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// mustAttributeDef aliases the entity attribute definition so JSONB
// attribute schemas scan with the same shape.
type mustAttributeDef = dentity.AttributeDefinition

// TaskRepo implements application/task.Repository and the task type
// repository. Task claims use atomic conditional UPDATEs for cross-process
// correctness (PRD 18.7, 27.7).
type TaskRepo struct {
	store        *Store
	commentStats *commentStatsCache
}

func NewTaskRepo(store *Store) *TaskRepo {
	return &TaskRepo{store: store, commentStats: newCommentStatsCache(commentStatsTTL)}
}

// unfinishedBlocker is true for a task that still blocks others. A blocker is
// finished when it is cancelled/archived or sits in a terminal workflow state.
// The terminal states do not depend on the row, so PostgreSQL reads the
// workflows once per query. $1 is the tenant.
const unfinishedBlocker = `blocker.cancelled_at IS NULL
		  AND blocker.archived_at IS NULL
		  AND (blocker.workflow_key, blocker.workflow_version, blocker.state_key) NOT IN (
			SELECT wf.key, wf.version, st->>'key'
			FROM workflow_definitions wf
			CROSS JOIN LATERAL jsonb_array_elements(
				CASE WHEN jsonb_typeof(wf.document->'states') = 'array'
				     THEN wf.document->'states' ELSE '[]'::jsonb END) st
			WHERE wf.tenant_id = $1
			  AND st->>'key' IS NOT NULL
			  AND (st->>'is_terminal' = 'true' OR st->>'category' IN ('done','cancelled'))
		  )`

// blockedTaskExpr is true when an unfinished task still blocks the outer
// task: an incoming blocks edge or an outgoing depends_on edge. It looks up one
// task's edges and suits a page of tasks; blockedTask suits a filter.
const blockedTaskExpr = `(
	EXISTS (
		SELECT 1
		FROM task_relationships dep
		JOIN tasks blocker
		  ON blocker.tenant_id = dep.tenant_id
		 AND blocker.id = CASE WHEN dep.type_key = 'blocks' THEN dep.from_task_id ELSE dep.to_task_id END
		WHERE dep.tenant_id = tasks.tenant_id
		  AND ((dep.type_key = 'blocks' AND dep.to_task_id = tasks.id)
		    OR (dep.type_key = 'depends_on' AND dep.from_task_id = tasks.id))
		  AND ` + unfinishedBlocker + `
	)
)`

// blockedTask is the same condition for a filter: joined over the tenant's edges
// in one pass instead of looked up for every task. EXISTS, because NOT IN turns
// quadratic once the blocked ids outgrow work_mem. The caller closes it, after
// narrowing blockedTaskID to a board.
const (
	blockedTaskID = `CASE WHEN dep.type_key = 'blocks' THEN dep.to_task_id ELSE dep.from_task_id END`
	blockedTask   = `EXISTS (
		SELECT 1
		FROM task_relationships dep
		JOIN tasks blocker
		  ON blocker.tenant_id = dep.tenant_id
		 AND blocker.id = CASE WHEN dep.type_key = 'blocks' THEN dep.from_task_id ELSE dep.to_task_id END
		WHERE dep.tenant_id = $1 AND dep.type_key IN ('blocks','depends_on')
		  AND ` + unfinishedBlocker + `
		  AND ` + blockedTaskID + ` = tasks.id`
)

const taskCols = `id, tenant_id, workspace_id, number, type_key, title, description, workflow_key, workflow_version, state_key, priority, assignee_ids, reporter_id, creator_id, board_id, node_id, parent_id, start_date, due_date, estimate_minutes, actual_minutes, attributes, tags, version, created_at, updated_at, archived_at, cancelled_at, cancelled_by, cancel_reason, cancelled_from_state, triage_state, triaged_at, triaged_by, triage_note, duplicate_of_task_id, milestone_id, resolution, resolved_at, ` + blockedTaskExpr + ` AS blocked,
	(SELECT COALESCE(array_agg(component_id::text ORDER BY component_id), '{}') FROM task_components tc WHERE tc.task_id = tasks.id) AS component_ids,
	(SELECT COALESCE(array_agg(version_id::text ORDER BY version_id), '{}') FROM task_affects_versions av WHERE av.task_id = tasks.id) AS affects_version_ids,
	(SELECT COALESCE(array_agg(version_id::text ORDER BY version_id), '{}') FROM task_fix_versions fv WHERE fv.task_id = tasks.id) AS fix_version_ids`

func scanTask(row pgxRow) (*dtask.Task, error) {
	var t dtask.Task
	var boardID, nodeID, parentID, duplicateOf, milestoneID *string
	var startDate, dueDate, triagedAt *time.Time
	var estimate, actual *int
	var assignees, tags []byte
	var archivedAt, cancelledAt, resolvedAt *time.Time
	var resolution *string
	var componentIDs, affectsVersionIDs, fixVersionIDs []string
	if err := row.Scan(&t.ID, &t.TenantID, &t.WorkspaceID, &t.Number, &t.TypeKey, &t.Title, &t.Description,
		&t.WorkflowKey, &t.WorkflowVersion, &t.StateKey, &t.Priority, &assignees, &t.ReporterID, &t.CreatorID,
		&boardID, &nodeID, &parentID, &startDate, &dueDate, &estimate, &actual, &t.Attributes, &tags,
		&t.Version, &t.CreatedAt, &t.UpdatedAt, &archivedAt, &cancelledAt, &t.CancelledBy, &t.CancelReason,
		&t.CancelledFromState, &t.TriageState, &triagedAt, &t.TriagedBy, &t.TriageNote, &duplicateOf, &milestoneID, &resolution, &resolvedAt, &t.Blocked,
		&componentIDs, &affectsVersionIDs, &fixVersionIDs); err != nil {
		return nil, wrapQuery(err, "task")
	}
	t.BoardID = boardID
	t.NodeID = nodeID
	t.ParentID = parentID
	t.StartDate = startDate
	t.DueDate = dueDate
	t.EstimateMinutes = estimate
	t.ActualMinutes = actual
	t.AssigneeIDs = scanStrings(assignees)
	t.Tags = scanStrings(tags)
	t.Attributes = json.RawMessage(orDefaultJSON(t.Attributes))
	t.ArchivedAt = archivedAt
	t.CancelledAt = cancelledAt
	t.TriagedAt = triagedAt
	t.DuplicateOfTaskID = duplicateOf
	t.ResolvedAt = resolvedAt
	if resolution != nil {
		t.Resolution = *resolution
	}
	t.MilestoneID = milestoneID
	t.ComponentIDs = componentIDs
	t.AffectsVersionIDs = affectsVersionIDs
	t.FixVersionIDs = fixVersionIDs
	return &t, nil
}

func emptyToNil(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func orDefaultJSON(b []byte) []byte {
	if len(b) == 0 {
		return []byte("{}")
	}
	return b
}

func (r *TaskRepo) Create(ctx context.Context, t *dtask.Task) error {
	db := r.store.db(ctx)
	// Atomic per-workspace number assignment.
	var number int64
	if err := db.QueryRow(ctx, `
                INSERT INTO workspace_sequences (workspace_id, next_number)
                SELECT id, 2 FROM workspaces WHERE tenant_id=$1 AND id=$2
                ON CONFLICT (workspace_id) DO UPDATE SET next_number = workspace_sequences.next_number + 1
                RETURNING next_number - 1`, t.TenantID, t.WorkspaceID).Scan(&number); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return apperrors.Validation("workspace_id does not reference a workspace in this tenant")
		}
		return wrapQuery(err, "allocate task number")
	}
	t.Number = number
	_, err := db.Exec(ctx, `
                INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, description, workflow_key, workflow_version,
                        state_key, priority, assignee_ids, reporter_id, creator_id, board_id, node_id, parent_id, start_date, due_date,
                        estimate_minutes, actual_minutes, attributes, tags, version, created_at, updated_at,
                        triage_state, triaged_at, triaged_by, triage_note, duplicate_of_task_id, milestone_id, resolution, resolved_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24,$25,$26,$27,$28,$29,$30,$31,$32,$33,$34)`,
		t.ID, t.TenantID, t.WorkspaceID, t.Number, t.TypeKey, t.Title, t.Description, t.WorkflowKey, t.WorkflowVersion,
		t.StateKey, t.Priority, jsonArray(mustJSON(t.AssigneeIDs)), t.ReporterID, t.CreatorID,
		interfaceOrNil(t.BoardID), interfaceOrNil(t.NodeID), interfaceOrNil(t.ParentID), timePtr(t.StartDate), timePtr(t.DueDate),
		intPtrAny(t.EstimateMinutes), intPtrAny(t.ActualMinutes), jsonOrObject(t.Attributes), jsonArray(mustJSON(t.Tags)),
		t.Version, t.CreatedAt, t.UpdatedAt,
		t.TriageState, timePtr(t.TriagedAt), t.TriagedBy, t.TriageNote, interfaceOrNil(t.DuplicateOfTaskID), interfaceOrNil(t.MilestoneID), emptyToNil(t.Resolution), timePtr(t.ResolvedAt))
	if uniqueViolation(err) {
		return apperrors.Conflict("task conflicts with an existing record")
	}
	return wrapQuery(err, "create task")
}

func (r *TaskRepo) Get(ctx context.Context, tenantID, taskID string) (*dtask.Task, error) {
	return scanTask(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+taskCols+` FROM tasks WHERE tenant_id=$1 AND id=$2`, tenantID, taskID))
}

// Update applies the optimistic version check (PRD 20.4).
func (r *TaskRepo) Update(ctx context.Context, t *dtask.Task, expectedVersion int) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
                UPDATE tasks SET title=$3, description=$4, state_key=$5, priority=$6, assignee_ids=$7,
                        board_id=$8, node_id=$9, parent_id=$10, start_date=$11, due_date=$12,
                        estimate_minutes=$13, actual_minutes=$14, attributes=$15, tags=$16,
                        version=$17, updated_at=$18,
                        cancelled_at=$20, cancelled_by=$21, cancel_reason=$22, cancelled_from_state=$23,
                        triage_state=$24, triaged_at=$25, triaged_by=$26, triage_note=$27, duplicate_of_task_id=$28,
                        milestone_id=$29, resolution=$30, resolved_at=$31
                WHERE tenant_id=$1 AND id=$2 AND version=$19`,
		t.TenantID, t.ID, t.Title, t.Description, t.StateKey, t.Priority,
		jsonArray(mustJSON(t.AssigneeIDs)), interfaceOrNil(t.BoardID), interfaceOrNil(t.NodeID), interfaceOrNil(t.ParentID),
		timePtr(t.StartDate), timePtr(t.DueDate), intPtrAny(t.EstimateMinutes), intPtrAny(t.ActualMinutes),
		jsonOrObject(t.Attributes), jsonArray(mustJSON(t.Tags)), t.Version, t.UpdatedAt, expectedVersion,
		timePtr(t.CancelledAt), t.CancelledBy, t.CancelReason, t.CancelledFromState,
		t.TriageState, timePtr(t.TriagedAt), t.TriagedBy, t.TriageNote, interfaceOrNil(t.DuplicateOfTaskID), interfaceOrNil(t.MilestoneID),
		emptyToNil(t.Resolution), timePtr(t.ResolvedAt))
	if err != nil {
		return wrapQuery(err, "update task")
	}
	if ct.RowsAffected() == 0 {
		return apperrors.ConcurrencyConflict("task was modified concurrently (expected version %d)", expectedVersion)
	}
	return nil
}

func (r *TaskRepo) Archive(ctx context.Context, tenantID, taskID string, at time.Time) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `UPDATE tasks SET archived_at=$3, updated_at=$3 WHERE tenant_id=$1 AND id=$2`, tenantID, taskID, at)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("task")
	}
	return wrapQuery(err, "archive task")
}

func (r *TaskRepo) Restore(ctx context.Context, tenantID, taskID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `UPDATE tasks SET archived_at=NULL, updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenantID, taskID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("task")
	}
	return wrapQuery(err, "restore task")
}

// containsAnyArg turns values into the one-element JSON arrays that
// `column @> ANY($n::jsonb[])` expects. On a JSON array of strings that selects
// the same rows as `column ?| values`, but the jsonb_path_ops GIN indexes on
// assignee_ids and tags support only the containment form.
func containsAnyArg(values []string) []string {
	out := make([]string, len(values))
	for i, value := range values {
		out[i] = string(mustJSON([]string{value}))
	}
	return out
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// cardTextExpr is the server's copy of the board's text filter (matchesFilters
// in web/src/features/board/boardFilters.ts): the fields a card shows, joined
// by spaces so a search can span two of them. Both are tested with
// web/src/features/board/cardTextExamples.json. The expression must stay the
// one that tasks_card_text_trgm indexes (migration 000053). Assignees are
// matched apart, by the name the board displays; their ids are looked up once
// per query.
const cardTextExpr = `((title || ' ' || number::text || ' ' || type_key
		|| CASE WHEN priority = '' THEN '' ELSE ' ' || priority END
		|| ' ' || state_key
		|| CASE WHEN cancelled_at IS NOT NULL THEN ' cancelled' ELSE '' END
		|| CASE WHEN tags <> '[]'::jsonb THEN ' ' || card_tags_text(tags) ELSE '' END) ILIKE $n
	OR assignee_ids @> ANY(ARRAY(SELECT jsonb_build_array(i.id::text) FROM identities i
		WHERE i.tenant_id = $1 AND COALESCE(NULLIF(i.display_name, ''), NULLIF(i.username, ''), i.id::text) ILIKE $n)))`

// taskQueryArgs has a query with a text search or a board planned with its own
// values each time. pgx prepares statements, and after five runs on a connection
// PostgreSQL may keep one plan for all values. It cannot know then how rare the
// text is, and reads the cards newest first instead of using a trigram index, or
// how large the board is, and reads and sorts all of its cards for one page.
func taskQueryArgs(where string, args []any) []any {
	if !strings.Contains(where, " ILIKE ") && !strings.Contains(where, " board_id=$") {
		return args
	}
	return append([]any{pgx.QueryExecModeCacheDescribe}, args...)
}

// buildTaskWhere constructs the WHERE clause and args for task filtering. The
// exclusions keep ?|: no index serves a negated condition.
func buildTaskWhere(tenantID string, f dtask.Filter) (string, []any) {
	where := `tenant_id=$1 AND archived_at IS NULL`
	if f.IncludeCancelledArchived {
		// Cancelled cards are kept even when cancellation archived them, so
		// the board can still show/filter them with their red treatment.
		where = `tenant_id=$1 AND (archived_at IS NULL OR cancelled_at IS NOT NULL)`
	}
	args := []any{tenantID}
	if f.WorkspaceID != "" {
		args = append(args, f.WorkspaceID)
		where += ` AND workspace_id=$` + itoaArg(len(args))
	}
	if f.BoardID != nil && *f.BoardID != "" {
		args = append(args, *f.BoardID)
		where += ` AND board_id=$` + itoaArg(len(args))
	}
	if f.NodeID != nil && *f.NodeID != "" {
		args = append(args, *f.NodeID)
		where += ` AND node_id=$` + itoaArg(len(args))
	}
	if len(f.NodeIDs) > 0 {
		args = append(args, f.NodeIDs)
		where += ` AND (node_id = ANY($` + itoaArg(len(args)) + `) OR node_id IS NULL)`
	}
	if len(f.TypeKeys) > 0 {
		args = append(args, f.TypeKeys)
		where += ` AND type_key = ANY($` + itoaArg(len(args)) + `)`
	}
	if len(f.StateKeys) > 0 {
		args = append(args, f.StateKeys)
		where += ` AND state_key = ANY($` + itoaArg(len(args)) + `)`
	}
	if len(f.TriageStates) > 0 {
		args = append(args, f.TriageStates)
		where += ` AND triage_state = ANY($` + itoaArg(len(args)) + `)`
	}
	if len(f.Resolutions) > 0 {
		args = append(args, f.Resolutions)
		where += ` AND resolution = ANY($` + itoaArg(len(args)) + `)`
	}
	if f.DuplicateOf != nil && *f.DuplicateOf != "" {
		args = append(args, *f.DuplicateOf)
		where += ` AND duplicate_of_task_id=$` + itoaArg(len(args))
	}
	if len(f.Priorities) > 0 {
		args = append(args, f.Priorities)
		where += ` AND priority = ANY($` + itoaArg(len(args)) + `)`
	}
	if len(f.AssigneeIDs) > 0 {
		args = append(args, containsAnyArg(f.AssigneeIDs))
		match := `assignee_ids @> ANY($` + itoaArg(len(args)) + `::jsonb[])`
		if f.OrUnassigned {
			match = `(` + match + ` OR assignee_ids = '[]'::jsonb)`
		}
		where += ` AND ` + match
	}
	if f.Unassigned {
		where += ` AND assignee_ids = '[]'::jsonb`
	}
	if f.CreatorID != "" {
		args = append(args, f.CreatorID)
		where += ` AND creator_id=$` + itoaArg(len(args))
	}
	if f.ParentID != nil && *f.ParentID != "" {
		args = append(args, *f.ParentID)
		where += ` AND parent_id=$` + itoaArg(len(args))
	}
	if len(f.Tags) > 0 {
		args = append(args, containsAnyArg(f.Tags))
		where += ` AND tags @> ANY($` + itoaArg(len(args)) + `::jsonb[])`
	}
	if f.Search != "" {
		args = append(args, "%"+f.Search+"%")
		n := itoaArg(len(args))
		where += ` AND (title ILIKE $` + n + ` OR description ILIKE $` + n + `)`
	}
	if f.CardText != "" {
		args = append(args, "%"+likeEscaper.Replace(f.CardText)+"%")
		where += ` AND ` + strings.ReplaceAll(cardTextExpr, "$n", "$"+itoaArg(len(args)))
	}
	// Ids are compared as text: an id that is not a uuid (an edited link)
	// matches nothing instead of failing the request.
	if len(f.ComponentIDs) > 0 {
		args = append(args, f.ComponentIDs)
		where += ` AND EXISTS (SELECT 1 FROM task_components tc WHERE tc.task_id = tasks.id AND tc.component_id::text = ANY($` + itoaArg(len(args)) + `))`
	}
	if len(f.FixVersionIDs) > 0 {
		args = append(args, f.FixVersionIDs)
		where += ` AND EXISTS (SELECT 1 FROM task_fix_versions fv WHERE fv.task_id = tasks.id AND fv.version_id::text = ANY($` + itoaArg(len(args)) + `))`
	}
	if len(f.MilestoneIDs) > 0 {
		args = append(args, f.MilestoneIDs)
		where += ` AND milestone_id::text = ANY($` + itoaArg(len(args)) + `)`
	}
	if f.VotedBy != "" {
		args = append(args, f.VotedBy)
		where += ` AND EXISTS (SELECT 1 FROM task_votes tv WHERE tv.task_id = tasks.id AND tv.identity_id = $` + itoaArg(len(args)) + `)`
	}
	if f.MinVotes > 0 {
		args = append(args, f.MinVotes)
		where += ` AND id IN (SELECT tv.task_id FROM task_votes tv WHERE tv.tenant_id = $1 GROUP BY tv.task_id HAVING count(*) >= $` + itoaArg(len(args)) + `)`
	}
	if len(f.AffectsVersionIDs) > 0 {
		args = append(args, f.AffectsVersionIDs)
		where += ` AND EXISTS (SELECT 1 FROM task_affects_versions av WHERE av.task_id = tasks.id AND av.version_id::text = ANY($` + itoaArg(len(args)) + `))`
	}
	if f.DueBefore != nil {
		args = append(args, *f.DueBefore)
		where += ` AND due_date < $` + itoaArg(len(args))
	}
	if f.DueAfter != nil {
		args = append(args, *f.DueAfter)
		where += ` AND due_date > $` + itoaArg(len(args))
	}
	if f.Cancelled != nil {
		if *f.Cancelled {
			where += ` AND cancelled_at IS NOT NULL`
		} else {
			where += ` AND cancelled_at IS NULL`
		}
	}
	if f.Blocked != nil {
		if *f.Blocked {
			where += ` AND ` + blockedTask
		} else {
			where += ` AND NOT ` + blockedTask
		}
		if f.BoardID != nil {
			args = append(args, *f.BoardID)
			where += ` AND ` + blockedTaskID + ` IN (SELECT id FROM tasks WHERE tenant_id = $1 AND board_id = $` + itoaArg(len(args)) + `)`
		}
		where += `)`
	}
	for _, exclude := range []struct {
		column string
		values []string
	}{
		{`type_key`, f.ExcludeTypeKeys},
		{`state_key`, f.ExcludeStateKeys},
		{`priority`, f.ExcludePriorities},
	} {
		if len(exclude.values) == 0 {
			continue
		}
		args = append(args, exclude.values)
		where += ` AND NOT (` + exclude.column + ` = ANY($` + itoaArg(len(args)) + `))`
	}
	if len(f.ExcludeAssigneeIDs) > 0 {
		args = append(args, f.ExcludeAssigneeIDs)
		where += ` AND NOT (assignee_ids ?| $` + itoaArg(len(args)) + `)`
	}
	if len(f.ExcludeTags) > 0 {
		args = append(args, f.ExcludeTags)
		where += ` AND NOT (tags ?| $` + itoaArg(len(args)) + `)`
	}
	for _, at := range []struct {
		column string
		before *time.Time
		after  *time.Time
	}{
		{`created_at`, f.CreatedBefore, f.CreatedAfter},
		{`updated_at`, f.UpdatedBefore, f.UpdatedAfter},
	} {
		if at.before != nil {
			args = append(args, *at.before)
			where += ` AND ` + at.column + ` < $` + itoaArg(len(args))
		}
		if at.after != nil {
			args = append(args, *at.after)
			where += ` AND ` + at.column + ` >= $` + itoaArg(len(args))
		}
	}
	if f.LinkedTaskID != nil && *f.LinkedTaskID != "" {
		args = append(args, *f.LinkedTaskID)
		n := itoaArg(len(args))
		where += ` AND EXISTS (SELECT 1 FROM task_relationships tr WHERE tr.tenant_id = tasks.tenant_id AND (` +
			`(tr.from_task_id = tasks.id AND tr.to_task_id = $` + n + `) OR ` +
			`(tr.to_task_id = tasks.id AND tr.from_task_id = $` + n + `)))`
	}
	if f.Readable != nil {
		where += ReadableCards(*f.Readable, "tasks", &args)
	}
	return where, args
}

// hasNarrowingTaskFilters reports whether f restricts the result set beyond
// the tenant/workspace/board scope. Only a broadly scoped listing may trade an
// exact total for an estimate; anything the user actually filtered on keeps
// the exact COUNT(*). It names what does not narrow, so a new filter counts as
// one until someone lists it here.
func hasNarrowingTaskFilters(f dtask.Filter) bool {
	f.WorkspaceID, f.BoardID, f.IncludeCancelledArchived = "", nil, false
	f.ApproximateTotal, f.Sort = false, dtask.ListSort{}
	if f.TriageDefaulted { // the board's own default, not a choice
		f.TriageStates, f.TriageDefaulted = nil, false
	}
	return !reflect.ValueOf(f).IsZero()
}

// exactTaskCount walks the matching rows once; used when an estimate would be
// meaningless or the caller needs a real total.
func (r *TaskRepo) exactTaskCount(ctx context.Context, db dbtx, where string, args []any) (int64, error) {
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE `+where, taskQueryArgs(where, args)...).Scan(&total); err != nil {
		return 0, wrapQuery(err, "count tasks")
	}
	return total, nil
}

// Count returns the exact number of tasks matching f.
func (r *TaskRepo) Count(ctx context.Context, tenantID string, f dtask.Filter) (int64, error) {
	where, args := buildTaskWhere(tenantID, f)
	return r.exactTaskCount(ctx, r.store.db(ctx), where, args)
}

func (r *TaskRepo) List(ctx context.Context, tenantID string, f dtask.Filter, page pagination.PageRequest) ([]dtask.Task, int64, error) {
	db := r.store.db(ctx)
	where, args := buildTaskWhere(tenantID, f)
	page = page.Normalize()
	if f.Find != "" {
		items, err := r.findTasks(ctx, db, where, args, f.Find, page.Limit)
		if err != nil {
			return nil, 0, err
		}
		if err := r.attachCommentStats(ctx, tenantID, items); err != nil {
			return nil, 0, err
		}
		return items, int64(len(items)), nil
	}
	// Board and workspace views can run on huge tables: the page is what the
	// caller renders, so skip the full COUNT(*) when nothing narrows the
	// query and the total is allowed to be approximate.
	if f.ApproximateTotal && !hasNarrowingTaskFilters(f) {
		items, total, err := r.listApproximate(ctx, db, where, args, page, f.Sort)
		if err != nil {
			return nil, 0, err
		}
		if err := r.attachCommentStats(ctx, tenantID, items); err != nil {
			return nil, 0, err
		}
		return items, total, nil
	}
	total, err := r.exactTaskCount(ctx, db, where, args)
	if err != nil {
		return nil, 0, err
	}
	items, err := r.listTaskPage(ctx, db, where, args, page, f.Sort)
	if err != nil {
		return nil, 0, err
	}
	if err := r.attachCommentStats(ctx, tenantID, items); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// How many of the newest cards findTasks reads: before it asks the text index,
// and when the text is too short for the index.
const (
	findNewest      = 500
	findNewestShort = 2000
)

var (
	cardNumberQuery = regexp.MustCompile(`^#?([0-9]{1,18})$`)
	// A trigram index needs three letters or digits in a row; without them
	// PostgreSQL reads the whole index.
	indexableText = regexp.MustCompile(`[\p{L}\p{N}]{3}`)
)

// findTasks answers a picker: the card with the number asked for, then cards
// whose text matches, newest first. where comes from buildTaskWhere with the
// caller's ReadScope, and every query here applies it.
//
// Reading in number order is fast for a text that many cards have and slow for
// a rare one, and the text index the other way round. So it reads the newest
// cards first, and asks the index only when they do not fill the page.
func (r *TaskRepo) findTasks(ctx context.Context, db dbtx, where string, args []any, text string, limit int) ([]dtask.Task, error) {
	out := []dtask.Task{}
	collect := func(sql string, args []any) error {
		rows, err := db.Query(ctx, sql, args...)
		if err != nil {
			return wrapQuery(err, "find tasks")
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scanTask(rows)
			if err != nil {
				return err
			}
			if len(out) < limit && !slices.ContainsFunc(out, func(o dtask.Task) bool { return o.ID == t.ID }) {
				out = append(out, *t)
			}
		}
		return wrapQuery(rows.Err(), "find tasks")
	}
	const newestFirst = ` ORDER BY number DESC, id DESC LIMIT `
	n, l := "$"+itoaArg(len(args)+1), "$"+itoaArg(len(args)+2)

	if m := cardNumberQuery.FindStringSubmatch(text); m != nil {
		number, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return nil, apperrors.Validation("find: %q is not a card number", text)
		}
		if err := collect(`SELECT `+taskCols+` FROM tasks WHERE `+where+` AND number = `+n+newestFirst+l,
			append(slices.Clone(args), number, limit)); err != nil {
			return nil, err
		}
		if text[0] == '#' {
			return out, nil
		}
	}
	indexable := indexableText.MatchString(text)
	newest := findNewestShort
	if indexable {
		newest = findNewest
	}
	match := strings.ReplaceAll(cardTextExpr, "$n", n)
	textArgs := taskQueryArgs(match, append(slices.Clone(args), "%"+likeEscaper.Replace(text)+"%", limit))
	if err := collect(`SELECT `+taskCols+` FROM (SELECT * FROM tasks WHERE `+where+newestFirst+itoaArg(newest)+`) tasks
		WHERE `+match+newestFirst+l, textArgs); err != nil {
		return nil, err
	}
	if len(out) == limit || !indexable {
		return out, nil
	}
	// MATERIALIZED keeps the LIMIT away from the choice of index.
	err := collect(`WITH matching AS MATERIALIZED (SELECT id, number FROM tasks WHERE `+where+` AND `+match+`)
		SELECT `+taskCols+` FROM tasks WHERE id IN (SELECT id FROM matching`+newestFirst+l+`)`+newestFirst+l, textArgs)
	return out, err
}

// ListForBoard returns up to limit matching tasks, newest first, in one query.
// It skips the public page clamp and the total: the board snapshot sets its own
// limit and derives its counts.
func (r *TaskRepo) ListForBoard(ctx context.Context, tenantID string, f dtask.Filter, limit int) ([]dtask.Task, error) {
	where, args := buildTaskWhere(tenantID, f)
	items, err := r.listTaskPage(ctx, r.store.db(ctx), where, args, pagination.PageRequest{Limit: limit}, dtask.ListSort{})
	if err != nil {
		return nil, err
	}
	if err := r.attachCommentStats(ctx, tenantID, items); err != nil {
		return nil, err
	}
	return items, nil
}

// CountPerState counts the matching tasks by workflow state.
func (r *TaskRepo) CountPerState(ctx context.Context, tenantID string, f dtask.Filter) (map[string]dtask.StateCount, error) {
	where, args := buildTaskWhere(tenantID, f)
	rows, err := r.store.db(ctx).Query(ctx, `SELECT state_key, count(*), count(*) FILTER (WHERE cancelled_at IS NULL)
		FROM tasks WHERE `+where+` GROUP BY state_key`, taskQueryArgs(where, args)...)
	if err != nil {
		return nil, wrapQuery(err, "count tasks per state")
	}
	defer rows.Close()
	out := map[string]dtask.StateCount{}
	for rows.Next() {
		var state string
		var c dtask.StateCount
		if err := rows.Scan(&state, &c.Total, &c.Active); err != nil {
			return nil, wrapQuery(err, "count tasks per state")
		}
		out[state] = c
	}
	return out, wrapQuery(rows.Err(), "count tasks per state")
}

// listTaskPage runs the ordered LIMIT/OFFSET query for one page.
func (r *TaskRepo) listTaskPage(ctx context.Context, db dbtx, where string, args []any, page pagination.PageRequest, sort dtask.ListSort) ([]dtask.Task, error) {
	pageArgs := make([]any, 0, len(args)+2)
	pageArgs = append(pageArgs, args...)
	pageArgs = append(pageArgs, page.Limit, page.Offset)
	orderBy, _, _ := taskSortSQL(sort)
	rows, err := db.Query(ctx, `SELECT `+taskCols+` FROM tasks`+taskSortJoin(sort)+` WHERE `+where+
		` ORDER BY `+orderBy+` LIMIT $`+itoaArg(len(pageArgs)-1)+` OFFSET $`+itoaArg(len(pageArgs)), taskQueryArgs(where, pageArgs)...)
	if err != nil {
		return nil, wrapQuery(err, "list tasks")
	}
	defer rows.Close()
	var out []dtask.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, wrapQuery(rows.Err(), "list tasks")
}

// listApproximate returns a page and a total that is exact when the page is
// the whole result set and planner-estimated otherwise.
func (r *TaskRepo) listApproximate(ctx context.Context, db dbtx, where string, args []any, page pagination.PageRequest, sort dtask.ListSort) ([]dtask.Task, int64, error) {
	items, err := r.listTaskPage(ctx, db, where, args, page, sort)
	if err != nil {
		return nil, 0, err
	}
	// A short page proves there are no more rows after it. With a non-zero
	// offset that is only an exact total when the page actually returned a
	// row: an empty page at offset N may mean the table has fewer than N rows,
	// so N is an upper bound, not the total.
	if len(items) < page.Limit {
		if page.Offset == 0 || len(items) > 0 {
			return items, int64(page.Offset + len(items)), nil
		}
		total, err := r.exactTaskCount(ctx, db, where, args)
		if err != nil {
			return nil, 0, err
		}
		return items, total, nil
	}
	total, err := estimateTaskCount(ctx, db, where, args)
	if err != nil {
		return nil, 0, err
	}
	// Never report fewer rows than the page just proved exist.
	if floor := int64(page.Offset + len(items)); total < floor {
		total = floor
	}
	return items, total, nil
}

// estimateTaskCount asks the planner how many rows the filter matches instead
// of walking every matching index entry with COUNT(*). EXPLAIN does not execute
// the query, so its cost stays at planning time on large boards.
func estimateTaskCount(ctx context.Context, db dbtx, where string, args []any) (int64, error) {
	var plan string
	if err := db.QueryRow(ctx, `EXPLAIN (FORMAT JSON) SELECT 1 FROM tasks WHERE `+where, args...).Scan(&plan); err != nil {
		return 0, wrapQuery(err, "estimate task count")
	}
	return parseEstimatedRows(plan)
}

// parseEstimatedRows reads the top plan node's row estimate from an
// EXPLAIN (FORMAT JSON) document.
func parseEstimatedRows(plan string) (int64, error) {
	var nodes []struct {
		Plan struct {
			Rows float64 `json:"Plan Rows"`
		} `json:"Plan"`
	}
	if err := json.Unmarshal([]byte(plan), &nodes); err != nil {
		return 0, apperrors.Internal("parse task count estimate: %v", err)
	}
	if len(nodes) == 0 {
		return 0, apperrors.Internal("parse task count estimate: empty plan")
	}
	rows := nodes[0].Plan.Rows
	if rows < 0 {
		rows = 0
	}
	return int64(rows), nil
}

// taskSortSQL returns the ORDER BY clause, the primary key expression and the
// SQL type its cursor value is cast to. The id tiebreaker follows the same
// direction as the primary key so a keyset row comparison is a single range.
func taskSortSQL(sort dtask.ListSort) (orderBy, keyExpr, cast string) {
	s := sort.Normalize()
	switch s.Field {
	case dtask.SortCreatedAt:
		keyExpr, cast = "created_at", "timestamptz"
	case dtask.SortPriority:
		keyExpr = `CASE priority WHEN 'critical' THEN 4 WHEN 'high' THEN 3 WHEN 'medium' THEN 2 WHEN 'low' THEN 1 ELSE 0 END`
		cast = "int"
	case dtask.SortVotes:
		keyExpr = `COALESCE(vote_counts.votes, 0)` // joined by taskSortJoin
		cast = "bigint"
	default:
		keyExpr, cast = "number", "bigint"
	}
	dir := "DESC"
	if s.Order == dtask.SortAscending {
		dir = "ASC"
	}
	return keyExpr + " " + dir + ", id " + dir, keyExpr, cast
}

// taskSortJoin follows FROM tasks and adds what the ORDER BY of taskSortSQL
// needs. $1 is the tenant.
func taskSortJoin(sort dtask.ListSort) string {
	if sort.Normalize().Field != dtask.SortVotes {
		return ``
	}
	return ` LEFT JOIN (SELECT task_id, count(*) AS votes FROM task_votes WHERE tenant_id=$1 GROUP BY task_id) vote_counts
		ON vote_counts.task_id = tasks.id`
}

// appendTaskCursor adds the keyset predicate for the requested order. The id
// is validated as a UUID here because the predicate casts it in SQL: a forged
// cursor must be a validation error (400), not a database error (500). A
// cursor carrying a different sort/order is rejected rather than paging the
// wrong sequence.
func appendTaskCursor(where string, args []any, c *pagination.NumberCursor, sort dtask.ListSort) (string, []any, error) {
	if c == nil {
		return where, args, nil
	}
	var uuid pgtype.UUID
	if err := uuid.Scan(c.ID); err != nil {
		return "", nil, apperrors.Validation("invalid cursor")
	}
	s := sort.Normalize()
	cursorSort, cursorOrder := c.Sort, c.Order
	if cursorSort == "" {
		cursorSort = string(dtask.SortNumber)
	}
	if cursorOrder == "" {
		cursorOrder = string(dtask.SortDescending)
	}
	if cursorSort != string(s.Field) || cursorOrder != string(s.Order) {
		return "", nil, apperrors.Validation("cursor does not match sort")
	}
	key := c.Key
	if key == "" {
		key = strconv.FormatInt(c.Number, 10)
	}
	_, keyExpr, cast := taskSortSQL(s)
	cmp := "<"
	if s.Order == dtask.SortAscending {
		cmp = ">"
	}
	args = append(args, key, c.ID)
	return where + ` AND (` + keyExpr + `, id) ` + cmp + ` ($` + itoaArg(len(args)-1) + `::` + cast +
		`, $` + itoaArg(len(args)) + `::uuid)`, args, nil
}

// taskCursor is the keyset position of the last row of a page for the order
// that produced it.
func taskCursor(t dtask.Task, sort dtask.ListSort) *pagination.NumberCursor {
	s := sort.Normalize()
	return &pagination.NumberCursor{
		Number: t.Number, ID: t.ID,
		Sort: string(s.Field), Order: string(s.Order), Key: t.SortKey(s),
	}
}

// ListCursor returns one keyset page of tasks in the requested order. The
// cursor is optional (nil starts at the first page), and the total is still
// counted so the HTTP envelope keeps its existing shape. The (sort key, id)
// row comparison is stable across pages, including ties on created_at or
// priority.
func (r *TaskRepo) ListCursor(ctx context.Context, tenantID string, f dtask.Filter, req pagination.NumberCursorRequest) (pagination.CursorPage[dtask.Task], int64, error) {
	req = req.Normalize()
	db := r.store.db(ctx)
	sort := f.Sort.Normalize()
	where, args := buildTaskWhere(tenantID, f)
	cursorWhere, cursorArgs, err := appendTaskCursor(where, args, req.Cursor, sort)
	if err != nil {
		return pagination.CursorPage[dtask.Task]{}, 0, err
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM tasks WHERE `+where, taskQueryArgs(where, args)...).Scan(&total); err != nil {
		return pagination.CursorPage[dtask.Task]{}, 0, wrapQuery(err, "count tasks")
	}
	cursorArgs = append(cursorArgs, req.Limit+1)
	orderBy, _, _ := taskSortSQL(sort)
	rows, err := db.Query(ctx, `SELECT `+taskCols+` FROM tasks`+taskSortJoin(sort)+` WHERE `+cursorWhere+
		` ORDER BY `+orderBy+` LIMIT $`+itoaArg(len(cursorArgs)), taskQueryArgs(where, cursorArgs)...)
	if err != nil {
		return pagination.CursorPage[dtask.Task]{}, 0, wrapQuery(err, "list tasks")
	}
	defer rows.Close()
	out := []dtask.Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return pagination.CursorPage[dtask.Task]{}, 0, err
		}
		out = append(out, *t)
	}
	if err := rows.Err(); err != nil {
		return pagination.CursorPage[dtask.Task]{}, 0, wrapQuery(err, "list tasks")
	}
	hasMore := len(out) > req.Limit
	if hasMore {
		out = out[:req.Limit]
	}
	// Close before the aggregate: inside a transaction the rows and the next
	// query share one connection.
	rows.Close()
	if err := r.attachCommentStats(ctx, tenantID, out); err != nil {
		return pagination.CursorPage[dtask.Task]{}, 0, err
	}
	var next *pagination.NumberCursor
	if hasMore {
		next = taskCursor(out[len(out)-1], sort)
	}
	return pagination.NewNumberCursorPage(out, hasMore, next, req.Limit), total, nil
}

// attachCommentStats fills each task's discussion summary with one grouped
// query for the whole page, so a list costs O(1) comment queries, not O(n).
// Cached totals (kept until a comment changes) avoid the query on repeat reads.
func (r *TaskRepo) attachCommentStats(ctx context.Context, tenantID string, tasks []dtask.Task) error {
	if len(tasks) == 0 {
		return nil
	}
	stats := make(map[string]dtask.CommentStats, len(tasks))
	missing := make([]string, 0, len(tasks))
	for i := range tasks {
		if s, ok := r.commentStats.get(commentStatsKey(tenantID, tasks[i].ID)); ok {
			stats[tasks[i].ID] = s
			continue
		}
		missing = append(missing, tasks[i].ID)
	}
	if len(missing) > 0 {
		loaded, err := r.countCommentsForTasks(ctx, tenantID, missing)
		if err != nil {
			return err
		}
		for _, taskID := range missing {
			s := loaded[taskID] // zero value when the task has no comments
			r.commentStats.put(commentStatsKey(tenantID, taskID), s)
			stats[taskID] = s
		}
	}
	for i := range tasks {
		s := stats[tasks[i].ID]
		if s.Total == 0 {
			// Keep the JSON compact: omitempty means no badge for an empty
			// discussion.
			continue
		}
		statsCopy := s
		tasks[i].CommentStats = &statsCopy
	}
	return nil
}

// countCommentsForTasks aggregates the discussion totals of a whole page in a
// single query keyed by task id.
func (r *TaskRepo) countCommentsForTasks(ctx context.Context, tenantID string, taskIDs []string) (map[string]dtask.CommentStats, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT task_id,
                       count(*),
                       count(*) FILTER (WHERE resolved_at IS NOT NULL),
                       count(*) FILTER (WHERE resolved_at IS NULL),
                       count(*) FILTER (WHERE parent_id IS NOT NULL)
                FROM task_comments
                WHERE tenant_id=$1 AND task_id = ANY($2::uuid[])
                GROUP BY task_id`, tenantID, taskIDs)
	if err != nil {
		return nil, wrapQuery(err, "count task comments")
	}
	defer rows.Close()
	out := make(map[string]dtask.CommentStats, len(taskIDs))
	for rows.Next() {
		var taskID string
		var s dtask.CommentStats
		if err := rows.Scan(&taskID, &s.Total, &s.Resolved, &s.Unresolved, &s.Replies); err != nil {
			return nil, wrapQuery(err, "task comment stats row")
		}
		out[taskID] = s
	}
	return out, wrapQuery(rows.Err(), "task comment stats row")

}

// StateEnteredAt maps task id to the time its current workflow state began.
func (r *TaskRepo) StateEnteredAt(ctx context.Context, tenantID string, taskIDs []string) (map[string]time.Time, error) {
	out := make(map[string]time.Time, len(taskIDs))
	if len(taskIDs) == 0 {
		return out, nil
	}
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT task_id, entered_at FROM workflow_instances WHERE tenant_id=$1 AND task_id = ANY($2::uuid[])`,
		tenantID, taskIDs)
	if err != nil {
		return nil, wrapQuery(err, "state entered at")
	}
	defer rows.Close()
	for rows.Next() {
		var taskID string
		var at time.Time
		if err := rows.Scan(&taskID, &at); err != nil {
			return nil, wrapQuery(err, "state entered at")
		}
		out[taskID] = at
	}
	return out, wrapQuery(rows.Err(), "state entered at")
}

func (r *TaskRepo) CountByStates(ctx context.Context, tenantID, boardID string, stateKeys []string) (int, error) {
	var n int
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT count(*) FROM tasks
                WHERE tenant_id=$1 AND board_id=$2 AND state_key = ANY($3) AND archived_at IS NULL`,
		tenantID, boardID, stateKeys).Scan(&n)
	return n, wrapQuery(err, "count tasks in states")
}

func (r *TaskRepo) SubtaskStates(ctx context.Context, tenantID, parentID string) (map[string]int, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT state_key, count(*) FROM tasks
                WHERE tenant_id=$1 AND parent_id=$2 AND archived_at IS NULL
                GROUP BY state_key`, tenantID, parentID)
	if err != nil {
		return nil, wrapQuery(err, "subtask states")
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, wrapQuery(err, "subtask state row")
		}
		out[k] = n
	}
	return out, wrapQuery(rows.Err(), "subtask state row")
}

// ClaimAtomic claims a task only when it is unclaimed and at the expected
// version; the conditional UPDATE guarantees exactly one winner across
// concurrent claims.
func (r *TaskRepo) ClaimAtomic(ctx context.Context, tenantID, taskID string, assigneeIDs []string, expectedVersion int) (*dtask.Task, error) {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
                UPDATE tasks SET assignee_ids=$3, version=version+1, updated_at=now()
                WHERE tenant_id=$1 AND id=$2 AND version=$4 AND assignee_ids='[]'::jsonb`,
		tenantID, taskID, jsonArray(mustJSON(assigneeIDs)), expectedVersion)
	if err != nil {
		return nil, wrapQuery(err, "claim task")
	}
	if ct.RowsAffected() == 0 {
		return nil, apperrors.ConcurrencyConflict("task is already claimed or version changed")
	}
	return r.Get(ctx, tenantID, taskID)
}

func (r *TaskRepo) CreateRelationship(ctx context.Context, rel *dtask.TaskRelationship) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
                INSERT INTO task_relationships (id, tenant_id, from_task_id, to_task_id, type_key, created_by, created_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7)
                ON CONFLICT (from_task_id, to_task_id, type_key) DO NOTHING`,
		rel.ID, rel.TenantID, rel.FromTaskID, rel.ToTaskID, rel.TypeKey, rel.CreatedBy, rel.CreatedAt)
	return wrapQuery(err, "create task relationship")
}

func (r *TaskRepo) ListRelationships(ctx context.Context, tenantID, taskID string) ([]dtask.TaskRelationship, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT id, tenant_id, from_task_id, to_task_id, type_key, created_by, created_at
                FROM task_relationships WHERE tenant_id=$1 AND (from_task_id=$2 OR to_task_id=$2)`, tenantID, taskID)
	if err != nil {
		return nil, wrapQuery(err, "list task relationships")
	}
	defer rows.Close()
	out := []dtask.TaskRelationship{}
	for rows.Next() {
		var rel dtask.TaskRelationship
		if err := rows.Scan(&rel.ID, &rel.TenantID, &rel.FromTaskID, &rel.ToTaskID, &rel.TypeKey, &rel.CreatedBy, &rel.CreatedAt); err != nil {
			return nil, wrapQuery(err, "task relationship row")
		}
		out = append(out, rel)
	}
	return out, wrapQuery(rows.Err(), "task relationship row")
}

// ListBoardDependencies returns relationship edges whose two task ends both
// belong to the board. The board service splits dependency types from named
// links. The edges are looked up by the board's card ids, so the cost follows
// the board and not every relationship of the tenant. With shown, both ends must
// also be among those cards and only their edges are read.
func (r *TaskRepo) ListBoardDependencies(ctx context.Context, tenantID, boardID string, shown []string) ([]dtask.TaskRelationship, error) {
	from, args := `ARRAY(SELECT a.id FROM tasks a WHERE a.tenant_id = $1 AND a.board_id = $2)`, []any{tenantID, boardID}
	among := ``
	if shown != nil {
		from, args = `$3::uuid[]`, append(args, shown)
		among = ` AND to_task_id = ANY($3::uuid[])`
	}
	rows, err := r.store.db(ctx).Query(ctx, `
		WITH outgoing AS MATERIALIZED (
			SELECT id, tenant_id, from_task_id, to_task_id, type_key, created_by, created_at
			FROM task_relationships
			WHERE tenant_id = $1
			  AND from_task_id = ANY(`+from+`)`+among+`
		)
		SELECT rel.id, rel.tenant_id, rel.from_task_id, rel.to_task_id, rel.type_key, rel.created_by, rel.created_at
		FROM outgoing rel
		JOIN tasks b ON b.id = rel.to_task_id AND b.tenant_id = rel.tenant_id
		WHERE b.board_id = $2
		ORDER BY rel.created_at, rel.id`, args...)
	if err != nil {
		return nil, wrapQuery(err, "list board dependencies")
	}
	defer rows.Close()
	out := []dtask.TaskRelationship{}
	for rows.Next() {
		var rel dtask.TaskRelationship
		if err := rows.Scan(&rel.ID, &rel.TenantID, &rel.FromTaskID, &rel.ToTaskID, &rel.TypeKey, &rel.CreatedBy, &rel.CreatedAt); err != nil {
			return nil, wrapQuery(err, "board dependency row")
		}
		out = append(out, rel)
	}
	return out, wrapQuery(rows.Err(), "board dependency row")
}

func (r *TaskRepo) GetRelationship(ctx context.Context, tenantID, relID string) (*dtask.TaskRelationship, error) {
	var rel dtask.TaskRelationship
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT id, tenant_id, from_task_id, to_task_id, type_key, created_by, created_at
                FROM task_relationships WHERE tenant_id=$1 AND id=$2`, tenantID, relID).
		Scan(&rel.ID, &rel.TenantID, &rel.FromTaskID, &rel.ToTaskID, &rel.TypeKey, &rel.CreatedBy, &rel.CreatedAt)
	if err != nil {
		return nil, wrapQuery(err, "task relationship")
	}
	return &rel, nil
}

// LockTaskTree takes a transaction-scoped advisory lock on the tenant's
// parent links. Outside a transaction it is released immediately.
func (r *TaskRepo) LockTaskTree(ctx context.Context, tenantID string) error {
	_, err := r.store.db(ctx).Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended('task-tree:' || $1::text, 0))`, tenantID)
	return wrapQuery(err, "lock task tree")
}

func (r *TaskRepo) DeleteRelationship(ctx context.Context, tenantID, relID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `DELETE FROM task_relationships WHERE tenant_id=$1 AND id=$2`, tenantID, relID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("task relationship")
	}
	return wrapQuery(err, "delete task relationship")
}

const commentCols = `id, tenant_id, task_id, parent_id, author_id, author_type, body, internal, mentions,
        resolved_at, resolved_by, resolution_note, created_at, updated_at, automation_key, automation_name, automation_action`

func scanComment(row pgxRow) (*dtask.Comment, error) {
	var c dtask.Comment
	var parentID *string
	var mentions []byte
	var ruleKey, ruleName, action *string
	if err := row.Scan(&c.ID, &c.TenantID, &c.TaskID, &parentID, &c.AuthorID, &c.AuthorType, &c.Body,
		&c.Internal, &mentions, &c.ResolvedAt, &c.ResolvedBy, &c.ResolutionNote,
		&c.CreatedAt, &c.UpdatedAt, &ruleKey, &ruleName, &action); err != nil {
		return nil, wrapQuery(err, "comment row")
	}
	if ruleKey != nil && ruleName != nil && action != nil {
		c.Automation = &dtask.CommentAutomation{RuleKey: *ruleKey, RuleName: *ruleName, Action: *action}
	}
	c.ParentID = parentID
	c.Mentions = scanStrings(mentions)
	return &c, nil
}

// AddComment stores a comment. It does nothing for one of an automation action
// that has commented on the card already.
func (r *TaskRepo) AddComment(ctx context.Context, c *dtask.Comment) error {
	db := r.store.db(ctx)
	var ruleKey, ruleName, action any
	if a := c.Automation; a != nil {
		ruleKey, ruleName, action = a.RuleKey, a.RuleName, a.Action
	}
	_, err := db.Exec(ctx, `
                INSERT INTO task_comments (id, tenant_id, task_id, parent_id, author_id, author_type, body, internal, mentions,
                        resolved_at, resolved_by, resolution_note, created_at, updated_at, automation_key, automation_name, automation_action)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)
                ON CONFLICT (task_id, automation_key, automation_action) WHERE automation_key IS NOT NULL DO NOTHING`,
		c.ID, c.TenantID, c.TaskID, interfaceOrNil(c.ParentID), c.AuthorID, c.AuthorType, c.Body, c.Internal,
		jsonArray(mustJSON(c.Mentions)), timePtr(c.ResolvedAt), c.ResolvedBy, c.ResolutionNote, c.CreatedAt, c.UpdatedAt, ruleKey, ruleName, action)
	if err != nil {
		return wrapQuery(err, "add comment")
	}
	r.commentStats.invalidate(commentStatsKey(c.TenantID, c.TaskID))
	return nil
}

func (r *TaskRepo) GetComment(ctx context.Context, tenantID, taskID, commentID string) (*dtask.Comment, error) {
	c, err := scanComment(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+commentCols+` FROM task_comments WHERE tenant_id=$1 AND task_id=$2 AND id=$3`,
		tenantID, taskID, commentID))
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (r *TaskRepo) ListComments(ctx context.Context, tenantID, taskID string) ([]dtask.Comment, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT `+commentCols+`
                FROM task_comments WHERE tenant_id=$1 AND task_id=$2 ORDER BY created_at ASC, id ASC`, tenantID, taskID)
	if err != nil {
		return nil, wrapQuery(err, "list comments")
	}
	defer rows.Close()
	out := []dtask.Comment{}
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, wrapQuery(rows.Err(), "list comments")
}

// ListCommentPage returns one keyset page of the discussion. Pages are cut on
// top-level comments so a page always carries complete reply subtrees; the
// cursor is the (created_at, id) of the last root. The flat result is ordered
// chronologically and can be threaded by the caller.
func (r *TaskRepo) ListCommentPage(ctx context.Context, tenantID, taskID string, req pagination.CursorRequest) (pagination.CursorPage[dtask.Comment], error) {
	req = req.Normalize()
	db := r.store.db(ctx)

	rootsQ := `SELECT c.id, c.created_at FROM task_comments c
                WHERE c.tenant_id=$1 AND c.task_id=$2
                  AND (c.parent_id IS NULL OR NOT EXISTS (SELECT 1 FROM task_comments p WHERE p.id=c.parent_id))`
	args := []any{tenantID, taskID}
	if cursor := req.Cursor; cursor != nil {
		rootsQ += ` AND (c.created_at, c.id) > ($3, $4)`
		args = append(args, cursor.At, cursor.ID)
	}
	rootsQ += ` ORDER BY c.created_at ASC, c.id ASC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, req.Limit+1)

	rows, err := db.Query(ctx, rootsQ, args...)
	if err != nil {
		return pagination.CursorPage[dtask.Comment]{}, wrapQuery(err, "page comments")
	}
	type root struct {
		id string
		at time.Time
	}
	var roots []root
	for rows.Next() {
		var item root
		if err := rows.Scan(&item.id, &item.at); err != nil {
			rows.Close()
			return pagination.CursorPage[dtask.Comment]{}, wrapQuery(err, "comment page row")
		}
		roots = append(roots, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return pagination.CursorPage[dtask.Comment]{}, wrapQuery(err, "page comments")
	}

	hasMore := len(roots) > req.Limit
	if hasMore {
		roots = roots[:req.Limit]
	}
	if len(roots) == 0 {
		return pagination.NewCursorPage([]dtask.Comment{}, false, nil, req.Limit), nil
	}
	rootIDs := make([]string, len(roots))
	for i, item := range roots {
		rootIDs[i] = item.id
	}
	last := roots[len(roots)-1]
	next := pagination.Cursor{At: last.at, ID: last.id}

	threadRows, err := db.Query(ctx, `
                WITH RECURSIVE thread AS (
                        SELECT c.id FROM task_comments c WHERE c.id = ANY($1::uuid[])
                        UNION ALL
                        SELECT c.id FROM task_comments c JOIN thread t ON c.parent_id = t.id
                        WHERE c.tenant_id=$2 AND c.task_id=$3
                )
                SELECT `+commentCols+` FROM task_comments c
                WHERE c.id IN (SELECT id FROM thread)
                ORDER BY c.created_at ASC, c.id ASC`, rootIDs, tenantID, taskID)
	if err != nil {
		return pagination.CursorPage[dtask.Comment]{}, wrapQuery(err, "load comment threads")
	}
	defer threadRows.Close()
	items := []dtask.Comment{}
	for threadRows.Next() {
		c, err := scanComment(threadRows)
		if err != nil {
			return pagination.CursorPage[dtask.Comment]{}, err
		}
		items = append(items, *c)
	}
	if err := threadRows.Err(); err != nil {
		return pagination.CursorPage[dtask.Comment]{}, wrapQuery(err, "load comment threads")
	}
	return pagination.NewCursorPage(items, hasMore, &next, req.Limit), nil
}

func (r *TaskRepo) UpdateCommentResolution(ctx context.Context, c *dtask.Comment) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
                UPDATE task_comments SET resolved_at=$4, resolved_by=$5, resolution_note=$6, updated_at=$7
                WHERE tenant_id=$1 AND task_id=$2 AND id=$3`,
		c.TenantID, c.TaskID, c.ID, timePtr(c.ResolvedAt), c.ResolvedBy, c.ResolutionNote, c.UpdatedAt)
	if err != nil {
		return wrapQuery(err, "update comment resolution")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("comment")
	}
	r.commentStats.invalidate(commentStatsKey(c.TenantID, c.TaskID))
	return nil
}

func (r *TaskRepo) CountComments(ctx context.Context, tenantID, taskID string) (dtask.CommentStats, error) {
	key := commentStatsKey(tenantID, taskID)
	if s, ok := r.commentStats.get(key); ok {
		return s, nil
	}
	var s dtask.CommentStats
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT count(*),
                       count(*) FILTER (WHERE resolved_at IS NOT NULL),
                       count(*) FILTER (WHERE resolved_at IS NULL),
                       count(*) FILTER (WHERE parent_id IS NOT NULL)
                FROM task_comments WHERE tenant_id=$1 AND task_id=$2`, tenantID, taskID).
		Scan(&s.Total, &s.Resolved, &s.Unresolved, &s.Replies)
	if err != nil {
		return s, wrapQuery(err, "count comments")
	}
	r.commentStats.put(key, s)
	return s, nil
}

func (r *TaskRepo) AddAttachment(ctx context.Context, a *dtask.Attachment) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
                INSERT INTO task_attachments (id, tenant_id, task_id, file_name, content_type, size_bytes, storage_key, checksum, uploaded_by, created_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		a.ID, a.TenantID, a.TaskID, a.FileName, a.ContentType, a.SizeBytes, a.StorageKey, a.Checksum, a.UploadedBy, a.CreatedAt)
	return wrapQuery(err, "add attachment")
}

func (r *TaskRepo) GetAttachment(ctx context.Context, tenantID, attachmentID string) (*dtask.Attachment, error) {
	var a dtask.Attachment
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT id, tenant_id, task_id, file_name, content_type, size_bytes, storage_key, checksum, uploaded_by, created_at
                FROM task_attachments WHERE tenant_id=$1 AND id=$2`, tenantID, attachmentID).
		Scan(&a.ID, &a.TenantID, &a.TaskID, &a.FileName, &a.ContentType, &a.SizeBytes, &a.StorageKey, &a.Checksum, &a.UploadedBy, &a.CreatedAt)
	if err != nil {
		return nil, wrapQuery(err, "attachment")
	}
	return &a, nil
}

func (r *TaskRepo) ListAttachments(ctx context.Context, tenantID, taskID string) ([]dtask.Attachment, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT id, tenant_id, task_id, file_name, content_type, size_bytes, storage_key, checksum, uploaded_by, created_at
                FROM task_attachments WHERE tenant_id=$1 AND task_id=$2 ORDER BY created_at ASC`, tenantID, taskID)
	if err != nil {
		return nil, wrapQuery(err, "list attachments")
	}
	defer rows.Close()
	out := []dtask.Attachment{}
	for rows.Next() {
		var a dtask.Attachment
		if err := rows.Scan(&a.ID, &a.TenantID, &a.TaskID, &a.FileName, &a.ContentType, &a.SizeBytes, &a.StorageKey, &a.Checksum, &a.UploadedBy, &a.CreatedAt); err != nil {
			return nil, wrapQuery(err, "attachment row")
		}
		out = append(out, a)
	}
	return out, wrapQuery(rows.Err(), "attachment row")
}

// Review workflow persistence (KOS-IMP-04).

const reviewCols = `id, tenant_id, task_id, requested_by, reviewer_id, reviewer_type, status, verdict, summary, note, requested_at, decided_at`

func scanReview(row pgxRow) (*dtask.ReviewRequest, error) {
	var rr dtask.ReviewRequest
	var decidedAt *time.Time
	if err := row.Scan(&rr.ID, &rr.TenantID, &rr.TaskID, &rr.RequestedBy, &rr.ReviewerID, &rr.ReviewerType,
		&rr.Status, &rr.Verdict, &rr.Summary, &rr.Note, &rr.RequestedAt, &decidedAt); err != nil {
		return nil, wrapQuery(err, "task review")
	}
	rr.DecidedAt = decidedAt
	return &rr, nil
}

// SaveReview upserts the single row per (task, reviewer). A re-request
// reopens it (pending, cleared verdict); a verdict decides it.
func (r *TaskRepo) SaveReview(ctx context.Context, rr *dtask.ReviewRequest) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
                INSERT INTO task_reviews (id, tenant_id, task_id, requested_by, reviewer_id, reviewer_type,
                        status, verdict, summary, note, requested_at, decided_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
                ON CONFLICT (task_id, reviewer_id) DO UPDATE SET
                        requested_by=EXCLUDED.requested_by, reviewer_type=EXCLUDED.reviewer_type,
                        status=EXCLUDED.status, verdict=EXCLUDED.verdict, summary=EXCLUDED.summary,
                        note=EXCLUDED.note, requested_at=EXCLUDED.requested_at, decided_at=EXCLUDED.decided_at
                WHERE task_reviews.tenant_id=EXCLUDED.tenant_id`,
		rr.ID, rr.TenantID, rr.TaskID, rr.RequestedBy, rr.ReviewerID, rr.ReviewerType,
		rr.Status, rr.Verdict, rr.Summary, rr.Note, rr.RequestedAt, timePtr(rr.DecidedAt))
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("task")
	}
	return wrapQuery(err, "save task review")
}

func (r *TaskRepo) GetPendingReview(ctx context.Context, tenantID, taskID, reviewerID string) (*dtask.ReviewRequest, error) {
	return scanReview(r.store.db(ctx).QueryRow(ctx, `
                SELECT `+reviewCols+` FROM task_reviews
                WHERE tenant_id=$1 AND task_id=$2 AND reviewer_id=$3 AND status='pending'`,
		tenantID, taskID, reviewerID))
}

func (r *TaskRepo) ListReviews(ctx context.Context, tenantID, taskID string) ([]dtask.ReviewRequest, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT `+reviewCols+` FROM task_reviews
                WHERE tenant_id=$1 AND task_id=$2 ORDER BY requested_at ASC`, tenantID, taskID)
	if err != nil {
		return nil, wrapQuery(err, "list task reviews")
	}
	defer rows.Close()
	out := []dtask.ReviewRequest{}
	for rows.Next() {
		rr, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *rr)
	}
	return out, wrapQuery(rows.Err(), "list task reviews")
}

func (r *TaskRepo) ReviewQueue(ctx context.Context, tenantID, reviewerID string, scope policy.ReadScope, page pagination.PageRequest) ([]dtask.ReviewQueueItem, int64, error) {
	db := r.store.db(ctx)
	args := []any{tenantID, reviewerID}
	where := `r.tenant_id=$1 AND r.reviewer_id=$2 AND r.status='pending' AND t.archived_at IS NULL` + ReadableCards(scope, "t", &args)
	const from = ` FROM task_reviews r JOIN tasks t ON t.id=r.task_id AND t.tenant_id=r.tenant_id WHERE `
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*)`+from+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count review queue")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `
                SELECT r.id, r.tenant_id, r.task_id, r.requested_by, r.reviewer_id, r.reviewer_type,
                        r.status, r.verdict, r.summary, r.note, r.requested_at, r.decided_at,
                        t.title, t.type_key, t.state_key, t.priority, t.board_id
                FROM task_reviews r JOIN tasks t ON t.id=r.task_id AND t.tenant_id=r.tenant_id
                WHERE `+where+` ORDER BY r.requested_at ASC LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "review queue")
	}
	defer rows.Close()
	out := []dtask.ReviewQueueItem{}
	for rows.Next() {
		var item dtask.ReviewQueueItem
		var decidedAt *time.Time
		if err := rows.Scan(&item.ID, &item.TenantID, &item.TaskID, &item.RequestedBy, &item.ReviewerID, &item.ReviewerType,
			&item.Status, &item.Verdict, &item.Summary, &item.Note, &item.RequestedAt, &decidedAt,
			&item.TaskTitle, &item.TaskTypeKey, &item.TaskStateKey, &item.TaskPriority, &item.BoardID); err != nil {
			return nil, 0, wrapQuery(err, "review queue row")
		}
		item.DecidedAt = decidedAt
		out = append(out, item)
	}
	return out, total, wrapQuery(rows.Err(), "review queue row")
}

// ReadableTasks returns those of the ids that name a card in the scope.
func (r *TaskRepo) ReadableTasks(ctx context.Context, tenantID string, scope policy.ReadScope, ids []string) ([]string, error) {
	args := []any{tenantID, ids}
	rows, err := r.store.db(ctx).Query(ctx, `SELECT t.id::text FROM tasks t WHERE t.tenant_id=$1 AND t.id = ANY($2::uuid[])`+
		ReadableCards(scope, "t", &args), args...)
	if err != nil {
		return nil, wrapQuery(err, "readable tasks")
	}
	readable, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return readable, wrapQuery(err, "readable tasks")
}

// BoardWorkspace returns the workspace that owns a board. Card templates (and
// task creation) use it to keep board_id and workspace_id consistent.
func (r *TaskRepo) BoardWorkspace(ctx context.Context, tenantID, boardID string) (string, error) {
	var workspaceID string
	if err := r.store.db(ctx).QueryRow(ctx,
		`SELECT workspace_id FROM board_definitions WHERE tenant_id=$1 AND id=$2`,
		tenantID, boardID).Scan(&workspaceID); err != nil {
		return "", wrapQuery(err, "board workspace")
	}
	return workspaceID, nil
}

// BoardOwnerNode returns the hierarchy node that owns a board, or nil.
func (r *TaskRepo) BoardOwnerNode(ctx context.Context, tenantID, boardID string) (*string, error) {
	var owner *string
	if err := r.store.db(ctx).QueryRow(ctx,
		`SELECT owner_node_id::text FROM board_definitions WHERE tenant_id=$1 AND id=$2`,
		tenantID, boardID).Scan(&owner); err != nil {
		return nil, wrapQuery(err, "board owner node")
	}
	return owner, nil
}

// NodeWorkspace returns the workspace a hierarchy node is in.
func (r *TaskRepo) NodeWorkspace(ctx context.Context, tenantID, nodeID string) (string, error) {
	return nodeWorkspace(ctx, r.store.db(ctx), tenantID, nodeID)
}

func nodeWorkspace(ctx context.Context, db dbtx, tenantID, nodeID string) (string, error) {
	var workspaceID string
	if err := db.QueryRow(ctx, `SELECT workspace_id FROM hierarchy_nodes WHERE tenant_id=$1 AND id=$2`,
		tenantID, nodeID).Scan(&workspaceID); err != nil {
		return "", wrapQuery(err, "node workspace")
	}
	return workspaceID, nil
}

// DeleteAttachment removes one tenant-scoped row and returns its storage key
// so the caller can decide whether the blob is still referenced.
func (r *TaskRepo) DeleteAttachment(ctx context.Context, tenantID, attachmentID string) (string, error) {
	var key string
	err := r.store.db(ctx).QueryRow(ctx, `
                DELETE FROM task_attachments WHERE tenant_id=$1 AND id=$2 RETURNING storage_key`,
		tenantID, attachmentID).Scan(&key)
	if err != nil {
		return "", wrapQuery(err, "delete attachment")
	}
	return key, nil
}

// StorageKeyReferenced reports whether any attachment still points at a
// content-addressed key. It intentionally spans tenants: deduplicated bytes
// are shared, and only the reference count is consulted.
func (r *TaskRepo) StorageKeyReferenced(ctx context.Context, storageKey string) (bool, error) {
	var exists bool
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT EXISTS (SELECT 1 FROM task_attachments WHERE storage_key=$1)`, storageKey).Scan(&exists)
	return exists, wrapQuery(err, "reference attachment storage key")
}

// LockStorageKey takes a transaction-scoped advisory lock on one stored
// object. It spans tenants, as the object does.
func (r *TaskRepo) LockStorageKey(ctx context.Context, storageKey string) error {
	_, err := r.store.db(ctx).Exec(ctx,
		`SELECT pg_advisory_xact_lock(hashtextextended('attachment-blob:' || $1::text, 0))`, storageKey)
	return wrapQuery(err, "lock attachment storage key")
}

// RemoveUnreferenced calls remove while it holds the lock on one stored
// object, unless an attachment references the object or its lock is taken. It
// does not wait for the lock: whoever holds it is using or removing the object.
func (r *TaskRepo) RemoveUnreferenced(ctx context.Context, storageKey string, remove func(context.Context) error) (bool, error) {
	removed := false
	err := r.store.InTx(ctx, func(ctx context.Context) error {
		var locked bool
		if err := r.store.db(ctx).QueryRow(ctx,
			`SELECT pg_try_advisory_xact_lock(hashtextextended('attachment-blob:' || $1::text, 0))`,
			storageKey).Scan(&locked); err != nil {
			return wrapQuery(err, "lock attachment storage key")
		}
		if !locked {
			return nil
		}
		referenced, err := r.StorageKeyReferenced(ctx, storageKey)
		if err != nil || referenced {
			return err
		}
		if err := remove(ctx); err != nil {
			return err
		}
		removed = true
		return nil
	})
	return removed, err
}

// StorageUsage returns a tenant's logical attachment bytes and row count.
// Identical content is deduplicated on disk but counted once per attachment
// here, which is the quota the uploader sees.
func (r *TaskRepo) StorageUsage(ctx context.Context, tenantID string) (int64, int, error) {
	var bytes int64
	var count int
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT COALESCE(SUM(size_bytes),0), count(*) FROM task_attachments WHERE tenant_id=$1`,
		tenantID).Scan(&bytes, &count)
	return bytes, count, wrapQuery(err, "attachment storage usage")
}

// TaskAttachmentCount is the number of attachments on one task.
func (r *TaskRepo) TaskAttachmentCount(ctx context.Context, tenantID, taskID string) (int, error) {
	var count int
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT count(*) FROM task_attachments WHERE tenant_id=$1 AND task_id=$2`,
		tenantID, taskID).Scan(&count)
	return count, wrapQuery(err, "count task attachments")
}

// ReferencedStorageKeys lists every key still pointed at by metadata. The
// worker's garbage collector uses it to find orphaned blobs, including blobs
// whose task rows were removed by ON DELETE CASCADE.
func (r *TaskRepo) ReferencedStorageKeys(ctx context.Context) ([]string, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT DISTINCT storage_key FROM task_attachments WHERE storage_key <> ''`)
	if err != nil {
		return nil, wrapQuery(err, "list referenced storage keys")
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, wrapQuery(err, "referenced storage key row")
		}
		out = append(out, key)
	}
	return out, wrapQuery(rows.Err(), "referenced storage key row")
}

// TaskTypeRepo implements application/task.TaskTypeRepository.
type TaskTypeRepo struct {
	store *Store
}

func NewTaskTypeRepo(store *Store) *TaskTypeRepo { return &TaskTypeRepo{store: store} }

func (r *TaskTypeRepo) Upsert(ctx context.Context, t *dtask.TaskType) error {
	if err := r.store.requireWorkspace(ctx, t.TenantID, t.WorkspaceID); err != nil {
		return err
	}
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
                INSERT INTO task_type_definitions (id, tenant_id, workspace_id, key, name, description, icon, color, workflow_key,
                        required_capabilities, allow_children, attribute_schema, default_permissions, sort_order, active, created_at, updated_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,now(),now())
                ON CONFLICT (tenant_id, key) DO UPDATE SET
                        name=EXCLUDED.name, description=EXCLUDED.description, icon=EXCLUDED.icon, color=EXCLUDED.color,
                        workflow_key=EXCLUDED.workflow_key, required_capabilities=EXCLUDED.required_capabilities,
                        allow_children=EXCLUDED.allow_children, attribute_schema=EXCLUDED.attribute_schema,
                        default_permissions=EXCLUDED.default_permissions, sort_order=EXCLUDED.sort_order, active=EXCLUDED.active, updated_at=now()`,
		t.ID, t.TenantID, interfaceOrNil(t.WorkspaceID), t.Key, t.Name, t.Description, t.Icon, t.Color, t.WorkflowKey,
		jsonArray(mustJSON(t.RequiredCapabilities)), t.AllowChildren, jsonArray(mustJSON(t.AttributeSchema)),
		jsonArray(mustJSON(t.DefaultPermissions)), t.SortOrder, t.Active)
	return wrapQuery(err, "upsert task type")
}

func scanTaskType(row pgxRow) (*dtask.TaskType, error) {
	var t dtask.TaskType
	var workspaceID *string
	var requiredCaps, attrSchema, defaultPerms []byte
	if err := row.Scan(&t.ID, &t.TenantID, &workspaceID, &t.Key, &t.Name, &t.Description, &t.Icon, &t.Color,
		&t.WorkflowKey, &requiredCaps, &t.AllowChildren, &attrSchema, &defaultPerms, &t.SortOrder, &t.Active); err != nil {
		return nil, wrapQuery(err, "task type")
	}
	t.WorkspaceID = workspaceID
	t.RequiredCapabilities = scanStrings(requiredCaps)
	t.AttributeSchema = mustScanAttributes(attrSchema)
	t.DefaultPermissions = scanStrings(defaultPerms)
	return &t, nil
}

func mustScanAttributes(b []byte) []mustAttributeDef {
	var out []mustAttributeDef
	if len(b) == 0 {
		return out
	}
	_ = jsonUnmarshal(b, &out)
	return out
}

func (r *TaskTypeRepo) Get(ctx context.Context, tenantID, key string) (*dtask.TaskType, error) {
	return scanTaskType(r.store.db(ctx).QueryRow(ctx, `
                SELECT id, tenant_id, workspace_id, key, name, description, icon, color, workflow_key,
                        required_capabilities, allow_children, attribute_schema, default_permissions, sort_order, active
                FROM task_type_definitions WHERE tenant_id=$1 AND key=$2`, tenantID, key))
}

func (r *TaskTypeRepo) List(ctx context.Context, tenantID string, workspaceID *string, page pagination.PageRequest) ([]dtask.TaskType, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1 AND active=TRUE`
	args := []any{tenantID}
	if workspaceID != nil {
		args = append(args, *workspaceID)
		where += ` AND (workspace_id=$` + itoaArg(len(args)) + ` OR workspace_id IS NULL)`
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM task_type_definitions WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count task types")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `
                SELECT id, tenant_id, workspace_id, key, name, description, icon, color, workflow_key,
                        required_capabilities, allow_children, attribute_schema, default_permissions, sort_order, active
                FROM task_type_definitions WHERE `+where+` ORDER BY sort_order LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list task types")
	}
	defer rows.Close()
	var out []dtask.TaskType
	for rows.Next() {
		t, err := scanTaskType(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	return out, total, wrapQuery(rows.Err(), "list task types")
}

const cardTemplateCols = `id, tenant_id, workspace_id, board_id, name, description, type_key, priority,
	required_fields, checklist, default_labels, default_assignee_ids, attributes, active,
	created_by, created_at, updated_at`

func scanCardTemplate(row pgxRow) (*dtask.CardTemplate, error) {
	var t dtask.CardTemplate
	var boardID *string
	var required, checklist, labels, assignees, attrs []byte
	if err := row.Scan(&t.ID, &t.TenantID, &t.WorkspaceID, &boardID, &t.Name, &t.Description,
		&t.TypeKey, &t.Priority, &required, &checklist, &labels, &assignees, &attrs,
		&t.Active, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "card template")
	}
	t.BoardID = boardID
	t.RequiredFields = scanStrings(required)
	t.Checklist = scanStrings(checklist)
	t.DefaultLabels = scanStrings(labels)
	t.DefaultAssigneeIDs = scanStrings(assignees)
	t.Attributes = json.RawMessage(orDefaultJSON(attrs))
	return &t, nil
}

func templateNameTaken() error {
	return apperrors.Conflict("a template with this name already exists in the workspace")
}

func (r *TaskRepo) CreateTemplate(ctx context.Context, t *dtask.CardTemplate) error {
	if err := r.store.requireWorkspace(ctx, t.TenantID, &t.WorkspaceID); err != nil {
		return err
	}
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO card_templates (id, tenant_id, workspace_id, board_id, name, description, type_key,
			priority, required_fields, checklist, default_labels, default_assignee_ids, attributes,
			active, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		t.ID, t.TenantID, t.WorkspaceID, interfaceOrNil(t.BoardID), t.Name, t.Description, t.TypeKey,
		t.Priority, jsonArray(mustJSON(t.RequiredFields)), jsonArray(mustJSON(t.Checklist)),
		jsonArray(mustJSON(t.DefaultLabels)), jsonArray(mustJSON(t.DefaultAssigneeIDs)),
		jsonOrObject(t.Attributes), t.Active, t.CreatedBy, t.CreatedAt, t.UpdatedAt)
	if uniqueViolation(err) {
		return templateNameTaken()
	}
	return wrapQuery(err, "create card template")
}

func (r *TaskRepo) GetTemplate(ctx context.Context, tenantID, templateID string) (*dtask.CardTemplate, error) {
	return scanCardTemplate(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+cardTemplateCols+` FROM card_templates WHERE tenant_id=$1 AND id=$2`, tenantID, templateID))
}

func (r *TaskRepo) ListTemplates(ctx context.Context, tenantID, workspaceID string, scope policy.ReadScope) ([]dtask.CardTemplate, error) {
	args := []any{tenantID, workspaceID}
	readable := ""
	if !scope.All {
		readable = ` AND (board_id IS NULL OR EXISTS (SELECT 1 FROM board_definitions b WHERE b.tenant_id=card_templates.tenant_id AND b.id=card_templates.board_id` +
			ReadableBoards(scope, "b", &args) + `))`
	}
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT `+cardTemplateCols+` FROM card_templates
		WHERE tenant_id=$1 AND ($2='' OR workspace_id=$2::uuid)`+readable+`
		ORDER BY active DESC, name`, args...)
	if err != nil {
		return nil, wrapQuery(err, "list card templates")
	}
	defer rows.Close()
	out := []dtask.CardTemplate{}
	for rows.Next() {
		t, err := scanCardTemplate(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, wrapQuery(rows.Err(), "list card templates")
}

func (r *TaskRepo) UpdateTemplate(ctx context.Context, t *dtask.CardTemplate) error {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE card_templates SET board_id=$3, name=$4, description=$5, type_key=$6, priority=$7,
			required_fields=$8, checklist=$9, default_labels=$10, default_assignee_ids=$11,
			attributes=$12, active=$13, updated_at=$14
		WHERE tenant_id=$1 AND id=$2`,
		t.TenantID, t.ID, interfaceOrNil(t.BoardID), t.Name, t.Description, t.TypeKey, t.Priority,
		jsonArray(mustJSON(t.RequiredFields)), jsonArray(mustJSON(t.Checklist)),
		jsonArray(mustJSON(t.DefaultLabels)), jsonArray(mustJSON(t.DefaultAssigneeIDs)),
		jsonOrObject(t.Attributes), t.Active, t.UpdatedAt)
	if uniqueViolation(err) {
		return templateNameTaken()
	}
	if err != nil {
		return wrapQuery(err, "update card template")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("card template")
	}
	return nil
}

func (r *TaskRepo) DeleteTemplate(ctx context.Context, tenantID, templateID string) error {
	ct, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM card_templates WHERE tenant_id=$1 AND id=$2`, tenantID, templateID)
	if err != nil {
		return wrapQuery(err, "delete card template")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("card template")
	}
	return nil
}

func (r *TaskRepo) ToggleReaction(ctx context.Context, reaction *dtask.Reaction) (bool, error) {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		INSERT INTO task_reactions (id, tenant_id, task_id, target_type, target_id, emoji, identity_id, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (target_type, target_id, emoji, identity_id) DO NOTHING`,
		reaction.ID, reaction.TenantID, reaction.TaskID, reaction.TargetType, reaction.TargetID,
		reaction.Emoji, reaction.IdentityID, reaction.CreatedAt)
	if err != nil {
		return false, wrapQuery(err, "add reaction")
	}
	if ct.RowsAffected() > 0 {
		return true, nil
	}
	_, err = db.Exec(ctx, `
		DELETE FROM task_reactions
		WHERE tenant_id=$1 AND target_type=$2 AND target_id=$3 AND emoji=$4 AND identity_id=$5`,
		reaction.TenantID, reaction.TargetType, reaction.TargetID, reaction.Emoji, reaction.IdentityID)
	return false, wrapQuery(err, "remove reaction")
}

func (r *TaskRepo) ListReactions(ctx context.Context, tenantID, taskID string) ([]dtask.Reaction, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, task_id, target_type, target_id, emoji, identity_id, created_at
		FROM task_reactions WHERE tenant_id=$1 AND task_id=$2 ORDER BY created_at, id`, tenantID, taskID)
	if err != nil {
		return nil, wrapQuery(err, "list reactions")
	}
	defer rows.Close()
	out := []dtask.Reaction{}
	for rows.Next() {
		var rr dtask.Reaction
		if err := rows.Scan(&rr.ID, &rr.TenantID, &rr.TaskID, &rr.TargetType, &rr.TargetID,
			&rr.Emoji, &rr.IdentityID, &rr.CreatedAt); err != nil {
			return nil, wrapQuery(err, "reaction row")
		}
		out = append(out, rr)
	}
	return out, wrapQuery(rows.Err(), "reaction row")
}

// Timeline unions the card's subsystems into one normalized event stream.
// domain_events.aggregate_id is text while every other branch compares $2 as a
// uuid, so the event branches cast the parameter; the column stays bare to keep
// domain_events_aggregate_idx usable.
func (r *TaskRepo) Timeline(ctx context.Context, tenantID, taskID string, f dtask.TimelineFilter,
	page pagination.PageRequest) ([]dtask.TimelineEntry, int64, error) {
	page = page.Normalize()
	var kinds any
	if len(f.Kinds) > 0 {
		kinds = f.Kinds
	}
	var since, until any
	if f.Since != nil {
		since = *f.Since
	}
	if f.Until != nil {
		until = *f.Until
	}
	query := `
		WITH events AS (
			SELECT 'state'::text AS kind, h.id::text AS id, h.at AS at, h.actor_id, h.actor_type,
			       h.from_state || ' → ' || h.to_state AS title, COALESCE(h.note, '') AS detail,
			       jsonb_build_object('from_state', h.from_state, 'to_state', h.to_state,
			                          'transition_key', h.transition_key) AS meta
			FROM workflow_transition_history h
			WHERE h.tenant_id=$1 AND h.task_id=$2
			UNION ALL
			SELECT 'comment', cm.id::text, cm.created_at, cm.author_id, cm.author_type,
			       CASE WHEN cm.parent_id IS NULL THEN 'Comment' ELSE 'Reply' END,
			       left(cm.body, 500),
			       jsonb_build_object('comment_id', cm.id, 'parent_id', cm.parent_id, 'internal', cm.internal, 'rule_name', cm.automation_name)
			FROM task_comments cm WHERE cm.tenant_id=$1 AND cm.task_id=$2
			UNION ALL
			SELECT 'link', tr.id::text, tr.created_at, tr.created_by, 'identity',
			       tr.type_key || ' link', tr.to_task_id::text,
			       jsonb_build_object('type_key', tr.type_key, 'to_task_id', tr.to_task_id)
			FROM task_relationships tr WHERE tr.tenant_id=$1 AND tr.from_task_id=$2
			UNION ALL
			SELECT 'attachment', at.id::text, at.created_at, at.uploaded_by, 'identity',
			       'Attachment ' || at.file_name, at.content_type,
			       jsonb_build_object('file_name', at.file_name, 'size_bytes', at.size_bytes)
			FROM task_attachments at WHERE at.tenant_id=$1 AND at.task_id=$2
			UNION ALL
			SELECT 'review', rv.id::text, COALESCE(rv.decided_at, rv.requested_at), rv.reviewer_id, rv.reviewer_type,
			       'Review ' || rv.status, COALESCE(NULLIF(rv.summary, ''), rv.note),
			       jsonb_build_object('status', rv.status, 'verdict', rv.verdict)
			FROM task_reviews rv WHERE rv.tenant_id=$1 AND rv.task_id=$2
			UNION ALL
			SELECT 'automation', ev.id::text, ev.occurred_at, ev.actor_id, ev.actor_type,
			       'Automation event', ev.type, ev.payload
			FROM domain_events ev
			WHERE ev.tenant_id=$1 AND ev.aggregate_id=$2::text AND ev.type LIKE 'automation.%'
			UNION ALL
			SELECT 'assignee', ev.id::text, ev.occurred_at, ev.actor_id, ev.actor_type,
			       'Assignee changed', '', ev.payload
			FROM domain_events ev
			WHERE ev.tenant_id=$1 AND ev.aggregate_id=$2::text AND ev.aggregate_type='task'
			  AND (ev.type='task.assigned'
			       OR (ev.type='task.updated' AND ev.payload->'changed_fields' ? 'assignee_ids'))
		)
		SELECT kind, id, at, actor_id, actor_type, title, detail, meta, count(*) OVER() AS total
		FROM events
		WHERE ($3::text[] IS NULL OR kind = ANY($3))
		  AND ($4::timestamptz IS NULL OR at >= $4)
		  AND ($5::timestamptz IS NULL OR at <= $5)
		ORDER BY at DESC, id DESC LIMIT $6 OFFSET $7`
	rows, err := r.store.db(ctx).Query(ctx, query, tenantID, taskID, kinds, since, until, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "card timeline")
	}
	defer rows.Close()
	out := []dtask.TimelineEntry{}
	var total int64
	for rows.Next() {
		var entry dtask.TimelineEntry
		var meta []byte
		if err := rows.Scan(&entry.Kind, &entry.ID, &entry.At, &entry.ActorID, &entry.ActorType,
			&entry.Title, &entry.Detail, &meta, &total); err != nil {
			return nil, 0, wrapQuery(err, "timeline row")
		}
		entry.Meta = json.RawMessage(meta)
		out = append(out, entry)
	}
	return out, total, wrapQuery(rows.Err(), "timeline row")
}

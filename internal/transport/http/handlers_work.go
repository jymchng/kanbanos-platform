package http

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Board handlers (PRD 11).

func (s *Server) handleListBoards(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	workspaceID := r.URL.Query().Get("workspace_id")
	page, err := s.boards.List(r.Context(), tenantID, workspaceID, r.URL.Query().Get("q"), pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleCreateBoard(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appboard.CreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	board, err := s.boards.Create(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "create", "board", board.ID))
	writeCreated(w, board)
}

// Board configuration transfer (card #74): portable JSON without ids,
// ownership, timestamps or secret-looking config values.
func (s *Server) handleExportBoard(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	document, err := s.boards.Export(r.Context(), tenantID, idn.ID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, document)
}

func (s *Server) handleImportBoard(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in appboard.ImportInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.boards.Import(r.Context(), tenantID, idn.ID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	if !result.DryRun && s.audit != nil {
		_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "import", "board", result.BoardID))
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleGetBoard(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	board, err := s.boards.Get(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, board)
}

func (s *Server) handleUpdateBoard(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appboard.UpdateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	board, err := s.boards.Update(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, board)
}

func (s *Server) handleArchiveBoard(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.boards.Archive(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"archived": true})
}

func (s *Server) handleBoardSnapshot(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	includeCancelled := r.URL.Query().Get("include_cancelled") == "true" || r.URL.Query().Get("include_cancelled") == "1"
	snapshot, err := s.boards.Snapshot(r.Context(), tenantID, appboard.SnapshotOptions{
		BoardID: pathValue(r, "id"), Limit: limit, IncludeCancelled: includeCancelled,
		Filter: boardCardFilterFromQuery(r.URL.Query()),
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSONConditional(w, r, snapshot)
}

// boardCardFilterFromQuery reads the board's card filters, named as on GET
// /tasks, and returns nil when the request has none. Values within one filter
// are alternatives; different filters must all match.
func boardCardFilterFromQuery(q url.Values) *dtask.Filter {
	values := func(key string) []string { return nonEmptyValues(q, key) }
	f := dtask.Filter{
		CardText:      strings.TrimSpace(q.Get("q")),
		TypeKeys:      values("type"),
		Priorities:    values("priority"),
		AssigneeIDs:   values("assignee"),
		Tags:          values("tag"),
		ComponentIDs:  values("component_id"),
		FixVersionIDs: values("fix_version_id"),
		MilestoneIDs:  values("milestone"),
	}
	if q.Get("unassigned") == "true" {
		f.Unassigned = len(f.AssigneeIDs) == 0
		f.OrUnassigned = !f.Unassigned
	}
	if v := q.Get("cancelled"); v != "" {
		cancelled := v == "true" || v == "1"
		f.Cancelled = &cancelled
	}
	if f.CardText == "" && f.Cancelled == nil && !f.Unassigned &&
		len(f.TypeKeys)+len(f.Priorities)+len(f.AssigneeIDs)+len(f.Tags)+
			len(f.ComponentIDs)+len(f.FixVersionIDs)+len(f.MilestoneIDs) == 0 {
		return nil
	}
	return &f
}

func (s *Server) handleListViews(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	idn, _ := identityFrom(r)
	var boardID *string
	if v := r.URL.Query().Get("board_id"); v != "" {
		boardID = &v
	}
	views, err := s.boards.ListViews(r.Context(), tenantID, idn.ID, boardID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) handleSaveView(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	idn, _ := identityFrom(r)
	var in appboard.SaveViewInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	view, err := s.boards.SaveView(r.Context(), tenantID, idn.ID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, view)
}

func (s *Server) handleUpdateView(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	idn, _ := identityFrom(r)
	var in appboard.UpdateViewInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	view, err := s.boards.UpdateView(r.Context(), tenantID, idn.ID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleDeleteView(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	idn, _ := identityFrom(r)
	if err := s.boards.DeleteView(r.Context(), tenantID, idn.ID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// Workflow handlers (PRD 12).

func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	defs, err := s.workflows.ListPublished(r.Context(), tenantID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, defs)
}

func (s *Server) handleGetWorkflow(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	def, err := s.workflows.GetPublished(r.Context(), tenantID, pathValue(r, "key"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, def)
}

// Task handlers (PRD 13).

func (s *Server) handleListTaskTypes(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var workspaceID *string
	if v := r.URL.Query().Get("workspace_id"); v != "" {
		workspaceID = &v
	}
	page, err := s.taskTypes.List(r.Context(), tenantID, workspaceID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleCreateTaskType(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.TaskTypeInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	tt, err := s.taskTypes.Upsert(r.Context(), tenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, tt)
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	f, err := taskFilterFromQuery(r)
	if err != nil {
		writeError(w, err)
		return
	}
	unknown := unknownParams(r.URL.Query(), taskListParams)
	page := pageFromRequest(r).Normalize()
	cursor, err := pagination.DecodeNumberCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		writeError(w, err)
		return
	}
	if cursor != nil {
		if f.Sort.Field == dtask.SortVotes {
			writeError(w, apperrors.Validation("cursor paging is not supported for votes sort"))
			return
		}
		cursorSort, cursorOrder := cursor.Sort, cursor.Order
		if cursorSort == "" {
			cursorSort = string(dtask.SortNumber)
		}
		if cursorOrder == "" {
			cursorOrder = string(dtask.SortDescending)
		}
		if cursorSort != string(f.Sort.Field) || cursorOrder != string(f.Sort.Order) {
			writeError(w, apperrors.Validation("cursor does not match sort"))
			return
		}
		// Keyset paging: offset is ignored, the cursor is the position.
		result, total, err := s.tasks.ListCursor(r.Context(), tenantID, f,
			pagination.NumberCursorRequest{Limit: page.Limit, Cursor: cursor})
		if err != nil {
			writeError(w, err)
			return
		}
		hidden, err := s.tasks.CountHiddenPending(r.Context(), tenantID, f)
		if err != nil {
			writeError(w, err)
			return
		}
		writeTaskCursorPage(w, result, total, hidden, unknown)
		return
	}
	result, err := s.tasks.List(r.Context(), tenantID, f, page)
	if err != nil {
		writeError(w, err)
		return
	}
	hidden, err := s.tasks.CountHiddenPending(r.Context(), tenantID, f)
	if err != nil {
		writeError(w, err)
		return
	}
	// Hand the client a cursor for the last row so it can switch to keyset
	// paging for deep pages without guessing the opaque token. Only when the
	// page is full and the total says something follows it.
	var next string
	if items := result.Items; f.Sort.Field != dtask.SortVotes && len(items) == page.Limit &&
		int64(page.Offset+len(items)) < result.Total {
		last := items[len(items)-1]
		next = pagination.NumberCursor{
			Number: last.Number, ID: last.ID,
			Sort: string(f.Sort.Field), Order: string(f.Sort.Order), Key: last.SortKey(f.Sort),
		}.Encode()
	}
	writeTaskPage(w, result, next, hidden, unknown)
}

// Triage inbox (card #47): pending cards plus one bulk decision endpoint.
func (s *Server) handleListTriage(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	q := r.URL.Query()
	f := dtask.Filter{
		WorkspaceID:  q.Get("workspace_id"),
		Search:       q.Get("q"),
		TypeKeys:     q["type"],
		Priorities:   q["priority"],
		TriageStates: []string{string(dtask.TriagePending)},
	}
	if v := q.Get("board_id"); v != "" {
		f.BoardID = &v
	}
	result, err := s.tasks.List(r.Context(), tenantID, f, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, result)
}

func (s *Server) handleTriageActions(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.TriageInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	batch, err := s.tasks.Triage(r.Context(), tenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	if s.audit != nil {
		for _, result := range batch.Results {
			if result.Task != nil {
				_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "triage", "task", result.TaskID))
			}
		}
	}
	writeJSON(w, http.StatusOK, batch)
}

// taskListParams are the query parameters GET /tasks reads. The specification
// lists the same ones, and each filter among them must reach the task filter
// (TestTaskListParameters).
var taskListParams = []string{
	"affects_version_id", "assignee", "blocked", "board_id", "cancelled", "component_id",
	"count", "cursor", "due_after", "due_before", "duplicate_of", "find", "fix_version_id",
	"include_cancelled_archived", "limit", "milestone", "min_votes", "node_id", "offset",
	"order", "parent_id", "priority", "q", "resolution", "sort", "state", "tag",
	"triage_state", "type", "unassigned", "voted_by", "workspace_id",
}

// unknownParams names the query parameters that are not known, sorted. A list
// reports them in meta.unknown_parameters: a mistyped filter would otherwise
// look applied, while refusing the request would break clients that send one.
func unknownParams(q url.Values, known []string) []string {
	var unknown []string
	for name := range q {
		if !slices.Contains(known, name) {
			unknown = append(unknown, name)
		}
	}
	slices.Sort(unknown)
	return unknown
}

func nonEmptyValues(q url.Values, key string) []string {
	return slices.DeleteFunc(slices.Clone(q[key]), func(v string) bool { return v == "" })
}

func taskFilterFromQuery(r *http.Request) (dtask.Filter, error) {
	q := r.URL.Query()
	f := dtask.Filter{
		WorkspaceID: q.Get("workspace_id"),
	}
	f.TypeKeys = q["type"]
	f.StateKeys = q["state"]
	f.Priorities = q["priority"]
	f.AssigneeIDs = q["assignee"]
	f.Tags = q["tag"]
	f.TriageStates = q["triage_state"]
	f.Resolutions = q["resolution"]
	if v := q.Get("duplicate_of"); v != "" {
		f.DuplicateOf = &v
	}
	if v := q.Get("board_id"); v != "" {
		f.BoardID = &v
	}
	if v := q.Get("node_id"); v != "" {
		f.NodeID = &v
	}
	if v := q.Get("parent_id"); v != "" {
		f.ParentID = &v
	}
	for _, ids := range []struct {
		param string
		into  *[]string
	}{
		{"component_id", &f.ComponentIDs},
		{"affects_version_id", &f.AffectsVersionIDs},
		{"fix_version_id", &f.FixVersionIDs},
		{"milestone", &f.MilestoneIDs},
	} {
		*ids.into = nonEmptyValues(q, ids.param)
		for _, v := range *ids.into {
			if !id.IsUUID(v) {
				return f, apperrors.Validation("%s must be a UUID", ids.param)
			}
		}
	}
	if q.Get("unassigned") == "true" {
		f.Unassigned = true
	}
	f.VotedBy = q.Get("voted_by")
	if f.Find = strings.TrimSpace(q.Get("find")); f.Find != "" {
		if q.Get("cursor") != "" || q.Get("offset") != "" || q.Get("sort") != "" {
			return f, apperrors.Validation("find returns one page: it cannot be combined with cursor, offset or sort")
		}
	}
	if v := q.Get("min_votes"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return f, apperrors.Validation("min_votes must be a non-negative integer")
		}
		f.MinVotes = n
	}
	if v := q.Get("cancelled"); v != "" {
		include := v == "true" || v == "1"
		f.Cancelled = &include
	}
	if v := q.Get("blocked"); v != "" {
		blocked := v == "true" || v == "1"
		f.Blocked = &blocked
	}
	if q.Get("include_cancelled_archived") == "true" {
		f.IncludeCancelledArchived = true
	}
	if v := q.Get("due_before"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return f, apperrors.Validation("due_before must be RFC3339")
		}
		f.DueBefore = &t
	}
	if v := q.Get("due_after"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return f, apperrors.Validation("due_after must be RFC3339")
		}
		f.DueAfter = &t
	}
	f.Sort = dtask.ListSort{
		Field: dtask.SortField(q.Get("sort")),
		Order: dtask.SortOrder(q.Get("order")),
	}.Normalize()
	if !f.Sort.Field.Valid() {
		return f, apperrors.Validation("sort must be number, created_at, priority or votes")
	}
	if !f.Sort.Order.Valid() {
		return f, apperrors.Validation("order must be asc or desc")
	}
	// q is the card query language when it looks structured, and the plain
	// title/description search otherwise (the pre-query behavior).
	if raw := strings.TrimSpace(q.Get("q")); raw != "" {
		if dtask.LooksStructuredQuery(raw) {
			parsed, err := dtask.ParseQuery(raw)
			if err != nil {
				return f, apperrors.Validation("%v", err)
			}
			mergeTaskQuery(&f, parsed)
		} else {
			f.Search = raw
		}
	}
	// A board listing is board work: cards still in triage are excluded
	// unless the caller explicitly asks for a triage state.
	f.ApplyBoardTriageDefault()
	// Board listings may report a planner-estimated total: the page is what
	// the board renders, and an exact COUNT(*) over a large board doubles the
	// work. The repository still counts exactly whenever a narrowing filter
	// is present; count=exact opts out for clients that need the precise total.
	if f.BoardID != nil && q.Get("count") != "exact" {
		f.ApproximateTotal = true
	}
	return f, nil
}

func (s *Server) handleListCardTemplates(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	items, err := s.tasks.ListCardTemplates(r.Context(), tenantID, r.URL.Query().Get("workspace_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateCardTemplate(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in dtask.CardTemplateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	t, err := s.tasks.CreateCardTemplate(r.Context(), tenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, t)
}

func (s *Server) handleGetCardTemplate(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	t, err := s.tasks.GetCardTemplate(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleUpdateCardTemplate(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in dtask.CardTemplateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	t, err := s.tasks.UpdateCardTemplate(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleDeleteCardTemplate(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.tasks.DeleteCardTemplate(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var in apptask.CreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	task, err := s.tasks.Create(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(task.TenantID, "create", "task", task.ID))
	writeCreated(w, task)
}

// taskPayload is the single-task representation: the task fields stay flat
// (embedded) and the collaboration aggregates are additive keys, so existing
// clients keep working.
type taskPayload struct {
	*dtask.Task
	Reviews  dtask.ReviewSummary `json:"reviews"`
	Handoffs []dagent.Handoff    `json:"handoffs"`
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	task, err := s.tasks.Get(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	summary, err := s.tasks.ReviewSummary(r.Context(), tenantID, task.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	handoffs, err := s.agents.ListHandoffs(r.Context(), tenantID, task.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, taskPayload{Task: task, Reviews: summary, Handoffs: handoffs})
}

func (s *Server) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in dtask.UpdateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	if in.ExpectedVersion == 0 {
		writeError(w, apperrors.Validation("expected_version is required for optimistic concurrency"))
		return
	}
	task, err := s.tasks.Update(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleArchiveTask(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.tasks.Archive(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"archived": true})
}

func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.CancelInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	task, err := s.tasks.Cancel(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventWithAfter(tenantID, "cancel", "task", task.ID, map[string]any{
		"reason": task.CancelReason, "state_key": task.StateKey, "archived": task.ArchivedAt != nil,
	}))
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleReopenTask(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.ReopenInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	// Keep the cancellation record for the audit trail: the service clears
	// it from the task once the reopen succeeds.
	before, _ := s.tasks.Get(r.Context(), tenantID, pathValue(r, "id"))
	task, err := s.tasks.Reopen(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	var beforePayload map[string]any
	if before != nil {
		beforePayload = map[string]any{
			"state_key": before.StateKey, "cancelled_at": before.CancelledAt,
			"cancelled_by": before.CancelledBy, "cancel_reason": before.CancelReason,
			"cancelled_from_state": before.CancelledFromState,
		}
	}
	_ = s.audit.Record(r.Context(), auditEventWithChanges(tenantID, "reopen", "task", task.ID,
		beforePayload, map[string]any{"note": in.Note, "state_key": task.StateKey}))
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleRestoreTask(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	task, err := s.tasks.Restore(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventWithAfter(tenantID, "restore", "task", task.ID, map[string]any{
		"state_key": task.StateKey, "cancelled": task.IsCancelled(),
	}))
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleTaskTransition(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.TransitionInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	task, err := s.tasks.Transition(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "transition", "task", task.ID))
	writeJSON(w, http.StatusOK, task)
}

// handleRevertTaskState returns a card to the state before one history entry.
// The reason is mandatory and the expected version makes the repair
// optimistic; the audit entry records both states and the source history id.
func (s *Server) handleRevertTaskState(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.RevertInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	before, _ := s.tasks.Get(r.Context(), tenantID, pathValue(r, "id"))
	task, err := s.tasks.RevertState(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	beforeState, beforeVersion := "", 0
	if before != nil {
		beforeState, beforeVersion = before.StateKey, before.Version
	}
	_ = s.audit.Record(r.Context(), auditEventWithChanges(tenantID, "revert", "task", task.ID,
		map[string]any{"state_key": beforeState, "version": beforeVersion},
		map[string]any{"state_key": task.StateKey, "version": task.Version,
			"history_id": in.HistoryID, "expected_version": in.ExpectedVersion, "reason": in.Reason}))
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleTaskTransitions(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	transitions, err := s.tasks.TransitionsFor(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, transitions)
}

func (s *Server) handleListTaskReactions(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	reactions, err := s.tasks.ListReactions(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reactions)
}

func (s *Server) handleToggleTaskReaction(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.ReactionInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	reactions, err := s.tasks.ToggleReaction(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reactions)
}

func (s *Server) handleTaskTimeline(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	q := r.URL.Query()
	f := dtask.TimelineFilter{Kinds: q["kind"]}
	if v := q.Get("since"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, apperrors.Validation("since must be RFC3339"))
			return
		}
		f.Since = &t
	}
	if v := q.Get("until"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			writeError(w, apperrors.Validation("until must be RFC3339"))
			return
		}
		f.Until = &t
	}
	page, err := s.tasks.Timeline(r.Context(), tenantID, pathValue(r, "id"), f, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleTaskHistory(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	req, err := cursorFromRequest(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.tasks.RequireReadable(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	history, err := s.workflows.ListHistoryPage(r.Context(), tenantID, pathValue(r, "id"), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCursorPage(w, history)
}

// handleTaskVersions returns the version timeline projected from the task's
// transactional events, newest first.
func (s *Server) handleTaskVersions(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	versions, err := s.tasks.ListVersions(r.Context(), tenantID, pathValue(r, "id"), pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, versions)
}

func (s *Server) handleListComments(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	req, err := cursorFromRequest(r)
	if err != nil {
		writeError(w, err)
		return
	}
	comments, err := s.tasks.ListCommentsPage(r.Context(), tenantID, pathValue(r, "id"), req)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCursorPage(w, comments)
}

func (s *Server) handleAddComment(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.CommentInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	comment, err := s.tasks.AddComment(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, comment)
}

func (s *Server) handleResolveComment(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	// An empty body is allowed for a plain resolve.
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, err)
			return
		}
	}
	comment, err := s.tasks.ResolveComment(r.Context(), tenantID, pathValue(r, "id"), pathValue(r, "commentId"), in.Note)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, comment)
}

func (s *Server) handleUnresolveComment(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	comment, err := s.tasks.UnresolveComment(r.Context(), tenantID, pathValue(r, "id"), pathValue(r, "commentId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, comment)
}

func (s *Server) handleListTaskRelationships(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	rels, err := s.tasks.ListRelationships(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rels)
}

func (s *Server) handleCreateTaskRelationship(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.CreateRelationshipInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	in.FromTaskID = pathValue(r, "id")
	rel, err := s.tasks.CreateRelationship(r.Context(), tenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, rel)
}

func (s *Server) handleDeleteTaskRelationship(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.tasks.DeleteRelationship(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleListAttachments(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	atts, err := s.tasks.ListAttachments(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, atts)
}

func (s *Server) handleAddAttachment(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	taskID := pathValue(r, "id")
	// Base64 JSON is ~4/3 the raw size, so the request cap is twice the file
	// limit; the service enforces the real 10 MiB limit on decoded bytes.
	r.Body = http.MaxBytesReader(w, r.Body, 2*apptask.MaxAttachmentBytes)

	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		if err := r.ParseMultipartForm(2 * apptask.MaxAttachmentBytes); err != nil {
			writeError(w, apperrors.Validation("invalid multipart upload: %v", err))
			return
		}
		file, header, err := r.FormFile("file")
		if err != nil {
			writeError(w, apperrors.Validation("multipart field %q is required", "file"))
			return
		}
		defer func() { _ = file.Close() }()
		data, err := io.ReadAll(io.LimitReader(file, apptask.MaxAttachmentBytes+1))
		if err != nil {
			writeError(w, apperrors.Validation("failed to read uploaded file"))
			return
		}
		att, err := s.tasks.UploadAttachment(r.Context(), tenantID, apptask.UploadAttachmentInput{
			TaskID: taskID, FileName: header.Filename, ContentType: header.Header.Get("Content-Type"), Data: data,
		})
		if err != nil {
			writeError(w, err)
			return
		}
		writeCreated(w, att)
		return
	}

	var in struct {
		FileName    string `json:"file_name"`
		ContentType string `json:"content_type"`
		DataBase64  string `json:"data_base64"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeError(w, apperrors.Validation("invalid JSON body: %v", err))
		return
	}
	if in.DataBase64 == "" {
		writeError(w, apperrors.Validation("data_base64 is required: an attachment is created from its bytes"))
		return
	}

	raw := in.DataBase64
	if strings.HasPrefix(raw, "data:") {
		if comma := strings.IndexByte(raw, ','); comma >= 0 {
			if in.ContentType == "" {
				in.ContentType = raw[len("data:"):comma]
			}
			raw = raw[comma+1:]
		}
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		writeError(w, apperrors.Validation("data_base64 is not valid base64"))
		return
	}
	att, err := s.tasks.UploadAttachment(r.Context(), tenantID, apptask.UploadAttachmentInput{
		TaskID: taskID, FileName: in.FileName, ContentType: in.ContentType, Data: data,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, att)
}

// handleGetAttachmentContent streams stored bytes: allowed image types inline,
// anything else as a download. Content is immutable (content-addressed), so it
// is cacheable privately for a year.
func (s *Server) handleGetAttachmentContent(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	att, content, err := s.tasks.GetAttachment(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	defer func() { _ = content.Close() }()

	contentType, inline := apptask.ServedAttachmentType(att.ContentType)
	disposition := "attachment"
	if inline {
		disposition = "inline"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(att.SizeBytes, 10))
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": att.FileName}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	if att.Checksum != "" {
		w.Header().Set("ETag", `"`+att.Checksum+`"`)
	}
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, content); err != nil {
		s.logger.Warn("attachment stream failed", "attachment_id", att.ID, "error", err)
	}
}

func (s *Server) handleDeleteAttachment(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.tasks.DeleteAttachment(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// mergeTaskQuery applies the parsed card predicates on top of the URL
// filters. Scope (workspace/board/node) is never replaced by a query.
func mergeTaskQuery(f *dtask.Filter, q *dtask.Query) {
	qf := q.Filter
	if len(qf.TypeKeys) > 0 {
		f.TypeKeys = qf.TypeKeys
	}
	if len(qf.ExcludeTypeKeys) > 0 {
		f.ExcludeTypeKeys = qf.ExcludeTypeKeys
	}
	if len(qf.StateKeys) > 0 {
		f.StateKeys = qf.StateKeys
	}
	if len(qf.ExcludeStateKeys) > 0 {
		f.ExcludeStateKeys = qf.ExcludeStateKeys
	}
	if len(qf.Priorities) > 0 {
		f.Priorities = qf.Priorities
	}
	if len(qf.ExcludePriorities) > 0 {
		f.ExcludePriorities = qf.ExcludePriorities
	}
	if len(qf.AssigneeIDs) > 0 {
		f.AssigneeIDs = qf.AssigneeIDs
	}
	if len(qf.ExcludeAssigneeIDs) > 0 {
		f.ExcludeAssigneeIDs = qf.ExcludeAssigneeIDs
	}
	if qf.Unassigned {
		f.Unassigned = true
	}
	if len(qf.Tags) > 0 {
		f.Tags = qf.Tags
	}
	if len(qf.ExcludeTags) > 0 {
		f.ExcludeTags = qf.ExcludeTags
	}
	if qf.Search != "" {
		f.Search = qf.Search
	}
	if qf.ParentID != nil {
		f.ParentID = qf.ParentID
	}
	if qf.LinkedTaskID != nil {
		f.LinkedTaskID = qf.LinkedTaskID
	}
	if qf.Blocked != nil {
		f.Blocked = qf.Blocked
	}
	if qf.DueBefore != nil {
		f.DueBefore = qf.DueBefore
	}
	if qf.DueAfter != nil {
		f.DueAfter = qf.DueAfter
	}
	if qf.CreatedBefore != nil {
		f.CreatedBefore = qf.CreatedBefore
	}
	if qf.CreatedAfter != nil {
		f.CreatedAfter = qf.CreatedAfter
	}
	if qf.UpdatedBefore != nil {
		f.UpdatedBefore = qf.UpdatedBefore
	}
	if qf.UpdatedAfter != nil {
		f.UpdatedAfter = qf.UpdatedAfter
	}
	if q.Sort.Field.Valid() {
		f.Sort = q.Sort.Normalize()
	}
}

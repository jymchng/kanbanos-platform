package http

import (
	"net/http"
	"strconv"
	"time"

	appboard "github.com/kanbanos/platform/internal/application/board"
	apptask "github.com/kanbanos/platform/internal/application/task"
	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// Board handlers (PRD 11).

func (s *Server) handleListBoards(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	workspaceID := r.URL.Query().Get("workspace_id")
	page, err := s.boards.List(r.Context(), tenantID, workspaceID, pageFromRequest(r))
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
	var in appboard.CreateInput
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
	snapshot, err := s.boards.Snapshot(r.Context(), tenantID, appboard.SnapshotOptions{BoardID: pathValue(r, "id"), Limit: limit})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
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
	page, err := s.tasks.List(r.Context(), tenantID, f, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func taskFilterFromQuery(r *http.Request) (dtask.Filter, error) {
	q := r.URL.Query()
	f := dtask.Filter{
		WorkspaceID: q.Get("workspace_id"),
		Search:      q.Get("q"),
	}
	f.TypeKeys = q["type"]
	f.StateKeys = q["state"]
	f.Priorities = q["priority"]
	f.AssigneeIDs = q["assignee"]
	f.Tags = q["tag"]
	if v := q.Get("board_id"); v != "" {
		f.BoardID = &v
	}
	if v := q.Get("node_id"); v != "" {
		f.NodeID = &v
	}
	if v := q.Get("parent_id"); v != "" {
		f.ParentID = &v
	}
	if q.Get("unassigned") == "true" {
		f.Unassigned = true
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
	return f, nil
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

func (s *Server) handleTaskTransitions(w http.ResponseWriter, r *http.Request) {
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
	wf, err := s.workflows.GetPublished(r.Context(), tenantID, task.WorkflowKey)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, appworkflow.AllowedTransitions(wf, task.StateKey))
}

func (s *Server) handleTaskHistory(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	history, err := s.workflows.ListHistory(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, history)
}

func (s *Server) handleListComments(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	comments, err := s.tasks.ListComments(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, comments)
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
	var in struct {
		FileName    string `json:"file_name"`
		ContentType string `json:"content_type"`
		SizeBytes   int64  `json:"size_bytes"`
		StorageKey  string `json:"storage_key"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	att, err := s.tasks.AddAttachment(r.Context(), tenantID, apptask.AddAttachmentInput{
		TaskID: pathValue(r, "id"), FileName: in.FileName, ContentType: in.ContentType,
		SizeBytes: in.SizeBytes, StorageKey: in.StorageKey,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, att)
}

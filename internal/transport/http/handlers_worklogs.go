package http

import (
	"net/http"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
)

func worklogFilter(r *http.Request) (dtask.WorklogFilter, error) {
	filter := dtask.WorklogFilter{AuthorID: r.URL.Query().Get("author_id")}
	from, err := parseDateParam(r.URL.Query().Get("from"), false)
	if err != nil {
		return filter, err
	}
	to, err := parseDateParam(r.URL.Query().Get("to"), true)
	if err != nil {
		return filter, err
	}
	if !from.IsZero() {
		filter.From = &from
	}
	if !to.IsZero() {
		filter.To = &to
	}
	return filter, nil
}

func (s *Server) handleListWorklogs(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	filter, err := worklogFilter(r)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := s.tasks.ListWorklogs(r.Context(), tenantID, pathValue(r, "id"), filter)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleCreateWorklog(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.WorklogInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	entry, err := s.tasks.CreateWorklog(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, entry)
}

func (s *Server) handleUpdateWorklog(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.WorklogInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	entry, err := s.tasks.UpdateWorklog(r.Context(), tenantID, pathValue(r, "id"), pathValue(r, "worklogId"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleDeleteWorklog(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.tasks.DeleteWorklog(r.Context(), tenantID, pathValue(r, "id"), pathValue(r, "worklogId")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleWorklogRollup(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	filter, err := worklogFilter(r)
	if err != nil {
		writeError(w, err)
		return
	}
	rollup, err := s.tasks.RollupWorklogs(r.Context(), tenantID,
		r.URL.Query().Get("workspace_id"), r.URL.Query().Get("board_id"), filter.From, filter.To)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rollup)
}

package http

import (
	"net/http"

	dtask "github.com/kanbanos/platform/internal/domain/task"
)

func (s *Server) handleTaskEngagement(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	engagement, err := s.tasks.GetEngagement(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, engagement)
}

func (s *Server) engagementAction(
	w http.ResponseWriter,
	r *http.Request,
	write func(tenantID, taskID string) (*dtask.Engagement, error),
) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	engagement, err := write(tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, engagement)
}

func (s *Server) handleWatchTask(w http.ResponseWriter, r *http.Request) {
	s.engagementAction(w, r, func(tenantID, taskID string) (*dtask.Engagement, error) {
		return s.tasks.Watch(r.Context(), tenantID, taskID)
	})
}

func (s *Server) handleUnwatchTask(w http.ResponseWriter, r *http.Request) {
	s.engagementAction(w, r, func(tenantID, taskID string) (*dtask.Engagement, error) {
		return s.tasks.Unwatch(r.Context(), tenantID, taskID)
	})
}

func (s *Server) handleVoteTask(w http.ResponseWriter, r *http.Request) {
	s.engagementAction(w, r, func(tenantID, taskID string) (*dtask.Engagement, error) {
		return s.tasks.Vote(r.Context(), tenantID, taskID)
	})
}

func (s *Server) handleUnvoteTask(w http.ResponseWriter, r *http.Request) {
	s.engagementAction(w, r, func(tenantID, taskID string) (*dtask.Engagement, error) {
		return s.tasks.Unvote(r.Context(), tenantID, taskID)
	})
}

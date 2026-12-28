package http

import (
	"net/http"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	apptask "github.com/kanbanos/platform/internal/application/task"
)

// Review workflow (KOS-IMP-04): review requests, verdicts and the
// per-identity review queue.

func (s *Server) handleRequestReview(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.RequestReviewInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	reviews, err := s.tasks.RequestReview(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, reviews)
}

func (s *Server) handleListReviews(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	reviews, err := s.tasks.ListReviews(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, reviews)
}

func (s *Server) handleRecordReviewVerdict(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in apptask.RecordVerdictInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	review, err := s.tasks.RecordReviewVerdict(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, review)
}

func (s *Server) handleReviewQueue(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	page, err := s.tasks.ReviewQueue(r.Context(), idn.TenantID, idn.ID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

// Agent handoff notes (KOS-IMP-05).

func (s *Server) handleCreateHandoff(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appagent.HandoffInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	handoff, err := s.agents.CreateHandoff(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, handoff)
}

func (s *Server) handleListHandoffs(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.tasks.RequireReadable(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	handoffs, err := s.agents.ListHandoffs(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, handoffs)
}

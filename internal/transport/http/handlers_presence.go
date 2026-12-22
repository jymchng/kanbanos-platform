package http

import (
	"net/http"
	"strconv"
	"time"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// Agent presence and board activity (KOS-IMP-07).

func (s *Server) handleAgentHeartbeat(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in appagent.HeartbeatInput
	if r.ContentLength != 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, err)
			return
		}
	}
	presence, err := s.agents.Heartbeat(r.Context(), idn.TenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, presence)
}

func (s *Server) handleListAgentPresence(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	activeWithin := 5 * time.Minute
	if v := r.URL.Query().Get("active_within_seconds"); v != "" {
		seconds, err := strconv.Atoi(v)
		if err != nil || seconds < 0 {
			writeError(w, apperrors.Validation("active_within_seconds must be a non-negative integer"))
			return
		}
		activeWithin = time.Duration(seconds) * time.Second
	}
	var status *dagent.Status
	if v := r.URL.Query().Get("status"); v != "" {
		st := dagent.Status(v)
		if !st.Valid() {
			writeError(w, apperrors.Validation("unknown agent status %q", v))
			return
		}
		status = &st
	}
	page, err := s.agents.ListActivePresence(r.Context(), tenantID, activeWithin, status, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleBoardActivity(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	boardID := pathValue(r, "id")
	if err := s.boards.RequireContentAccess(r.Context(), tenantID, boardID); err != nil {
		writeError(w, err)
		return
	}
	// The exact COUNT(*) over the merged feed doubles the work; the page is
	// what the feed renders. count=exact opts back in for clients that need it.
	skipCount := r.URL.Query().Get("count") != "exact"
	page, err := s.activity.BoardFeed(r.Context(), tenantID, boardID, pageFromRequest(r), skipCount)
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

package http

import (
	"context"
	"net/http"
)

// Parts of events that the worker could not handle (application/eventsteps).

func (s *Server) handleListFailedSteps(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	overview, err := s.eventSteps.Overview(r.Context(), idn.TenantID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) handleRetryFailedSteps(w http.ResponseWriter, r *http.Request) {
	s.changeFailedSteps(w, r, s.eventSteps.Restart)
}

func (s *Server) handleDismissFailedSteps(w http.ResponseWriter, r *http.Request) {
	s.changeFailedSteps(w, r, s.eventSteps.Dismiss)
}

func (s *Server) changeFailedSteps(w http.ResponseWriter, r *http.Request, change func(ctx context.Context, tenantID, step, eventType string) (int64, error)) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in struct {
		Step      string `json:"step"`
		EventType string `json:"event_type"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	n, err := change(r.Context(), idn.TenantID, in.Step, in.EventType)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": n})
}

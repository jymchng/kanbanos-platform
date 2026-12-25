package http

import (
	"encoding/json"
	"net/http"

	"github.com/kanbanos/platform/internal/shared/clock"
)

// handlePreviewSchedule lists the next due times of a scheduled trigger's
// config, saved or not.
func (s *Server) handlePreviewSchedule(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		Config json.RawMessage `json:"config"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	preview, err := s.automations.PreviewSchedule(r.Context(), tenantID, in.Config, clock.Now())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

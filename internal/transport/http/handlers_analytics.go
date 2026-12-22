package http

import (
	"net/http"
	"time"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// handleAnalyticsReport returns tenant-scoped lead/cycle time and cumulative
// flow for an optional from/to range (inclusive, default last 30 days).
func (s *Server) handleAnalyticsReport(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	from, err := parseDateParam(r.URL.Query().Get("from"), false)
	if err != nil {
		writeError(w, err)
		return
	}
	to, err := parseDateParam(r.URL.Query().Get("to"), true)
	if err != nil {
		writeError(w, err)
		return
	}
	report, err := s.analytics.Report(r.Context(), tenantID, from, to)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// parseDateParam accepts a date (YYYY-MM-DD) or an RFC3339 timestamp. A bare
// end date covers the whole day.
func parseDateParam(raw string, end bool) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		return parsed, nil
	}
	parsed, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return time.Time{}, apperrors.Validation("dates must be YYYY-MM-DD or RFC3339")
	}
	if end {
		parsed = parsed.Add(24*time.Hour - time.Nanosecond)
	}
	return parsed, nil
}

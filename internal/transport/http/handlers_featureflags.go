package http

import (
	"net/http"

	appfeatureflag "github.com/kanbanos/platform/internal/application/featureflag"
)

func (s *Server) handleListFeatureFlags(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	flags, err := s.featureFlags.List(r.Context(), tenantID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, flags)
}

func (s *Server) handleGetFeatureFlag(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	key := pathValue(r, "key")
	enabled, err := s.featureFlags.IsEnabled(r.Context(), tenantID, key)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key": key, "enabled": enabled})
}

func (s *Server) handleSetFeatureFlag(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appfeatureflag.Input
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	view, err := s.featureFlags.Set(r.Context(), tenantID, pathValue(r, "key"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleDeleteFeatureFlag(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.featureFlags.Delete(r.Context(), tenantID, pathValue(r, "key")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

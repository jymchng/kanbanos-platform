package http

import (
	"net/http"

	appsearch "github.com/kanbanos/platform/internal/application/search"
)

func (s *Server) handleListSavedSearches(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := s.savedSearches.List(r.Context(), tenantID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleCreateSavedSearch(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appsearch.SavedSearchInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	saved, err := s.savedSearches.Create(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	if s.audit != nil {
		_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "create", "saved_search", saved.ID))
	}
	writeCreated(w, saved)
}

func (s *Server) handleGetSavedSearch(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	saved, err := s.savedSearches.Get(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleUpdateSavedSearch(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appsearch.SavedSearchInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	saved, err := s.savedSearches.Update(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	if s.audit != nil {
		_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "update", "saved_search", saved.ID))
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteSavedSearch(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	searchID := pathValue(r, "id")
	if err := s.savedSearches.Delete(r.Context(), tenantID, searchID); err != nil {
		writeError(w, err)
		return
	}
	if s.audit != nil {
		_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "delete", "saved_search", searchID))
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

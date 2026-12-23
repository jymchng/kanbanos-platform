package http

import (
	"net/http"

	dtask "github.com/kanbanos/platform/internal/domain/task"
)

func (s *Server) handleListComponents(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	items, err := s.tasks.ListComponents(r.Context(), tenantID, r.URL.Query().Get("workspace_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateComponent(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in dtask.Component
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	component, err := s.tasks.CreateComponent(r.Context(), tenantID, in.WorkspaceID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, component)
}

func (s *Server) handleUpdateComponent(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in dtask.Component
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	component, err := s.tasks.UpdateComponent(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, component)
}

func (s *Server) handleDeleteComponent(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.tasks.DeleteComponent(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListReleaseVersions(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	items, err := s.tasks.ListReleaseVersions(r.Context(), tenantID, r.URL.Query().Get("workspace_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateReleaseVersion(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in dtask.Version
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	version, err := s.tasks.CreateReleaseVersion(r.Context(), tenantID, in.WorkspaceID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, version)
}

func (s *Server) handleUpdateReleaseVersion(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in dtask.Version
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	version, err := s.tasks.UpdateReleaseVersion(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, version)
}

func (s *Server) handleDeleteReleaseVersion(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.tasks.DeleteReleaseVersion(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSetClassification(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in dtask.Classification
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	task, err := s.tasks.SetClassification(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

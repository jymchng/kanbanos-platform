package http

import (
	"net/http"

	appcycle "github.com/kanbanos/platform/internal/application/cycle"
)

func (s *Server) handleListCycles(w http.ResponseWriter, r *http.Request) {
	if _, err := tenantIDFrom(r); err != nil {
		writeError(w, err)
		return
	}
	cycles, err := s.cycles.List(r.Context(), pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cycles)
}

func (s *Server) handleCreateCycle(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appcycle.CreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	c, err := s.cycles.Create(r.Context(), pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "create", "cycle", c.ID))
	writeCreated(w, c)
}

func (s *Server) handleUpdateCycle(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appcycle.UpdateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	c, err := s.cycles.Update(r.Context(), pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "update", "cycle", c.ID))
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleDeleteCycle(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	cycleID := pathValue(r, "id")
	if err := s.cycles.Delete(r.Context(), cycleID); err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "delete", "cycle", cycleID))
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

func (s *Server) handleCycleTasks(w http.ResponseWriter, r *http.Request) {
	if _, err := tenantIDFrom(r); err != nil {
		writeError(w, err)
		return
	}
	tasks, err := s.cycles.Tasks(r.Context(), pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tasks)
}

func (s *Server) handleAssignCycleTask(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		TaskID string `json:"task_id"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	cycleID := pathValue(r, "id")
	if err := s.cycles.AssignTask(r.Context(), cycleID, in.TaskID); err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "assign", "cycle", cycleID))
	writeJSON(w, http.StatusOK, map[string]any{"assigned": true})
}

func (s *Server) handleUnassignCycleTask(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	cycleID := pathValue(r, "id")
	if err := s.cycles.UnassignTask(r.Context(), cycleID, pathValue(r, "taskId")); err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "unassign", "cycle", cycleID))
	writeJSON(w, http.StatusOK, map[string]any{"unassigned": true})
}

func (s *Server) handleRollForwardCycle(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		TargetCycleID string `json:"target_cycle_id"`
	}
	if r.ContentLength > 0 {
		if err := decodeJSON(r, &in); err != nil {
			writeError(w, err)
			return
		}
	}
	cycleID := pathValue(r, "id")
	res, err := s.cycles.RollForward(r.Context(), cycleID, in.TargetCycleID)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "roll_forward", "cycle", cycleID))
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCycleBurndown(w http.ResponseWriter, r *http.Request) {
	if _, err := tenantIDFrom(r); err != nil {
		writeError(w, err)
		return
	}
	bd, err := s.cycles.Burndown(r.Context(), pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, bd)
}

func (s *Server) handleBoardVelocity(w http.ResponseWriter, r *http.Request) {
	if _, err := tenantIDFrom(r); err != nil {
		writeError(w, err)
		return
	}
	v, err := s.cycles.Velocity(r.Context(), pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

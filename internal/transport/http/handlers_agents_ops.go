package http

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	appagent "github.com/kanbanos/platform/internal/application/agent"
	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appentity "github.com/kanbanos/platform/internal/application/entity"
	apptag "github.com/kanbanos/platform/internal/application/tag"
	apptask "github.com/kanbanos/platform/internal/application/task"
	dagent "github.com/kanbanos/platform/internal/domain/agent"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// Agents.

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var status *dagent.Status
	if v := r.URL.Query().Get("status"); v != "" {
		sv := dagent.Status(v)
		status = &sv
	}
	page, err := s.agents.ListProfiles(r.Context(), tenantID, status, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleRegisterAgent(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appagent.RegisterInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.agents.RegisterAgent(r.Context(), tenantID, in, func(ctx context.Context, identityID string) (string, error) {
		// Issue a long-lived agent token credential; plaintext returned once.
		cred, err := s.identities.CreateCredential(ctx, tenantID, identityID, didentityTypeAgent, "agent token", nil)
		if err != nil {
			return "", err
		}
		return cred.Secret, nil
	})
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(tenantID, "create", "agent", result.Profile.ID))
	writeCreated(w, result)
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	profile, err := s.agents.GetProfile(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, profile)
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appagent.UpdateProfileInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	profile, err := s.agents.UpdateProfile(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, profile)
}

func (s *Server) handleAgentCapabilities(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	caps, err := s.agents.ListCapabilities(r.Context(), tenantID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, caps)
}

// Agent-facing API (PRD 20.3): identity comes from the token, never arguments.

func (s *Server) handleAgentMe(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	profile, err := s.agents.GetProfile(r.Context(), idn.TenantID, idn.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	memberships, err := s.identities.ListMemberships(r.Context(), idn.TenantID, idn.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"profile": profile, "memberships": memberships})
}

func (s *Server) handleAgentDiscoverTasks(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	q := dagent.DiscoveryQuery{
		WorkspaceID: r.URL.Query().Get("workspace_id"),
		Limit:       50,
	}
	if v := r.URL.Query().Get("include_assigned"); v == "true" {
		q.IncludeAssigned = true
	}
	if v := r.URL.Query().Get("board_id"); v != "" {
		q.BoardID = &v
	}
	page, err := s.agents.DiscoverWork(r.Context(), idn.TenantID, idn.ID, q)
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleAgentFileTask(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in appagent.FileTaskInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	filed, err := s.agents.FileTask(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(idn.TenantID, "create", "task", filed.TaskID))
	writeCreated(w, filed)
}

func (s *Server) handleAgentListFiledTasks(w http.ResponseWriter, r *http.Request) {
	if _, ok := identityFrom(r); !ok {
		writeError(w, errUnauthorized())
		return
	}
	page, err := s.agents.ListFiled(r.Context(), pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleAgentClaimTask(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in struct {
		ExpectedVersion int `json:"expected_version"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	result, err := s.agents.ClaimTask(r.Context(), idn.TenantID, pathValue(r, "id"), idn.ID, in.ExpectedVersion)
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(idn.TenantID, "claim", "task", pathValue(r, "id")))
	writeCreated(w, result)
}

func (s *Server) handleAgentReleaseTask(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in struct {
		ExpectedVersion int `json:"expected_version"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	task, err := s.agents.ReleaseTask(r.Context(), idn.TenantID, pathValue(r, "id"), idn.ID, in.ExpectedVersion)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleAgentCompleteTask(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in apptask.CompleteInput
	_ = decodeJSON(r, &in)
	task, err := s.tasks.CompleteTask(r.Context(), idn.TenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (s *Server) handleAgentAddComment(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in apptask.CommentInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	comment, err := s.tasks.AddComment(r.Context(), idn.TenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, comment)
}

func (s *Server) handleAgentDelegate(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in struct {
		DelegateAgentID string   `json:"delegate_agent_id"`
		Note            string   `json:"note"`
		FromRole        string   `json:"from_role"`
		ToRole          string   `json:"to_role"`
		Summary         string   `json:"summary"`
		Decisions       []string `json:"decisions"`
		ArtifactLinks   []string `json:"artifact_links"`
		OpenQuestions   []string `json:"open_questions"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	delegation, err := s.agents.Delegate(r.Context(), idn.TenantID, appagent.DelegationInput{
		TaskID: pathValue(r, "id"), CoordinatorID: idn.ID, DelegateAgentID: in.DelegateAgentID, Note: in.Note,
		FromRole: in.FromRole, ToRole: in.ToRole, Summary: in.Summary,
		Decisions: in.Decisions, ArtifactLinks: in.ArtifactLinks, OpenQuestions: in.OpenQuestions,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	_ = s.audit.Record(r.Context(), auditEventFor(idn.TenantID, "delegation", "task", pathValue(r, "id")))
	writeCreated(w, delegation)
}

func (s *Server) handleListAgentExecutions(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	f := appagent.ExecutionFilter{
		AgentID: r.URL.Query().Get("agent_id"),
		TaskID:  r.URL.Query().Get("task_id"),
	}
	page, err := s.agents.ListExecutions(r.Context(), tenantID, f, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleAgentExecutionProgress(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appagent.ProgressInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	in.ExecutionID = pathValue(r, "id")
	exec, err := s.agents.AddProgress(r.Context(), tenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, exec)
}

func (s *Server) handleAgentExecutionComplete(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appagent.CompleteExecutionInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	in.ExecutionID = pathValue(r, "id")
	exec, err := s.agents.CompleteExecution(r.Context(), tenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, exec)
}

func (s *Server) handleAgentExecutionFail(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appagent.FailExecutionInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	in.ExecutionID = pathValue(r, "id")
	exec, err := s.agents.FailExecution(r.Context(), tenantID, in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, exec)
}

// Automations.

func (s *Server) handleListAutomations(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := s.automations.List(r.Context(), tenantID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleCreateAutomation(w http.ResponseWriter, r *http.Request) {
	var in appautomation.CreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	def, err := s.automations.Create(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, def)
}

// handleAutomationCatalog lists the triggers and actions rules can use.
func (s *Server) handleAutomationCatalog(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.automations.Catalog())
}

// handleAutomationRoutingSchema publishes the routing JSON schema used by the
// admin raw editor for hints and path-level validation.
func (s *Server) handleAutomationRoutingSchema(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.automations.RoutingSchema())
}

// handleAnalyzeAutomationRouting returns advisory warnings for unsaved rules.
func (s *Server) handleAnalyzeAutomationRouting(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var policy dautomation.ExecutionPolicy
	if err := decodeJSON(r, &policy); err != nil {
		writeError(w, err)
		return
	}
	warnings, err := s.automations.AnalyzeRouting(r.Context(), tenantID, policy)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"warnings": warnings})
}

func (s *Server) handleGetAutomation(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	def, err := s.automations.Get(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, def)
}

func (s *Server) handleUpdateAutomation(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appautomation.CreateInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	def, err := s.automations.Update(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, def)
}

func (s *Server) handleDeleteAutomation(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	expected := 0
	if raw := r.URL.Query().Get("expected_version"); raw != "" {
		if expected, err = strconv.Atoi(raw); err != nil {
			writeError(w, apperrors.Validation("expected_version must be an integer"))
			return
		}
	}
	if err := s.automations.Delete(r.Context(), tenantID, pathValue(r, "id"), expected); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
}

// handleDryRunAutomation previews a stale rule against the current board
// without recording runs or executing actions.
func (s *Server) handleDryRunAutomation(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	preview, err := s.automations.DryRunStale(r.Context(), tenantID, pathValue(r, "id"), time.Now().UTC())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, preview)
}

func (s *Server) handleGetAutomationAlertState(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	state, err := s.automations.GetAlertState(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleListAutomationAlerts(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := s.automations.ListAlertHistory(r.Context(), tenantID, pathValue(r, "id"), pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

// handleExportRoutingAudit downloads the filtered routing audit as CSV or
// JSON (format=csv|json, default csv).
func (s *Server) handleExportRoutingAudit(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "csv"
	}
	if format != "csv" && format != "json" {
		writeError(w, apperrors.Validation("format must be csv or json"))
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
	filter := dautomation.RoutingAuditFilter{ActorID: r.URL.Query().Get("actor")}
	if !from.IsZero() {
		filter.From = &from
	}
	if !to.IsZero() {
		filter.To = &to
	}
	automationID := pathValue(r, "id")
	entries, err := s.automations.ExportRoutingAudit(r.Context(), tenantID, automationID, filter, 0)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="`+appautomation.RoutingExportFilename(automationID, format)+`"`)
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(appautomation.RoutingAuditCSV(entries))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(entries)
}

// handleListRoutingAudit returns the routing/fallback change log for one
// automation, newest first, filtered by actor and date range.
func (s *Server) handleListRoutingAudit(w http.ResponseWriter, r *http.Request) {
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
	filter := dautomation.RoutingAuditFilter{ActorID: r.URL.Query().Get("actor")}
	if !from.IsZero() {
		filter.From = &from
	}
	if !to.IsZero() {
		filter.To = &to
	}
	page, err := s.automations.ListRoutingAudit(r.Context(), tenantID, pathValue(r, "id"), filter, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleMuteAutomationAlerts(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		Until   *time.Time `json:"until"`
		Minutes *int       `json:"minutes"`
		Reason  string     `json:"reason"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	until := in.Until
	if in.Minutes != nil {
		if *in.Minutes <= 0 {
			writeError(w, apperrors.Validation("minutes must be positive"))
			return
		}
		at := time.Now().UTC().Add(time.Duration(*in.Minutes) * time.Minute)
		until = &at
	}
	if until == nil {
		writeError(w, apperrors.Validation("until or minutes is required"))
		return
	}
	state, err := s.automations.MuteAlert(r.Context(), tenantID, pathValue(r, "id"), until, in.Reason)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleUnmuteAutomationAlerts(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	state, err := s.automations.UnmuteAlert(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (s *Server) handleTestAutomationAlert(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	entry, err := s.automations.SendTestAlert(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

// handleSimulateAutomationRouting previews routing for a hypothetical task.
func (s *Server) handleSimulateAutomationRouting(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var task dautomation.AlertTaskContext
	if err := decodeJSON(r, &task); err != nil {
		writeError(w, err)
		return
	}
	simulation, err := s.automations.SimulateRouting(r.Context(), tenantID, pathValue(r, "id"), task)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, simulation)
}

func (s *Server) handleListAutomationRuns(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	filter, err := automationRunFilterFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := s.automations.ListRuns(r.Context(), tenantID, pathValue(r, "id"), filter, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

// handleGetAutomationRun returns one run (used by the diff view to load the
// origin run of a retry/replay).
func (s *Server) handleGetAutomationRun(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	run, err := s.automations.GetRun(r.Context(), tenantID, pathValue(r, "id"), pathValue(r, "runId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// handleRetryAutomationRun re-executes only the failed actions of a run.
func (s *Server) handleRetryAutomationRun(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	run, err := s.automations.RetryRun(r.Context(), tenantID, pathValue(r, "id"), pathValue(r, "runId"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// handleReplayAutomationRun re-executes every action. It defaults to a dry run;
// ?dry_run=false is the explicit confirmation that performs the actions.
func (s *Server) handleReplayAutomationRun(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	dryRun := r.URL.Query().Get("dry_run") != "false"
	run, err := s.automations.ReplayRun(r.Context(), tenantID, pathValue(r, "id"), pathValue(r, "runId"), dryRun)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// automationRunFilterFrom parses the run-history filters: status, trigger,
// task_id, dry_run and the started_at from/to bounds.
func automationRunFilterFrom(r *http.Request) (dautomation.RunFilter, error) {
	q := r.URL.Query()
	filter := dautomation.RunFilter{
		Status:  q.Get("status"),
		Trigger: q.Get("trigger"),
		TaskID:  q.Get("task_id"),
	}
	if v := q.Get("dry_run"); v != "" {
		dry := v == "true" || v == "1"
		filter.DryRun = &dry
	}
	if filter.TaskID != "" && !id.IsValid(filter.TaskID) {
		return filter, apperrors.Validation("task_id must be a UUID")
	}
	for name, target := range map[string]**time.Time{"from": &filter.From, "to": &filter.To} {
		if v := q.Get(name); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				return filter, apperrors.Validation("%s must be RFC3339", name)
			}
			*target = &t
		}
	}
	return filter, nil
}

// Notifications.

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	filter := inboxFilterFrom(r)
	page, err := s.notifications.List(r.Context(), idn.TenantID, idn.ID, filter, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleMarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	if err := s.notifications.MarkRead(r.Context(), idn.TenantID, idn.ID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"read": true})
}

func (s *Server) handleListNotificationRules(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	rules, err := s.notifications.ListRules(r.Context(), idn.TenantID, idn.ID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

func (s *Server) handleUpsertNotificationRule(w http.ResponseWriter, r *http.Request) {
	idn, ok := identityFrom(r)
	if !ok {
		writeError(w, errUnauthorized())
		return
	}
	var in appnotificationUpsert
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	rule, err := s.notifications.UpsertRule(r.Context(), idn.TenantID, notificationRuleInput(in))
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, rule)
}

// Audit / activity / policies.

func (s *Server) handleListActivity(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	f := appAuditFilter{
		ActorID:      r.URL.Query().Get("actor_id"),
		ResourceType: r.URL.Query().Get("resource_type"),
		ResourceID:   r.URL.Query().Get("resource_id"),
		Action:       r.URL.Query().Get("action"),
	}
	page, err := s.audit.List(r.Context(), tenantID, f, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleListRoles(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	roles, err := s.rolesList(r.Context(), tenantID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, roles)
}

func (s *Server) handleListPolicyRules(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	rules, _, err := s.policies.ListRules(r.Context(), tenantID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rules)
}

// Search.

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	q := r.URL.Query().Get("q")
	if q == "" {
		writeError(w, apperrorsValidation("q parameter is required"))
		return
	}
	result, err := s.search.Everything(r.Context(), tenantID, r.URL.Query().Get("workspace_id"), q, 10)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// Tags.

func (s *Server) handleListTagCategories(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	cats, err := s.tags.ListCategories(r.Context(), tenantID)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cats)
}

func (s *Server) handleCreateTagCategory(w http.ResponseWriter, r *http.Request) {
	var in apptag.CreateCategoryInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	cat, err := s.tags.CreateCategory(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, cat)
}

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if q := r.URL.Query().Get("q"); q != "" {
		page, err := s.tags.Search(r.Context(), tenantID, q, pageFromRequest(r))
		if err != nil {
			writeError(w, err)
			return
		}
		writePage(w, page)
		return
	}
	page, err := s.tags.ListTags(r.Context(), tenantID, r.URL.Query().Get("category"), pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleUpsertTag(w http.ResponseWriter, r *http.Request) {
	var in apptag.UpsertTagInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	tag, err := s.tags.UpsertTag(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, tag)
}

func (s *Server) handleTagTarget(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		TagKey     string `json:"tag_key"`
		TargetType string `json:"target_type"`
		TargetID   string `json:"target_id"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	if err := s.tags.TagTarget(r.Context(), tenantID, in.TagKey, in.TargetType, in.TargetID); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tagged": true})
}

func (s *Server) handleUntagTarget(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in struct {
		TagKey     string `json:"tag_key"`
		TargetType string `json:"target_type"`
		TargetID   string `json:"target_id"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	if err := s.tags.UntagTarget(r.Context(), tenantID, in.TagKey, in.TargetType, in.TargetID); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"untagged": true})
}

func (s *Server) handleTagsForTarget(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	tags, err := s.tags.TagsForTarget(r.Context(), tenantID, r.URL.Query().Get("target_type"), r.URL.Query().Get("target_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tags)
}

// Entities.

func (s *Server) handleListEntityTypes(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	page, err := s.entities.ListTypes(r.Context(), tenantID, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleUpsertEntityType(w http.ResponseWriter, r *http.Request) {
	var in appentity.EntityTypeInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	t, err := s.entities.UpsertType(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, t)
}

func (s *Server) handleListEntities(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	q := r.URL.Query()
	f := appentity.Filter{
		WorkspaceID: q.Get("workspace_id"),
		TypeKey:     q.Get("type"),
		Search:      q.Get("q"),
		Status:      q.Get("status"),
	}
	if v := q.Get("node_id"); v != "" {
		f.NodeID = &v
	}
	page, err := s.entities.List(r.Context(), tenantID, f, pageFromRequest(r))
	if err != nil {
		writeError(w, err)
		return
	}
	writePage(w, page)
}

func (s *Server) handleCreateEntity(w http.ResponseWriter, r *http.Request) {
	var in appentity.EntityInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	e, err := s.entities.CreateEntity(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, e)
}

func (s *Server) handleGetEntity(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	e, err := s.entities.Get(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) handleUpdateEntity(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	var in appentity.EntityInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	e, err := s.entities.Update(r.Context(), tenantID, pathValue(r, "id"), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) handleArchiveEntity(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	if err := s.entities.Archive(r.Context(), tenantID, pathValue(r, "id")); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"archived": true})
}

func (s *Server) handleListEntityRelationships(w http.ResponseWriter, r *http.Request) {
	tenantID, err := tenantIDFrom(r)
	if err != nil {
		writeError(w, err)
		return
	}
	rels, err := s.entities.ListRelationships(r.Context(), tenantID, pathValue(r, "id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rels)
}

func (s *Server) handleCreateEntityRelationship(w http.ResponseWriter, r *http.Request) {
	var in appentity.RelationshipInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, err)
		return
	}
	rel, err := s.entities.CreateRelationship(r.Context(), in)
	if err != nil {
		writeError(w, err)
		return
	}
	writeCreated(w, rel)
}

var _ = id.NewID
var _ dnotification.Channel

// Package automation implements the declarative automation engine (PRD 22):
// trigger matching, condition evaluation, action execution, rate limiting,
// and loop protection. No arbitrary code is ever evaluated (anti-pattern 34.8).
package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	appid "github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// Repository abstracts automation persistence.
type Repository interface {
	CreateDefinition(ctx context.Context, a *dautomation.Definition) error
	GetDefinition(ctx context.Context, tenantID, automationID string) (*dautomation.Definition, error)
	GetDefinitionByKey(ctx context.Context, tenantID, key string) (*dautomation.Definition, error)
	ListDefinitions(ctx context.Context, tenantID string, page pagination.PageRequest) ([]dautomation.Definition, int64, error)
	UpdateDefinition(ctx context.Context, a *dautomation.Definition) error
	// UpdateDefinitionWithRoutingAudit saves the definition and the routing
	// audit entry in one transaction.
	UpdateDefinitionWithRoutingAudit(ctx context.Context, a *dautomation.Definition, entry *dautomation.RoutingAudit) error
	// UpdateDefinitionIfUnchanged saves like the two methods above (entry may
	// be nil), or returns a concurrency conflict when the stored rule is no
	// longer at the expected version.
	UpdateDefinitionIfUnchanged(ctx context.Context, a *dautomation.Definition, expectedVersion int, entry *dautomation.RoutingAudit) error
	ListRoutingAudit(ctx context.Context, tenantID, automationID string, filter dautomation.RoutingAuditFilter, page pagination.PageRequest) ([]dautomation.RoutingAudit, int64, error)
	DeleteDefinition(ctx context.Context, tenantID, automationID string) error
	// DeleteDefinitionIfUnchanged deletes the rule, or returns a concurrency
	// conflict when it is no longer at the expected version.
	DeleteDefinitionIfUnchanged(ctx context.Context, tenantID, automationID string, expectedVersion int) error
	ListEnabled(ctx context.Context, tenantID string) ([]dautomation.Definition, error)
	ListEnabledByTrigger(ctx context.Context, trigger string) ([]dautomation.Definition, error)

	CreateRun(ctx context.Context, r *dautomation.Run) error
	FinishRun(ctx context.Context, r *dautomation.Run) error
	// FailAbandonedRuns ends the retries and replays of a run that are still
	// running although they started before the given time.
	FailAbandonedRuns(ctx context.Context, tenantID, originRunID string, startedBefore time.Time) error
	GetRun(ctx context.Context, tenantID, runID string, scope dpolicy.ReadScope) (*dautomation.Run, error)
	CountRunsSince(ctx context.Context, automationID string, since time.Time) (int, error)
	ListRuns(ctx context.Context, tenantID, automationID string, filter dautomation.RunFilter, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dautomation.Run, int64, error)
	// ListStaleTasks returns up to limit cards that have been in their state
	// since cutoff, match the config and have no run of the rule for it yet:
	// oldest first, continuing behind the card after if there is one.
	ListStaleTasks(ctx context.Context, def *dautomation.Definition, cutoff time.Time, config dautomation.StaleTriggerConfig, after *dautomation.StaleTask, limit int) ([]dautomation.StaleTask, error)
	// PreviewStaleTasks returns all such cards and then those with a run.
	PreviewStaleTasks(ctx context.Context, def *dautomation.Definition, cutoff time.Time, config dautomation.StaleTriggerConfig) ([]dautomation.StaleTask, error)
	// ListDueTasks returns the open cards due in [from, until) that the rule
	// has not run for, in a fixed order.
	ListDueTasks(ctx context.Context, def *dautomation.Definition, eventType string, from, until time.Time) ([]dautomation.DueTask, error)

	// Columns that a wip_limit_exceeded rule has seen over their limit.
	MarkWIPOver(ctx context.Context, tenantID, automationID string, column dautomation.WIPColumn) (bool, error)
	ClearWIPOver(ctx context.Context, tenantID, automationID, boardID string, except []string) error
	ListWIPOver(ctx context.Context, tenantID, automationID string) ([]dautomation.WIPColumn, error)
	ReplaceWIPOver(ctx context.Context, tenantID, automationID string, over []dautomation.WIPColumn, save func(ctx context.Context) error) error

	// InTx runs fn in one transaction that the repository joins through ctx.
	InTx(ctx context.Context, fn func(ctx context.Context) error) error

	// Failure alerting state (one row per automation, transitioned atomically
	// so several workers cannot notify twice).
	RecordAlertFailure(ctx context.Context, tenantID, automationID, runID string, now time.Time) (*dautomation.AlertState, error)
	ClaimAlertNotification(ctx context.Context, automationID string, notBefore, now time.Time) (bool, error)
	ResolveAlert(ctx context.Context, automationID string, now time.Time) (bool, error)
	GetAlertState(ctx context.Context, tenantID, automationID string) (*dautomation.AlertState, error)
	SetAlertMute(ctx context.Context, tenantID, automationID string, until *time.Time, reason string, now time.Time) (*dautomation.AlertState, error)
	AddAlertHistory(ctx context.Context, entry *dautomation.AlertHistory) error
	ListAlertHistory(ctx context.Context, tenantID, automationID string, page pagination.PageRequest) ([]dautomation.AlertHistory, int64, error)
	IncrementPendingAlert(ctx context.Context, automationID string) (int, error)
	// ClaimDigest takes the pending alerts of a due digest and calls send with
	// their number, in one transaction: if send fails, they stay pending and the
	// digest stays due. It reports whether a digest was sent.
	ClaimDigest(ctx context.Context, automationID string, windowStart, now time.Time, send func(ctx context.Context, count int) error) (bool, error)
	ClaimEscalation(ctx context.Context, automationID string, now time.Time) (bool, error)
	// ForEachPendingDigestState calls fn for the alert states with batched
	// notices only, so the digest flusher does not walk every automation. No
	// database connection is held while fn runs.
	ForEachPendingDigestState(ctx context.Context, fn func(dautomation.AlertState) error) error
	// TaskAlertContext loads the attributes alert routing matches on.
	TaskAlertContext(ctx context.Context, tenantID, taskID string) (*dautomation.AlertTaskContext, error)
}

// ActionExecutor executes one declarative action, or returns why it could not.
// NewExecutor builds the implementation.
type ActionExecutor interface {
	Execute(ctx context.Context, def *dautomation.Definition, action dautomation.Action, evt devent.Event) error
}

// AlertDispatcher queues automation failure/recovery notices in the caller's
// transaction. The notification service implements it for in-app, email and
// webhook channels: its DeliverDueAlerts sends them, also again after a
// failure, and holds them back while the rule is in quiet hours or muted.
type AlertDispatcher interface {
	DispatchAutomationAlert(ctx context.Context, alert dautomation.Alert) error
}

// Service implements automation use cases.
type Service struct {
	repo     Repository
	enforcer apppolicy.Reader
	executor ActionExecutor
	alerts   AlertDispatcher
	loads    BoardLoads
}

func NewService(repo Repository, enforcer apppolicy.Reader, executor ActionExecutor) *Service {
	return &Service{repo: repo, enforcer: enforcer, executor: executor}
}

// WithAlerts enables failure/recovery alerting. Without it runs still keep
// their alert state but no channel is dispatched.
func (s *Service) WithAlerts(dispatcher AlertDispatcher) *Service {
	s.alerts = dispatcher
	return s
}

// requireConfigure authorizes automation administration. Actions run as the
// platform, so whoever defines them acts with more than their own rights.
func (s *Service) requireConfigure(ctx context.Context, tenantID string) error {
	return apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "automation", tenantID)
}

// CreateInput is the validated input for automation creation.
type CreateInput struct {
	WorkspaceID *string                      `json:"workspace_id"`
	Key         string                       `json:"key"`
	Name        string                       `json:"name"`
	Description string                       `json:"description"`
	Enabled     bool                         `json:"enabled"`
	Trigger     dautomation.TriggerSpec      `json:"trigger"`
	Conditions  []dautomation.Condition      `json:"conditions"`
	Actions     []dautomation.Action         `json:"actions"`
	Policy      *dautomation.ExecutionPolicy `json:"execution_policy"`
	// ExpectedVersion is the version the caller last read. An update with it
	// fails when the rule changed since; without it the last write wins.
	// Creation ignores it.
	ExpectedVersion int `json:"expected_version"`
}

// Create validates and persists an automation definition (PRD 22.1).
func (s *Service) Create(ctx context.Context, in CreateInput) (*dautomation.Definition, error) {
	idn, ok := appctx.IdentityFrom(ctx)
	if !ok {
		return nil, apperrors.Unauthorized("authentication required")
	}
	if err := s.requireConfigure(ctx, idn.TenantID); err != nil {
		return nil, err
	}
	if err := validate.StableKey("key", in.Key); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if err := checkRunnable(&dautomation.Definition{Trigger: in.Trigger, Conditions: in.Conditions, Actions: in.Actions}, nil); err != nil {
		return nil, err
	}
	if err := validateConditions(in.Conditions, 0); err != nil {
		return nil, err
	}
	if err := validateAlertPolicy(in.Policy); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	a := &dautomation.Definition{
		ID:          appid.NewID(),
		TenantID:    idn.TenantID,
		WorkspaceID: in.WorkspaceID,
		Key:         in.Key,
		Name:        in.Name,
		Description: in.Description,
		Enabled:     in.Enabled,
		Trigger:     in.Trigger,
		Conditions:  in.Conditions,
		Actions:     in.Actions,
		Policy:      orPolicy(in.Policy),
		Version:     1,
		CreatedBy:   idn.ID,
		UpdatedBy:   idn.ID,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.checkActions(ctx, a); err != nil {
		return nil, err
	}
	if err := s.saveRule(ctx, a, nil, func(ctx context.Context) error { return s.repo.CreateDefinition(ctx, a) }); err != nil {
		return nil, err
	}
	return a, nil
}

// checkRunnable refuses a rule that cannot run. Problems that the stored rule
// already has are tolerated while the rule is saved as disabled.
func checkRunnable(rule, stored *dautomation.Definition) error {
	known := []string{}
	if stored != nil && !rule.Enabled {
		known = stored.Problems()
	}
	for _, problem := range rule.Problems() {
		if !slices.Contains(known, problem) {
			return apperrors.Validation("%s", problem)
		}
	}
	return nil
}

func orPolicy(p *dautomation.ExecutionPolicy) dautomation.ExecutionPolicy {
	if p == nil {
		return dautomation.ExecutionPolicy{StopOnActionError: false}
	}
	return *p
}

// validateConditions checks the condition tree, enforcing a maximum nesting
// depth (PRD 29.4 unbounded recursive structures).
func validateConditions(conds []dautomation.Condition, depth int) error {
	if depth > 5 {
		return apperrors.ConfigurationInvalid("conditions exceed maximum nesting depth of 5")
	}
	for _, c := range conds {
		switch c.Type {
		case "and", "or", "not":
			if len(c.Children) == 0 {
				return apperrors.Validation("group condition %q requires children", c.Type)
			}
			if err := validateConditions(c.Children, depth+1); err != nil {
				return err
			}
		case "field", "tag_present", "assignee_is", "state_in":
			if c.Type == "field" && c.Field == "" {
				return apperrors.Validation("field condition requires a field name")
			}
		default:
			return apperrors.Validation("unknown condition type %q", c.Type)
		}
	}
	return nil
}

// HandleEvent evaluates all enabled automations of the tenant against a
// domain event (PRD 22). Loop protection: events caused by an automation carry
// the rule and the chain depth (devent.AutomationCause). A rule does not react
// to its own events, and no rule runs once a chain is MaxChainDepth deep.
func (s *Service) HandleEvent(ctx context.Context, evt devent.Event) error {
	defs, err := s.repo.ListEnabled(ctx, evt.TenantID)
	if err != nil {
		return err
	}
	for i := range defs {
		def := &defs[i]
		if def.Trigger.Type != dautomation.TriggerWIPLimitExceeded && !triggerMatches(string(def.Trigger.Type), evt.Type) {
			continue
		}
		if err := devent.Part(ctx, def.ID, func(ctx context.Context) error { return s.handleFor(ctx, def, evt) }); err != nil {
			return err
		}
	}
	return nil
}

// handleFor handles an event for one rule.
func (s *Service) handleFor(ctx context.Context, def *dautomation.Definition, evt devent.Event) (err error) {
	events := []devent.Event{evt}
	if def.Trigger.Type == dautomation.TriggerWIPLimitExceeded {
		if events, err = s.exceeded(ctx, def, evt); err != nil {
			return err
		}
	}
	for _, evt := range events {
		if err := s.react(ctx, def, evt); err != nil {
			return err
		}
	}
	return nil
}

// react runs the rule for an event that matches its trigger, unless its rate
// limit, conditions or loop protection prevent it.
func (s *Service) react(ctx context.Context, def *dautomation.Definition, evt devent.Event) error {
	// Rate limit (PRD 22.5).
	if def.Policy.MaxRunsPerHour > 0 {
		n, err := s.repo.CountRunsSince(ctx, def.ID, time.Now().Add(-time.Hour))
		if err != nil || n >= def.Policy.MaxRunsPerHour {
			return err
		}
	}
	payload := map[string]any{}
	_ = json.Unmarshal(evt.Payload, &payload)
	if !conditionsMatch(def.Conditions, payload, evt) {
		return nil
	}
	if evt.AutomationCause().Rule == def.Key && onlyTagsChanged(evt) {
		// A rule for edited cards that tags the card ends here. That is no loop
		// to alert anybody about: it would be one for each card it tags.
		return nil
	}
	if reason := loopReason(def.Key, evt.AutomationCause()); reason != "" {
		return s.recordStopped(ctx, def, evt, reason)
	}
	_, err := s.executeActions(ctx, def, evt, evt.Type, false)
	return err
}

// MaxChainDepth is how many rule runs may follow from one event that no
// automation caused. It bounds rules that keep triggering each other.
const MaxChainDepth = 5

// loopReason explains why rule must not react to an event with this cause, or
// returns "" when it may.
func loopReason(rule string, cause devent.AutomationCause) string {
	switch {
	case cause.Rule == rule:
		return fmt.Sprintf("loop protection: automation %q was triggered by its own action (chain started by %q)", rule, cause.Root)
	case cause.Depth >= MaxChainDepth:
		return fmt.Sprintf("loop protection: automation %q was triggered by %q after %d chained runs (limit %d, chain started by %q)",
			rule, cause.Rule, cause.Depth, MaxChainDepth, cause.Root)
	}
	return ""
}

func onlyTagsChanged(evt devent.Event) bool {
	var payload struct {
		ChangedFields []string `json:"changed_fields"`
	}
	_ = json.Unmarshal(evt.Payload, &payload)
	return evt.Type == devent.TypeTaskUpdated && slices.Equal(payload.ChangedFields, []string{"tags"})
}

// recordStopped keeps a failed run without action results, so administrators
// see the stopped loop in the rule's run history and through its alerts.
func (s *Service) recordStopped(ctx context.Context, def *dautomation.Definition, evt devent.Event, reason string) error {
	slog.Warn("automation loop stopped", "tenant_id", evt.TenantID, "automation", def.Key,
		"aggregate_id", evt.AggregateID, "reason", reason)
	run := newRun(def, evt, evt.Type)
	if err := s.repo.CreateRun(ctx, run); err != nil {
		return err
	}
	now := time.Now().UTC()
	run.Status, run.Error, run.FinishedAt = "failed", reason, &now
	if err := s.repo.FinishRun(ctx, run); err != nil {
		return err
	}
	s.noteOutcome(ctx, def, run)
	return nil
}

func newRun(def *dautomation.Definition, evt devent.Event, triggerEvent string) *dautomation.Run {
	run := &dautomation.Run{
		ID:           appid.NewID(),
		TenantID:     evt.TenantID,
		AutomationID: def.ID, AutomationKey: def.Key, SavedBy: def.UpdatedBy,
		TriggerEvent: triggerEvent,
		TriggerType:  string(def.Trigger.Type),
		Status:       "running",
		Kind:         "run",
		ActorID:      evt.ActorID,
		StartedAt:    time.Now().UTC(),
	}
	if evt.AggregateType == "task" {
		run.TaskID = evt.AggregateID
	}
	return run
}

// plannedAction pairs an action with its position in the definition, so a
// retry can re-run exactly the failed positions and the audit keeps them.
type plannedAction struct {
	action dautomation.Action
	index  int
}

// executeActions records a run and executes (or, for a dry run, only lists)
// the definition's actions. Action failures are recorded on the run and do
// not abort the remaining actions unless the policy says so.
func (s *Service) executeActions(
	ctx context.Context,
	def *dautomation.Definition,
	evt devent.Event,
	triggerEvent string,
	dryRun bool,
) ([]dautomation.ActionType, error) {
	plans := make([]plannedAction, len(def.Actions))
	for i, action := range def.Actions {
		plans[i] = plannedAction{action: action, index: i}
	}
	run, err := s.executePlan(ctx, def, evt, triggerEvent, dryRun, "run", "", plans)
	if run == nil {
		return nil, err
	}
	executed := make([]dautomation.ActionType, len(run.ActionResults))
	for i, result := range run.ActionResults {
		executed[i] = result.ActionType
	}
	return executed, err
}

// executePlan runs a selected set of actions as one audited run. originRunID
// links a retry/replay to its source and also seeds the idempotency key the
// executor uses for comments/tags, so re-running never duplicates them.
func (s *Service) executePlan(
	ctx context.Context,
	def *dautomation.Definition,
	evt devent.Event,
	triggerEvent string,
	dryRun bool,
	kind string,
	originRunID string,
	plans []plannedAction,
) (*dautomation.Run, error) {
	run := newRun(def, evt, triggerEvent)
	run.DryRun, run.Kind, run.OriginRunID = dryRun, kind, originRunID
	origin := originRunID
	if origin == "" {
		origin = run.ID
	}
	// Without a caller nothing may start: a recorded run counts as done.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	createCtx, cancelCreate := recordContext(ctx)
	defer cancelCreate()
	if originRunID != "" {
		if err := s.repo.FailAbandonedRuns(createCtx, run.TenantID, originRunID, run.StartedAt.Add(-abandonedAfter)); err != nil {
			return nil, err
		}
	}
	if err := s.repo.CreateRun(createCtx, run); err != nil {
		return nil, err
	}
	// Whatever the actions publish carries this run's place in the chain.
	actionCtx, cancelActions := context.WithTimeout(ctx, maxRunTime)
	defer cancelActions()
	actionCtx = devent.WithAutomationCause(actionCtx, evt.AutomationCause().Next(def.Key))
	failed := ""
	for _, plan := range plans {
		actionEvt := evt
		actionEvt.Payload = automationPayload(evt.Payload, run.ID, origin, plan.index)
		result := dautomation.ActionResult{
			Index: plan.index, ActionType: plan.action.Type, StartedAt: time.Now().UTC(),
		}
		if dryRun {
			result.Status = "skipped"
			finished := time.Now().UTC()
			result.FinishedAt = &finished
			run.ActionResults = append(run.ActionResults, result)
			continue
		}
		err := s.executor.Execute(actionCtx, def, plan.action, actionEvt)
		finished := time.Now().UTC()
		result.FinishedAt = &finished
		if err != nil {
			result.Status = "failed"
			result.Error = apperrors.PublicMessage(err)
			failed = result.Error
			if apperrors.CodeOf(err) == apperrors.CodeInternal {
				slog.Error("automation action failed", "tenant_id", def.TenantID, "automation", def.Key, "run_id", run.ID, "error", err)
			}
			run.ActionResults = append(run.ActionResults, result)
			if def.Policy.StopOnActionError {
				break
			}
			continue
		}
		result.Status = "completed"
		run.ActionResults = append(run.ActionResults, result)
		run.ActionsRun++
	}
	now := time.Now().UTC()
	switch {
	case dryRun:
		run.Status = "dry_run"
	case failed != "":
		run.Status = "failed"
		run.Error = failed
	default:
		run.Status = "completed"
	}
	run.FinishedAt = &now
	finishCtx, cancelFinish := recordContext(ctx)
	defer cancelFinish()
	if err := s.repo.FinishRun(finishCtx, run); err != nil {
		return run, err
	}
	// A caller that left or a worker that stopped says nothing about the rule:
	// such a run neither raises nor resolves its alert.
	if ctx.Err() == nil {
		s.noteOutcome(ctx, def, run)
	}
	return run, nil
}

// noteOutcome maintains the alert state after a real run and queues at most
// one failure notice per cooldown window, plus one recovery notice. Quiet hours
// change nothing here: they hold back the sending.
func (s *Service) noteOutcome(ctx context.Context, def *dautomation.Definition, run *dautomation.Run) {
	if run.DryRun {
		return
	}
	var err error
	switch run.Status {
	case "failed":
		err = s.noteFailure(ctx, def, run, clock.Now())
	case "completed":
		err = s.noteRecovery(ctx, def, run, clock.Now())
	}
	if err != nil {
		slog.Warn("automation alert not queued", "tenant_id", def.TenantID, "automation_id", def.ID, "run_id", run.ID, "error", err)
	}
}

func (s *Service) noteFailure(ctx context.Context, def *dautomation.Definition, run *dautomation.Run, now time.Time) error {
	state, err := s.repo.RecordAlertFailure(ctx, def.TenantID, def.ID, run.ID, now)
	if err != nil {
		return err
	}
	channels := def.Policy.AlertChannels
	if len(channels) == 0 || state.ConsecutiveFailures < max(def.Policy.AlertAfterFailures, 1) {
		return nil
	}
	muted := state.Muted(now)
	escalated := s.maybeEscalate(ctx, def, run, state, now, muted)

	if def.Policy.AlertDigest != "" {
		if _, err := s.repo.IncrementPendingAlert(ctx, def.ID); err != nil {
			return errors.Join(escalated, err)
		}
		// FlushDigests sends the digest after quiet hours, with all alerts that
		// arrived until then, and tries again when it cannot be queued here.
		if quietNow(def.Policy, now) && !muted || !dautomation.DigestDue(state.LastDigestAt, now, def.Policy.AlertDigest) {
			return escalated
		}
		_, err := s.queueDigest(ctx, def, run, now, muted)
		return errors.Join(escalated, err)
	}

	// The claim and the queued notice are stored together, so a notice that
	// cannot be queued does not use up the cooldown.
	err = s.repo.InTx(ctx, func(ctx context.Context) error {
		claimed, err := s.repo.ClaimAlertNotification(ctx, def.ID, now.Add(-alertCooldown(def.Policy)), now)
		if err != nil || !claimed {
			return err
		}
		return s.queueAlert(ctx, def, run, "failed", channels, muted, 0, state.ConsecutiveFailures)
	})
	return errors.Join(escalated, err)
}

func (s *Service) noteRecovery(ctx context.Context, def *dautomation.Definition, run *dautomation.Run, now time.Time) error {
	return s.repo.InTx(ctx, func(ctx context.Context) error {
		if def.Policy.AlertDigest != "" && len(def.Policy.AlertChannels) > 0 {
			if err := s.queueHeldDigest(ctx, def, now); err != nil {
				return err
			}
		}
		resolved, err := s.repo.ResolveAlert(ctx, def.ID, now)
		if err != nil || !resolved || len(def.Policy.AlertChannels) == 0 {
			return err
		}
		muted := false
		if state, err := s.repo.GetAlertState(ctx, def.TenantID, def.ID); err == nil && state != nil {
			muted = state.Muted(now)
		}
		return s.queueAlert(ctx, def, run, "resolved", def.Policy.AlertChannels, muted, 0, 0)
	})
}

// queueHeldDigest queues a digest that is due but not sent yet, because of
// quiet hours or an earlier failure: resolving the alert drops the notices that
// are still pending.
func (s *Service) queueHeldDigest(ctx context.Context, def *dautomation.Definition, now time.Time) error {
	state, err := s.repo.GetAlertState(ctx, def.TenantID, def.ID)
	if apperrors.Is(err, apperrors.CodeNotFound) {
		return nil // the rule has never failed
	}
	if err != nil {
		return err
	}
	if state.PendingAlerts == 0 || state.Muted(now) || !dautomation.DigestDue(state.LastDigestAt, now, def.Policy.AlertDigest) {
		return nil
	}
	_, err = s.queueDigest(ctx, def, s.lastRun(ctx, def, state), now, false)
	return err
}

func (s *Service) queueDigest(ctx context.Context, def *dautomation.Definition, run *dautomation.Run, now time.Time, suppressed bool) (bool, error) {
	return s.repo.ClaimDigest(ctx, def.ID, dautomation.DigestWindowStart(now, def.Policy.AlertDigest), now,
		func(ctx context.Context, count int) error {
			return s.queueAlert(ctx, def, run, "digest", def.Policy.AlertChannels, suppressed, count, 0)
		})
}

// lastRun loads the last failed run, which a digest links to.
func (s *Service) lastRun(ctx context.Context, def *dautomation.Definition, state *dautomation.AlertState) *dautomation.Run {
	if state.LastRunID != "" {
		if run, err := s.repo.GetRun(ctx, def.TenantID, state.LastRunID, dpolicy.ReadScope{All: true}); err == nil && run != nil {
			return run
		}
	}
	return &dautomation.Run{ID: state.LastRunID}
}

// queueAlert records the notice in the history, even when a mute suppresses
// it, and otherwise queues it. The caller's transaction keeps both or neither.
func (s *Service) queueAlert(
	ctx context.Context,
	def *dautomation.Definition,
	run *dautomation.Run,
	kind string,
	channels []string,
	suppressed bool,
	count int,
	failures int,
) error {
	recipients := s.recipientsFor(ctx, def, run)
	if kind == "escalated" {
		recipients = append(recipients[:len(recipients):len(recipients)], def.Policy.AlertEscalationRecipients...)
	}
	recipients = uniqueStrings(recipients)
	alert := alertFor(def, run, kind, channels, failures, recipients)
	alert.Count = count
	switch kind {
	case "digest":
		alert.Title = fmt.Sprintf("%d alert(s) for %s", count, def.Key)
		alert.Body = fmt.Sprintf("%d automation alert(s) were batched for this digest window.", count)
	case "escalated":
		alert.Title = fmt.Sprintf("Automation %s still failing", def.Key)
		alert.Body = fmt.Sprintf("Run %s is still unresolved after repeated failures.", run.ID)
	}
	if err := s.recordAlertHistory(ctx, def, run, kind, channels, suppressed, recipients); err != nil {
		return err
	}
	if suppressed || s.alerts == nil {
		return nil
	}
	return s.alerts.DispatchAutomationAlert(ctx, alert)
}

// maybeEscalate queues one escalation per open alert period, adding configured
// recipients and the webhook channel. It does not consume the once-per-state
// claim while muted, so escalation happens after unmuting.
func (s *Service) maybeEscalate(
	ctx context.Context,
	def *dautomation.Definition,
	run *dautomation.Run,
	state *dautomation.AlertState,
	now time.Time,
	muted bool,
) error {
	after := def.Policy.AlertEscalationAfter
	if after <= 0 || state.ConsecutiveFailures < after || muted || s.alerts == nil {
		return nil
	}
	channels := append([]string{}, def.Policy.AlertChannels...)
	if def.Policy.AlertEscalationWebhook {
		channels = uniqueStrings(append(channels, "webhook"))
	}
	return s.repo.InTx(ctx, func(ctx context.Context) error {
		claimed, err := s.repo.ClaimEscalation(ctx, def.ID, now)
		if err != nil || !claimed {
			return err
		}
		return s.queueAlert(ctx, def, run, "escalated", channels, false, 0, state.ConsecutiveFailures)
	})
}

// FlushDigests queues due hourly/daily digests for alerting automations. It is
// called by the worker even when no new run happened, so a digest is not held
// until the next failure. A digest that cannot be queued stays due for the next
// call and does not stop the others; the error names its automation.
func (s *Service) FlushDigests(ctx context.Context, now time.Time) (int, error) {
	sent := 0
	var failed []error
	err := s.repo.ForEachPendingDigestState(ctx, func(state dautomation.AlertState) error {
		def, err := s.repo.GetDefinition(ctx, state.TenantID, state.AutomationID)
		if err != nil {
			// A definition can disappear between the state query and this
			// load. Keep flushing the other states instead of failing the tick.
			slog.Warn("digest flush: load automation failed",
				"tenant_id", state.TenantID, "automation_id", state.AutomationID, "error", err)
			return nil
		}
		if def == nil || !def.Enabled || len(def.Policy.AlertChannels) == 0 {
			return nil
		}
		digest := def.Policy.AlertDigest
		if digest == "" || quietNow(def.Policy, now) || state.Muted(now) {
			return nil
		}
		if !dautomation.DigestDue(state.LastDigestAt, now, digest) {
			return nil
		}
		claimed, err := s.queueDigest(ctx, def, s.lastRun(ctx, def, &state), now, false)
		if err != nil {
			err = fmt.Errorf("automation %q (%s): %w", def.Key, def.ID, err)
			if ctx.Err() != nil || apperrors.Is(err, apperrors.CodeUnavailable) {
				return err // the others would fail too, after waiting as long
			}
			failed = append(failed, err)
			return nil
		}
		if claimed {
			sent++
		}
		return nil
	})
	return sent, errors.Join(append(failed, err)...)
}

func quietNow(policy dautomation.ExecutionPolicy, now time.Time) bool {
	return policy.QuietHours != nil && policy.QuietHours.Contains(now)
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, value := range values {
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// recordAlertHistory audits every would-be alert, including suppressed ones,
// so muting hides the send but not the reason it would have fired.
func (s *Service) recordAlertHistory(
	ctx context.Context,
	def *dautomation.Definition,
	run *dautomation.Run,
	kind string,
	channels []string,
	suppressed bool,
	recipients []string,
) error {
	detail := fmt.Sprintf("automation %s %s for run %s", def.Key, kind, run.ID)
	if suppressed {
		detail += " (suppressed by mute)"
	}
	return s.repo.AddAlertHistory(ctx, &dautomation.AlertHistory{
		ID:           appid.NewID(),
		TenantID:     def.TenantID,
		AutomationID: def.ID,
		RunID:        run.ID,
		Kind:         kind,
		Channels:     channels,
		Recipients:   recipients,
		Suppressed:   suppressed,
		Detail:       detail,
		CreatedAt:    time.Now().UTC(),
	})
}

// recipientsFor resolves the ordered routing rules against the task behind a
// run, falling back to the configured recipients and then the rule creator.
func (s *Service) recipientsFor(ctx context.Context, def *dautomation.Definition, run *dautomation.Run) []string {
	task := dautomation.AlertTaskContext{}
	if run.TaskID != "" {
		if loaded, err := s.repo.TaskAlertContext(ctx, def.TenantID, run.TaskID); err == nil && loaded != nil {
			task = *loaded
		}
	}
	recipients := dautomation.ResolveAlertRecipients(def.Policy, task)
	if len(recipients) == 0 && def.CreatedBy != "" {
		return []string{def.CreatedBy}
	}
	return recipients
}

func alertCooldown(policy dautomation.ExecutionPolicy) time.Duration {
	if d, err := time.ParseDuration(policy.AlertCooldown); err == nil && d >= 0 {
		return d
	}
	return 30 * time.Minute
}

func alertFor(
	def *dautomation.Definition,
	run *dautomation.Run,
	kind string,
	channels []string,
	failures int,
	recipients []string,
) dautomation.Alert {
	link := automationLink(def, run.ID)
	title := fmt.Sprintf("Automation %s failed", def.Key)
	body := fmt.Sprintf("Run %s failed after %d consecutive failure(s).", run.ID, failures)
	if kind == "resolved" {
		title = fmt.Sprintf("Automation %s recovered", def.Key)
		body = fmt.Sprintf("Run %s succeeded; the failure alert is resolved.", run.ID)
	}
	return dautomation.Alert{
		TenantID: def.TenantID, AutomationID: def.ID, AutomationKey: def.Key,
		RunID: run.ID, TaskID: run.TaskID, Kind: kind, Title: title, Body: body,
		Link: link, RuleLink: automationLink(def, ""), Channels: channels, Recipients: recipients, ConsecutiveFailures: failures,
	}
}

func automationLink(def *dautomation.Definition, runID string) string {
	base := "/automations"
	if def.WorkspaceID != nil && *def.WorkspaceID != "" {
		base = fmt.Sprintf("/workspaces/%s/automations", *def.WorkspaceID)
	}
	if runID == "" {
		return base
	}
	return fmt.Sprintf("%s?run=%s", base, runID)
}

// GetAlertState returns the current open/resolved and mute state.
func (s *Service) GetAlertState(ctx context.Context, tenantID, automationID string) (*dautomation.AlertState, error) {
	return s.repo.GetAlertState(ctx, tenantID, automationID)
}

// MuteAlert snoozes alert sends until the given time (nil clears the mute).
// State keeps updating while muted.
func (s *Service) MuteAlert(
	ctx context.Context,
	tenantID, automationID string,
	until *time.Time,
	reason string,
) (*dautomation.AlertState, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	if until != nil && !until.After(time.Now()) {
		return nil, apperrors.Validation("mute expiry must be in the future")
	}
	return s.repo.SetAlertMute(ctx, tenantID, automationID, until, reason, time.Now().UTC())
}

func (s *Service) UnmuteAlert(ctx context.Context, tenantID, automationID string) (*dautomation.AlertState, error) {
	return s.MuteAlert(ctx, tenantID, automationID, nil, "")
}

// ListAlertHistory returns the tenant-scoped alert audit page.
func (s *Service) ListAlertHistory(
	ctx context.Context,
	tenantID, automationID string,
	page pagination.PageRequest,
) (pagination.Page[dautomation.AlertHistory], error) {
	items, total, err := s.repo.ListAlertHistory(ctx, tenantID, automationID, page.Normalize())
	if err != nil {
		return pagination.Page[dautomation.AlertHistory]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// SendTestAlert queues a clearly labelled test notice on the configured
// channels and records it in history (suppressed when snoozed).
func (s *Service) SendTestAlert(ctx context.Context, tenantID, automationID string) (*dautomation.AlertHistory, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	def, err := s.repo.GetDefinition(ctx, tenantID, automationID)
	if err != nil {
		return nil, err
	}
	channels := def.Policy.AlertChannels
	if len(channels) == 0 {
		return nil, apperrors.Validation("automation has no alert channels configured")
	}
	now := time.Now().UTC()
	muted := false
	if state, err := s.repo.GetAlertState(ctx, tenantID, automationID); err == nil && state != nil {
		muted = state.Muted(now)
	}
	recipients := dautomation.ResolveAlertRecipients(def.Policy, dautomation.AlertTaskContext{})
	if len(recipients) == 0 && def.CreatedBy != "" {
		recipients = []string{def.CreatedBy}
	}
	entry := &dautomation.AlertHistory{
		ID: appid.NewID(), TenantID: tenantID, AutomationID: automationID,
		Kind: "test", Channels: channels, Recipients: recipients,
		Suppressed: muted, Detail: "labelled test alert", CreatedAt: now,
	}
	if err := s.repo.InTx(ctx, func(ctx context.Context) error {
		if err := s.repo.AddAlertHistory(ctx, entry); err != nil || muted || s.alerts == nil {
			return err
		}
		return s.alerts.DispatchAutomationAlert(ctx, dautomation.Alert{
			TenantID: tenantID, AutomationID: automationID, AutomationKey: def.Key,
			Kind: "test", Title: fmt.Sprintf("Test alert for %s", def.Key),
			Body: "This is a labelled test alert; no card or run was changed.",
			Link: automationLink(def, ""), Channels: channels, Recipients: recipients,
		})
	}); err != nil {
		return nil, err
	}
	return entry, nil
}

func validateAlertPolicy(policy *dautomation.ExecutionPolicy) error {
	if policy == nil {
		return nil
	}
	for _, channel := range policy.AlertChannels {
		switch channel {
		case "in_app", "email", "webhook":
		default:
			return apperrors.Validation("alert channel must be in_app, email or webhook, got %q", channel)
		}
	}
	if policy.AlertAfterFailures < 0 {
		return apperrors.Validation("alert_after_failures must not be negative")
	}
	if policy.AlertCooldown != "" {
		d, err := time.ParseDuration(policy.AlertCooldown)
		if err != nil || d < 0 {
			return apperrors.Validation("alert_cooldown must be a non-negative duration")
		}
	}
	for _, recipient := range policy.AlertRecipients {
		if !appid.IsValid(recipient) {
			return apperrors.Validation("alert recipient %q is not a UUID", recipient)
		}
	}
	if !dautomation.ValidDigest(policy.AlertDigest) {
		return apperrors.Validation("alert_digest must be empty, hourly or daily")
	}
	if policy.AlertEscalationAfter < 0 {
		return apperrors.Validation("alert_escalation_after must not be negative")
	}
	for _, recipient := range policy.AlertEscalationRecipients {
		if !appid.IsValid(recipient) {
			return apperrors.Validation("escalation recipient %q is not a UUID", recipient)
		}
	}
	if policy.QuietHours != nil {
		if err := policy.QuietHours.Validate(); err != nil {
			return apperrors.Validation("quiet_hours: %v", err)
		}
	}
	if len(policy.AlertRouting) > dautomation.MaxAlertRoutingRules {
		return apperrors.Validation("alert_routing accepts at most %d rules", dautomation.MaxAlertRoutingRules)
	}
	lastEnabled := -1
	for i, route := range policy.AlertRouting {
		if route.IsEnabled() {
			lastEnabled = i
		}
		for _, recipient := range route.Recipients {
			if !appid.IsValid(recipient) {
				return apperrors.Validation("routing rule %d recipient %q is not a UUID", i, recipient)
			}
		}
		for _, assignee := range route.AssigneeIDs {
			if !appid.IsValid(assignee) {
				return apperrors.Validation("routing rule %d assignee %q is not a UUID", i, assignee)
			}
		}
		if route.BoardID != "" && !appid.IsValid(route.BoardID) {
			return apperrors.Validation("routing rule %d board_id %q is not a UUID", i, route.BoardID)
		}
	}
	for i, route := range policy.AlertRouting {
		if !route.IsEnabled() {
			continue
		}
		if len(route.Recipients) == 0 {
			return apperrors.Validation("routing rule %d has no recipients", i)
		}
		if !route.HasCriteria() && i != lastEnabled {
			return apperrors.Validation("the catch-all routing rule must be the last enabled rule")
		}
	}
	for _, recipient := range policy.AlertFallbackRecipients {
		if !appid.IsValid(recipient) {
			return apperrors.Validation("fallback recipient %q is not a UUID", recipient)
		}
	}
	return nil
}

// automationPayload adds the run/action identity the executor needs for
// idempotent side effects. The origin stays stable across retries/replays.
func automationPayload(payload json.RawMessage, runID, origin string, index int) json.RawMessage {
	m := map[string]any{}
	_ = json.Unmarshal(payload, &m)
	m["_automation_run"] = runID
	m["_automation_origin"] = origin
	m["_automation_action"] = index
	m["_automation_key"] = fmt.Sprintf("%s:%d", origin, index)
	raw, _ := json.Marshal(m)
	return raw
}

func resumeEvent(run *dautomation.Run) devent.Event {
	actor := run.ActorID
	if actor == "" {
		actor = "system"
	}
	return devent.Event{
		ID:            appid.NewID(),
		TenantID:      run.TenantID,
		Type:          run.TriggerEvent,
		AggregateType: "task",
		AggregateID:   run.TaskID,
		ActorType:     "system",
		ActorID:       actor,
		Payload:       mustJSON(map[string]any{"task_id": run.TaskID}),
		OccurredAt:    time.Now().UTC(),
	}
}

// RetryRun re-executes only the actions that failed in a finished run. The new
// run is linked to the first run and inherits its idempotency keys.
func (s *Service) RetryRun(ctx context.Context, tenantID, automationID, runID string) (*dautomation.Run, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	original, err := s.readableRun(ctx, tenantID, runID)
	if err != nil {
		return nil, err
	}
	if original.AutomationID != automationID {
		return nil, apperrors.Validation("run %q does not belong to automation %q", runID, automationID)
	}
	if original.DryRun {
		return nil, apperrors.Validation("a dry run has no executed actions to retry")
	}
	def, err := s.repo.GetDefinition(ctx, tenantID, automationID)
	if err != nil {
		return nil, err
	}
	plans, err := failedActions(def, original)
	if err != nil {
		return nil, err
	}
	first, err := s.firstRunID(ctx, original)
	if err != nil {
		return nil, err
	}
	return s.executePlan(ctx, def, resumeEvent(original), original.TriggerEvent, false, "retry", first, plans)
}

// ReplayRun re-executes every action of a finished run. dryRun previews the
// replay (recording a labelled dry run) before the caller confirms it.
func (s *Service) ReplayRun(ctx context.Context, tenantID, automationID, runID string, dryRun bool) (*dautomation.Run, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	original, err := s.readableRun(ctx, tenantID, runID)
	if err != nil {
		return nil, err
	}
	if original.AutomationID != automationID {
		return nil, apperrors.Validation("run %q does not belong to automation %q", runID, automationID)
	}
	def, err := s.repo.GetDefinition(ctx, tenantID, automationID)
	if err != nil {
		return nil, err
	}
	plans := make([]plannedAction, len(def.Actions))
	for i, action := range def.Actions {
		plans[i] = plannedAction{action: action, index: i}
	}
	first, err := s.firstRunID(ctx, original)
	if err != nil {
		return nil, err
	}
	return s.executePlan(ctx, def, resumeEvent(original), original.TriggerEvent, dryRun, "replay", first, plans)
}

// maxStaleRunsPerScan bounds how many cards one rule acts on per scan, so a
// rule that suddenly matches a large backlog works through it gradually. It
// also bounds a dry run, which records every card it lists.
const maxStaleRunsPerScan = 100

// StaleMatch is one card that a stale rule would act on or has acted on.
type StaleMatch struct {
	TaskID       string                   `json:"task_id"`
	Title        string                   `json:"title"`
	StateKey     string                   `json:"state_key"`
	EnteredAt    time.Time                `json:"entered_at"`
	StaleFor     string                   `json:"stale_for"`
	AlreadyFired bool                     `json:"already_fired"`
	Actions      []dautomation.ActionType `json:"actions"`
}

// StalePreview is the dry-run result for one rule: no action is executed, and
// each listed match is recorded as a dry run.
type StalePreview struct {
	AutomationID string `json:"automation_id"`
	// Total counts the cards that match, Pending those of them that the rule has
	// not run for yet.
	Total   int `json:"total"`
	Pending int `json:"pending"`
	// Matches lists the pending cards first, each group oldest first.
	Matches []StaleMatch `json:"matches"`
	// Truncated says that more cards match than are listed.
	Truncated bool `json:"truncated"`
}

// ScanStale fires every enabled task_stale rule once per card/state entry.
// The run key includes the state entry time, so a card that re-enters a state
// starts a new aging period, while repeated scans of the same period skip. A
// rule that fails does not stop the others, nor does a card whose run cannot be
// recorded; the error names them. It returns how many cards were acted on.
func (s *Service) ScanStale(ctx context.Context, now time.Time) (int, error) {
	defs, err := s.repo.ListEnabledByTrigger(ctx, string(dautomation.TriggerTaskStale))
	if err != nil {
		return 0, err
	}
	fired := 0
	var errs []error
	for i := range defs {
		n, err := s.scanStaleRule(ctx, &defs[i], now)
		fired += n
		if err != nil {
			errs = append(errs, fmt.Errorf("automation %q (%s): %w", defs[i].Key, defs[i].ID, err))
			if ctx.Err() != nil {
				break
			}
		}
	}
	return fired, errors.Join(errs...)
}

// DryRunStale reports what a stale rule would do right now without executing
// actions. It counts every card, but lists and records maxStaleRunsPerScan.
func (s *Service) DryRunStale(ctx context.Context, tenantID, automationID string, now time.Time) (*StalePreview, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	def, err := s.repo.GetDefinition(ctx, tenantID, automationID)
	if err != nil {
		return nil, err
	}
	if def.Trigger.Type != dautomation.TriggerTaskStale {
		return nil, apperrors.Validation("automation %q is not a task_stale rule", def.Key)
	}
	config, threshold, err := def.Trigger.StaleConfig()
	if err != nil {
		return nil, apperrors.ConfigurationInvalid("%v", err)
	}
	tasks, err := s.repo.PreviewStaleTasks(ctx, def, now.Add(-threshold), config)
	if err != nil {
		return nil, err
	}
	preview := &StalePreview{AutomationID: def.ID, Matches: []StaleMatch{}}
	for _, task := range tasks {
		evt, payload := staleEvent(task, threshold, now)
		if !conditionsMatch(def.Conditions, payload, evt) {
			continue
		}
		preview.Total++
		if !task.AlreadyFired {
			preview.Pending++
		}
		if len(preview.Matches) >= maxStaleRunsPerScan {
			preview.Truncated = true
			continue
		}
		actions, err := s.executeActions(ctx, def, evt, task.TriggerEvent, true)
		if err != nil {
			return nil, err
		}
		preview.Matches = append(preview.Matches, StaleMatch{
			TaskID: task.ID, Title: task.Title, StateKey: task.StateKey,
			EnteredAt: task.EnteredAt, StaleFor: threshold.String(),
			AlreadyFired: task.AlreadyFired, Actions: actions,
		})
	}
	return preview, nil
}

// scanStaleRule runs one rule for at most maxStaleRunsPerScan cards, oldest
// first, and returns for how many it did. That many cards are asked for at
// first. If conditions skip some, ten times as many follow each time, so that
// skipped cards do not hold back the ones behind them.
func (s *Service) scanStaleRule(ctx context.Context, def *dautomation.Definition, now time.Time) (int, error) {
	config, threshold, err := def.Trigger.StaleConfig()
	if err != nil {
		return 0, apperrors.ConfigurationInvalid("%v", err)
	}
	fired := 0
	var failed []error // cards whose run could not be recorded
	var after *dautomation.StaleTask
	for limit := maxStaleRunsPerScan; ; limit *= 10 {
		tasks, err := s.repo.ListStaleTasks(ctx, def, now.Add(-threshold), config, after, limit)
		if err != nil {
			return fired, errors.Join(append(failed, err)...)
		}
		for _, task := range tasks {
			evt, payload := staleEvent(task, threshold, now)
			if !conditionsMatch(def.Conditions, payload, evt) {
				continue
			}
			// Counted again before each run, because other workers run the same rule.
			if limit := def.Policy.MaxRunsPerHour; limit > 0 {
				n, err := s.repo.CountRunsSince(ctx, def.ID, now.Add(-time.Hour))
				if err != nil {
					return fired, errors.Join(append(failed, err)...)
				}
				if n >= limit {
					return fired, errors.Join(failed...)
				}
			}
			_, err := s.executeActions(ctx, def, evt, task.TriggerEvent, false)
			switch {
			case err == nil:
				fired++
			case apperrors.Is(err, apperrors.CodeConflict):
				continue // another worker recorded this run first
			case ctx.Err() != nil:
				return fired, errors.Join(append(failed, err)...)
			default:
				failed = append(failed, fmt.Errorf("card %s: %w", task.ID, err))
			}
			if fired+len(failed) == maxStaleRunsPerScan {
				return fired, errors.Join(failed...) // the next scan continues
			}
		}
		if len(tasks) < limit {
			return fired, errors.Join(failed...)
		}
		after = &tasks[len(tasks)-1]
	}
}

// staleEvent describes the stale card to conditions and actions.
func staleEvent(task dautomation.StaleTask, threshold time.Duration, now time.Time) (devent.Event, map[string]any) {
	payload := stalePayload(task, threshold)
	return devent.Event{
		ID:            appid.NewID(),
		TenantID:      task.TenantID,
		Type:          "task.stale",
		AggregateType: "task",
		AggregateID:   task.ID,
		ActorType:     "system",
		ActorID:       staleActor(task),
		Payload:       mustJSON(payload),
		OccurredAt:    now,
	}, payload
}

// staleActor makes notifications about a stale card address an assignee.
func staleActor(task dautomation.StaleTask) string {
	if len(task.AssigneeIDs) > 0 {
		return task.AssigneeIDs[0]
	}
	return "system"
}

func stalePayload(task dautomation.StaleTask, threshold time.Duration) map[string]any {
	assignees := make([]any, len(task.AssigneeIDs))
	for i, id := range task.AssigneeIDs {
		assignees[i] = id
	}
	tags := make([]any, len(task.Tags))
	for i, tag := range task.Tags {
		tags[i] = tag
	}
	return map[string]any{
		"task_id":      task.ID,
		"board_id":     task.BoardID,
		"state_key":    task.StateKey,
		"title":        task.Title,
		"type_key":     task.TypeKey,
		"priority":     task.Priority,
		"assignee_ids": assignees,
		"tags":         tags,
		"entered_at":   task.EnteredAt,
		"stale_hours":  threshold.Hours(),
	}
}

// triggerMatches maps automation triggers onto domain event types (PRD 22.2).
func triggerMatches(trigger, eventType string) bool {
	switch trigger {
	case "task_assigned":
		return eventType == devent.TypeTaskAssigned
	case "workflow_transition":
		return eventType == devent.TypeTaskTransitioned
	case "entity_created":
		return eventType == devent.TypeTaskCreated
	case "entity_updated":
		return eventType == devent.TypeTaskUpdated
	case "entity_archived":
		return eventType == devent.TypeTaskArchived
	case "agent_execution_started":
		return eventType == devent.TypeAgentExecStarted
	case "agent_execution_completed":
		return eventType == devent.TypeAgentExecCompleted
	case "agent_execution_failed":
		return eventType == devent.TypeAgentExecFailed
	default:
		return false
	}
}

// conditionsMatch evaluates the declarative condition tree against the
// event payload (PRD 22.3).
func conditionsMatch(conds []dautomation.Condition, payload map[string]any, evt devent.Event) bool {
	if len(conds) == 0 {
		return true
	}
	for _, c := range conds {
		if !evalCondition(c, payload, evt) {
			return false
		}
	}
	return true
}

func evalCondition(c dautomation.Condition, payload map[string]any, evt devent.Event) bool {
	switch c.Type {
	case "and":
		for _, ch := range c.Children {
			if !evalCondition(ch, payload, evt) {
				return false
			}
		}
		return true
	case "or":
		for _, ch := range c.Children {
			if evalCondition(ch, payload, evt) {
				return true
			}
		}
		return false
	case "not":
		for _, ch := range c.Children {
			if evalCondition(ch, payload, evt) {
				return false
			}
		}
		return true
	case "field":
		got := lookupPath(payload, c.Field)
		return compareValues(got, c.Op, c.Value)
	case "tag_present":
		var tag string
		_ = json.Unmarshal(c.Value, &tag)
		tags, _ := payload["tags"].([]any)
		for _, t := range tags {
			if s, ok := t.(string); ok && s == tag {
				return true
			}
		}
		return false
	case "assignee_is":
		var who string
		_ = json.Unmarshal(c.Value, &who)
		ids, _ := payload["assignee_ids"].([]any)
		for _, t := range ids {
			if s, ok := t.(string); ok && s == who {
				return true
			}
		}
		return false
	case "state_in":
		var states []string
		_ = json.Unmarshal(c.Value, &states)
		state, _ := payload["state_key"].(string)
		for _, s := range states {
			if s == state {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// lookupPath resolves dot-paths into nested payload maps.
func lookupPath(payload map[string]any, path string) any {
	cur := any(payload)
	for _, part := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[part]
	}
	return cur
}

func compareValues(got any, op dautomation.ConditionOp, wantRaw json.RawMessage) bool {
	var want any
	_ = json.Unmarshal(wantRaw, &want)
	switch op {
	case dautomation.OpEquals:
		return fmtEq(got, want)
	case dautomation.OpNotEquals:
		return !fmtEq(got, want)
	case dautomation.OpEmpty:
		return got == nil || got == ""
	case dautomation.OpNotEmpty:
		return !(got == nil || got == "")
	default:
		// greater_than / less_than / contains / in for numeric and string.
		gf, gok := got.(float64)
		wf, wok := want.(float64)
		if gok && wok {
			switch op {
			case dautomation.OpGreaterThan:
				return gf > wf
			case dautomation.OpLessThan:
				return gf < wf
			}
		}
		gs, _ := got.(string)
		ws, _ := want.(string)
		switch op {
		case dautomation.OpContains:
			return strings.Contains(gs, ws)
		case dautomation.OpIn:
			var list []string
			_ = json.Unmarshal(wantRaw, &list)
			for _, v := range list {
				if v == gs {
					return true
				}
			}
			return false
		}
		return false
	}
}

func fmtEq(got, want any) bool {
	gs, gok := got.(string)
	ws, wok := want.(string)
	if gok && wok {
		return gs == ws
	}
	gb, gbok := got.(bool)
	wb, wbok := want.(bool)
	if gbok && wbok {
		return gb == wb
	}
	gf, gfok := got.(float64)
	wf, wfok := want.(float64)
	if gfok && wfok {
		return gf == wf
	}
	gj, _ := json.Marshal(got)
	wj, _ := json.Marshal(want)
	return string(gj) == string(wj)
}

// Administrative listing.

func (s *Service) Get(ctx context.Context, tenantID, automationID string) (*dautomation.Definition, error) {
	def, err := s.repo.GetDefinition(ctx, tenantID, automationID)
	if err != nil {
		return nil, err
	}
	return def, s.findUnmet(ctx, def)
}

func (s *Service) List(ctx context.Context, tenantID string, page pagination.PageRequest) (pagination.Page[dautomation.Definition], error) {
	items, total, err := s.repo.ListDefinitions(ctx, tenantID, page.Normalize())
	if err != nil {
		return pagination.Page[dautomation.Definition]{}, err
	}
	for i := range items {
		if err := s.findUnmet(ctx, &items[i]); err != nil {
			return pagination.Page[dautomation.Definition]{}, err
		}
	}
	return pagination.NewPage(items, total, page), nil
}

func (s *Service) Update(ctx context.Context, tenantID, automationID string, in CreateInput) (*dautomation.Definition, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	a, err := s.repo.GetDefinition(ctx, tenantID, automationID)
	if err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if err := checkRunnable(&dautomation.Definition{Enabled: in.Enabled, Trigger: in.Trigger, Conditions: in.Conditions, Actions: in.Actions}, a); err != nil {
		return nil, err
	}
	// Like checkRunnable: a rule stored with bad conditions can still be disabled.
	if err := validateConditions(in.Conditions, 0); err != nil && (in.Enabled || validateConditions(a.Conditions, 0) == nil) {
		return nil, err
	}
	stored := *a
	a.Name = in.Name
	a.Description = in.Description
	a.Enabled = in.Enabled
	a.Trigger = in.Trigger
	a.Conditions = in.Conditions
	a.Actions = in.Actions
	if err := s.checkActions(ctx, a); err != nil {
		return nil, err
	}
	before := dautomation.RoutingSnapshotOf(a.Policy)
	if in.Policy != nil {
		if err := validateAlertPolicy(in.Policy); err != nil {
			return nil, err
		}
		a.Policy = *in.Policy
	}
	after := dautomation.RoutingSnapshotOf(a.Policy)
	a.UpdatedAt = time.Now().UTC()
	a.UpdatedBy = appctx.ActorID(ctx)
	var entry *dautomation.RoutingAudit
	if !before.Equal(after) {
		entry = &dautomation.RoutingAudit{
			ID: appid.NewID(), TenantID: tenantID, AutomationID: automationID,
			ActorID: appctx.ActorID(ctx), ActorType: string(appctx.ActorTypeFrom(ctx)),
			Before: before, After: after, ChangedAt: a.UpdatedAt,
		}
	}
	err = s.saveRule(ctx, a, &stored, func(ctx context.Context) error {
		switch {
		case in.ExpectedVersion != 0:
			return s.repo.UpdateDefinitionIfUnchanged(ctx, a, in.ExpectedVersion, entry)
		case entry != nil:
			return s.repo.UpdateDefinitionWithRoutingAudit(ctx, a, entry)
		}
		return s.repo.UpdateDefinition(ctx, a)
	})
	if err != nil {
		return nil, err
	}
	return a, nil
}

// ListRoutingAudit returns the routing change log for one automation, newest
// first, optionally filtered by actor and date range.
func (s *Service) ListRoutingAudit(ctx context.Context, tenantID, automationID string, filter dautomation.RoutingAuditFilter, page pagination.PageRequest) (pagination.Page[dautomation.RoutingAudit], error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return pagination.Page[dautomation.RoutingAudit]{}, err
	}
	items, total, err := s.repo.ListRoutingAudit(ctx, tenantID, automationID, filter, page.Normalize())
	if err != nil {
		return pagination.Page[dautomation.RoutingAudit]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// Delete removes the rule and its history. With an expectedVersion other than
// 0, a rule that changed since the caller read it is kept.
func (s *Service) Delete(ctx context.Context, tenantID, automationID string, expectedVersion int) error {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return err
	}
	if expectedVersion != 0 {
		return s.repo.DeleteDefinitionIfUnchanged(ctx, tenantID, automationID, expectedVersion)
	}
	return s.repo.DeleteDefinition(ctx, tenantID, automationID)
}

func (s *Service) ListRuns(ctx context.Context, tenantID, automationID string, filter dautomation.RunFilter, page pagination.PageRequest) (pagination.Page[dautomation.Run], error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return pagination.Page[dautomation.Run]{}, err
	}
	items, total, err := s.repo.ListRuns(ctx, tenantID, automationID, filter, scope, page.Normalize())
	if err != nil {
		return pagination.Page[dautomation.Run]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// Catalog returns the triggers and actions that rules can use.
func (s *Service) Catalog() dautomation.Catalog {
	return dautomation.SupportedTypes()
}

// RoutingSchema returns the published JSON schema for routing rules.
func (s *Service) RoutingSchema() map[string]any {
	return RoutingRuleSchema()
}

// AnalyzeRouting returns non-blocking warnings for an ordered rule list.
// It is authorized like the other automation administration endpoints.
func (s *Service) AnalyzeRouting(ctx context.Context, tenantID string, policy dautomation.ExecutionPolicy) ([]dautomation.RoutingWarning, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	return dautomation.AnalyzeAlertRouting(policy), nil
}

// readableRun does not find a run about a card that the caller may not read.
func (s *Service) readableRun(ctx context.Context, tenantID, runID string) (*dautomation.Run, error) {
	scope, err := s.enforcer.ReadScope(ctx, tenantID)
	if err != nil {
		return nil, err
	}
	return s.repo.GetRun(ctx, tenantID, runID, scope)
}

// GetRun returns one run, scoped to its tenant and automation.
func (s *Service) GetRun(ctx context.Context, tenantID, automationID, runID string) (*dautomation.Run, error) {
	run, err := s.readableRun(ctx, tenantID, runID)
	if err != nil {
		return nil, err
	}
	if run.AutomationID != automationID {
		return nil, apperrors.NotFound("automation run %q not found", runID)
	}
	return run, nil
}

// SimulateRouting explains how a hypothetical task would be routed by the same
// resolver real alerts use, including each rule's outcome and the fallback
// chain.
func (s *Service) SimulateRouting(
	ctx context.Context,
	tenantID, automationID string,
	task dautomation.AlertTaskContext,
) (*dautomation.RoutingSimulation, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	def, err := s.repo.GetDefinition(ctx, tenantID, automationID)
	if err != nil {
		return nil, err
	}
	matchedIndex, _ := dautomation.MatchAlertRoute(def.Policy, task)
	recipients := dautomation.ResolveAlertRecipients(def.Policy, task)
	chain := []dautomation.RoutingCandidate{}

	for i, route := range def.Policy.AlertRouting {
		reason := "no match"
		switch {
		case !route.IsEnabled():
			reason = "disabled"
		case len(route.Recipients) == 0:
			reason = "no recipients"
		case i == matchedIndex:
			reason = "first match"
		case route.Matches(task):
			reason = "matches but an earlier rule won"
		}
		chain = append(chain, dautomation.RoutingCandidate{
			Source: fmt.Sprintf("rule %d", i+1), Recipients: route.Recipients,
			Used: i == matchedIndex, Reason: reason,
		})
	}
	appendFallback := func(source string, values []string) {
		if len(values) == 0 {
			return
		}
		used := matchedIndex < 0 && len(recipients) > 0 && equalStrings(recipients, values)
		reason := "not reached: a rule matched"
		if matchedIndex < 0 {
			reason = "no rule matched"
			if !used {
				reason = "shadowed by a higher fallback"
			}
		}
		chain = append(chain, dautomation.RoutingCandidate{Source: source, Recipients: values, Used: used, Reason: reason})
	}
	appendFallback("fallback recipients", def.Policy.AlertFallbackRecipients)
	appendFallback("legacy alert recipients", def.Policy.AlertRecipients)
	if len(recipients) == 0 && def.CreatedBy != "" {
		recipients = []string{def.CreatedBy}
		chain = append(chain, dautomation.RoutingCandidate{
			Source: "rule creator", Recipients: recipients, Used: true, Reason: "no routing or fallback recipients",
		})
	}
	return &dautomation.RoutingSimulation{
		Task: task, MatchedRule: matchedIndex, Recipients: recipients,
		Channels: def.Policy.AlertChannels, FallbackChain: chain,
	}, nil
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}

// ExportRoutingAudit walks the filtered audit in pages so an export is not
// limited to one API page. max bounds the work (default 10000).
func (s *Service) ExportRoutingAudit(ctx context.Context, tenantID, automationID string, filter dautomation.RoutingAuditFilter, max int) ([]dautomation.RoutingAudit, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	if max <= 0 || max > 10000 {
		max = 10000
	}
	const batch = 200
	out := []dautomation.RoutingAudit{}
	for offset := 0; offset < max; offset += batch {
		items, total, err := s.repo.ListRoutingAudit(ctx, tenantID, automationID, filter,
			pagination.PageRequest{Limit: batch, Offset: offset})
		if err != nil {
			return nil, err
		}
		out = append(out, items...)
		if len(out) >= int(total) || len(items) < batch {
			break
		}
	}
	if len(out) > max {
		out = out[:max]
	}
	return out, nil
}

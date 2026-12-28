// Package automation implements the declarative automation engine (PRD 22).
// Automations are auditable, permission-aware, rate-limited, and protected
// against infinite loops. Arbitrary code execution is not supported
// (anti-pattern 34.8).
package automation

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kanbanos/platform/internal/shared/id"
)

// TriggerType enumerates the event/schedule triggers of PRD 22.2. Not all of
// them are implemented: SupportedTypes lists those that fire.
type TriggerType string

const (
	TriggerEntityCreated      TriggerType = "entity_created"
	TriggerEntityUpdated      TriggerType = "entity_updated"
	TriggerEntityArchived     TriggerType = "entity_archived"
	TriggerTaskAssigned       TriggerType = "task_assigned"
	TriggerWorkflowTransition TriggerType = "workflow_transition"
	TriggerDueDateApproaching TriggerType = "due_date_approaching"
	TriggerDueDateExceeded    TriggerType = "due_date_exceeded"
	TriggerWIPLimitExceeded   TriggerType = "wip_limit_exceeded"
	TriggerAgentExecStarted   TriggerType = "agent_execution_started"
	TriggerAgentExecCompleted TriggerType = "agent_execution_completed"
	TriggerAgentExecFailed    TriggerType = "agent_execution_failed"
	TriggerScheduled          TriggerType = "scheduled"
	TriggerWebhookReceived    TriggerType = "webhook_received"
	TriggerTaskStale          TriggerType = "task_stale"
)

// TriggerSpec selects when an automation fires.
type TriggerSpec struct {
	Type   TriggerType     `json:"type"`
	Config json.RawMessage `json:"config,omitempty"`
}

// ConditionOp enumerates field comparison operators.
type ConditionOp string

const (
	OpEquals      ConditionOp = "equals"
	OpNotEquals   ConditionOp = "not_equals"
	OpGreaterThan ConditionOp = "greater_than"
	OpLessThan    ConditionOp = "less_than"
	OpContains    ConditionOp = "contains"
	OpEmpty       ConditionOp = "empty"
	OpNotEmpty    ConditionOp = "not_empty"
	OpIn          ConditionOp = "in"
)

// Condition is a declarative condition; groups support nested AND/OR (PRD 22.3).
type Condition struct {
	Type     string          `json:"type"` // "field" | "tag_present" | "assignee_is" | "state_in" | "and" | "or" | "not"
	Field    string          `json:"field,omitempty"`
	Op       ConditionOp     `json:"op,omitempty"`
	Value    json.RawMessage `json:"value,omitempty"`
	Children []Condition     `json:"children,omitempty"`
}

// ActionType enumerates the declarative actions of PRD 22.4. Not all of them
// are implemented: SupportedTypes lists those that run.
type ActionType string

const (
	ActionUpdateEntity     ActionType = "update_entity"
	ActionChangeState      ActionType = "change_status"
	ActionAssignUser       ActionType = "assign_user"
	ActionAssignAgent      ActionType = "assign_agent"
	ActionAddTag           ActionType = "add_tag"
	ActionRemoveTag        ActionType = "remove_tag"
	ActionCreateTask       ActionType = "create_task"
	ActionCreateComment    ActionType = "create_comment"
	ActionSendNotification ActionType = "send_notification"
	ActionTriggerWebhook   ActionType = "trigger_webhook"
	ActionStartAgentExec   ActionType = "start_agent_execution"
	ActionRequestApproval  ActionType = "request_approval"
	ActionMoveEntity       ActionType = "move_entity"
)

// Action is one declarative side effect.
type Action struct {
	Type   ActionType      `json:"type"`
	Config json.RawMessage `json:"config,omitempty"`
}

// ExecutionPolicy guards automation execution.
type ExecutionPolicy struct {
	MaxRunsPerHour    int    `json:"max_runs_per_hour,omitempty"`
	Debounce          string `json:"debounce,omitempty"`
	StopOnActionError bool   `json:"stop_on_action_error"`

	// Failure alerts. Channels are in_app, email and/or webhook; an empty
	// list disables alerting. Consecutive failures must reach the threshold,
	// then one alert per cooldown window is sent.
	AlertChannels      []string `json:"alert_channels,omitempty"`
	AlertAfterFailures int      `json:"alert_after_failures,omitempty"`
	AlertCooldown      string   `json:"alert_cooldown,omitempty"`
	AlertRecipients    []string `json:"alert_recipients,omitempty"`

	// Digest batches alerts into one hourly/daily notice; escalation adds
	// recipients/webhook after a number of unresolved failures; quiet hours
	// suppress sends without losing history or state.
	AlertDigest               string      `json:"alert_digest,omitempty"`
	AlertEscalationAfter      int         `json:"alert_escalation_after,omitempty"`
	AlertEscalationRecipients []string    `json:"alert_escalation_recipients,omitempty"`
	AlertEscalationWebhook    bool        `json:"alert_escalation_webhook,omitempty"`
	QuietHours                *QuietHours `json:"quiet_hours,omitempty"`

	// Ordered routing by task attributes; first enabled match wins. The
	// fallback list is used when nothing matches, then the legacy recipients.
	AlertRouting            []AlertRoute `json:"alert_routing,omitempty"`
	AlertFallbackRecipients []string     `json:"alert_fallback_recipients,omitempty"`
}

// Definition is an automation rule (PRD 22.1).
type Definition struct {
	ID          string          `json:"id"`
	TenantID    string          `json:"tenant_id"`
	WorkspaceID *string         `json:"workspace_id,omitempty"`
	Key         string          `json:"key"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Enabled     bool            `json:"enabled"`
	Trigger     TriggerSpec     `json:"trigger"`
	Conditions  []Condition     `json:"conditions,omitempty"`
	Actions     []Action        `json:"actions"`
	Policy      ExecutionPolicy `json:"execution_policy,omitempty"`
	// Version starts at 1 and is raised by every update.
	Version   int    `json:"version"`
	CreatedBy string `json:"created_by"`
	// UpdatedBy is who last saved the rule; empty for rules last saved before
	// this was recorded.
	UpdatedBy string `json:"updated_by,omitempty"`
	// ScheduledFrom is when the rule was enabled or its trigger last changed. A
	// scheduled rule does not run for due times up to then.
	ScheduledFrom time.Time `json:"-"`
	// Unmet lists problems that only the tenant's data shows, such as a deleted
	// person or an archived board. The service fills it in when a rule is read.
	Unmet     []string  `json:"-"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Run is one execution of an automation (auditable, PRD 22.5).
type Run struct {
	ID           string `json:"id"`
	TenantID     string `json:"tenant_id"`
	AutomationID string `json:"automation_id"`
	// AutomationKey and SavedBy are the rule's key and who had last saved it when
	// the run started. Runs from before this was recorded have neither.
	AutomationKey string         `json:"automation_key,omitempty"`
	SavedBy       string         `json:"saved_by,omitempty"`
	TriggerEvent  string         `json:"trigger_event"`
	TriggerType   string         `json:"trigger_type,omitempty"`
	TaskID        string         `json:"task_id,omitempty"`
	Status        string         `json:"status"` // running | completed | failed | skipped | dry_run
	ActionsRun    int            `json:"actions_run"`
	Error         string         `json:"error,omitempty"`
	DryRun        bool           `json:"dry_run"`
	ActionResults []ActionResult `json:"action_results"`
	// OriginRunID links a retry/replay to the first run, also when it
	// re-executes another retry/replay.
	OriginRunID string     `json:"origin_run_id,omitempty"`
	Kind        string     `json:"kind,omitempty"` // run | retry | replay
	ActorID     string     `json:"actor_id,omitempty"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	// UndeliveredAlerts lists the notices about the run that were given up.
	UndeliveredAlerts []UndeliveredAlert `json:"undelivered_alerts,omitempty"`
}

// UndeliveredAlert is a notice that did not arrive, although it was tried as
// often as its channel allows.
type UndeliveredAlert struct {
	Kind    string `json:"kind"`
	Channel string `json:"channel"`
	// Recipient is an identity, or the endpoint of a webhook.
	Recipient string `json:"recipient,omitempty"`
	Reason    string `json:"reason"`
}

// ActionResult is the audited outcome of one action inside a run.
type ActionResult struct {
	// Index is the action's position in the definition, so a retry can select
	// exactly the failed actions even after a stop-on-error break.
	Index      int        `json:"index"`
	ActionType ActionType `json:"action_type"`
	Status     string     `json:"status"` // completed | failed | skipped
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// RunFilter narrows a tenant-scoped run history listing.
type RunFilter struct {
	Status  string
	Trigger string
	TaskID  string
	DryRun  *bool
	From    *time.Time
	To      *time.Time
}

// AlertState is the durable per-automation alerting state. ConsecutiveFailures
// drives the threshold, LastNotifiedAt the cooldown, and Status the
// open -> resolved transition that produces the recovery notice.
type AlertState struct {
	AutomationID        string     `json:"automation_id"`
	TenantID            string     `json:"tenant_id"`
	Status              string     `json:"status"` // open | resolved
	ConsecutiveFailures int        `json:"consecutive_failures"`
	LastRunID           string     `json:"last_run_id,omitempty"`
	OpenedAt            *time.Time `json:"opened_at,omitempty"`
	LastNotifiedAt      *time.Time `json:"last_notified_at,omitempty"`
	ResolvedAt          *time.Time `json:"resolved_at,omitempty"`
	MutedUntil          *time.Time `json:"muted_until,omitempty"`
	MuteReason          string     `json:"mute_reason,omitempty"`
	PendingAlerts       int        `json:"pending_alerts"`
	LastDigestAt        *time.Time `json:"last_digest_at,omitempty"`
	EscalatedAt         *time.Time `json:"escalated_at,omitempty"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// Muted reports whether the automation is snoozed at now. An expired snooze
// is simply not muted; the stored timestamp is kept for the audit view.
func (s AlertState) Muted(now time.Time) bool {
	return s.MutedUntil != nil && now.Before(*s.MutedUntil)
}

// Alert is one automation failure or recovery notice handed to the channel
// dispatcher (in-app/email/webhook are decided by Channels).
type Alert struct {
	TenantID            string   `json:"tenant_id"`
	AutomationID        string   `json:"automation_id"`
	AutomationKey       string   `json:"automation_key"`
	RunID               string   `json:"run_id"`
	TaskID              string   `json:"task_id,omitempty"`
	Kind                string   `json:"kind"` // failed | resolved
	Title               string   `json:"title"`
	Body                string   `json:"body"`
	Link                string   `json:"link"`
	RuleLink            string   `json:"rule_link,omitempty"` // for who may not read the card of the run; webhooks do not get it
	Channels            []string `json:"channels"`
	Recipients          []string `json:"recipients"`
	ConsecutiveFailures int      `json:"consecutive_failures"`
	Count               int      `json:"count,omitempty"`
}

// AlertDelivery is one alert on its way to one recipient on one channel.
type AlertDelivery struct {
	ID        string
	Alert     Alert
	Channel   string
	Recipient string // empty for the webhook channel, which has subscribers
	// Attempts counts the failed tries before this one.
	Attempts    int
	MaxAttempts int
	// NextAttemptAt is when the delivery is due. After a claim it is the end of
	// the lease, which tells apart the workers that claimed it one after another.
	NextAttemptAt time.Time
	// Quiet and MutedUntil are the rule's current settings.
	Quiet      *QuietHours
	MutedUntil *time.Time
}

// Held reports whether the rule does not send now. A test alert is always sent.
func (d AlertDelivery) Held(now time.Time) bool {
	return d.Alert.Kind != "test" &&
		(d.Quiet != nil && d.Quiet.Contains(now) || d.MutedUntil != nil && d.MutedUntil.After(now))
}

// AlertHistory is one audited alert delivery attempt (or suppression).
type AlertHistory struct {
	ID           string    `json:"id"`
	TenantID     string    `json:"tenant_id"`
	AutomationID string    `json:"automation_id"`
	RunID        string    `json:"run_id,omitempty"`
	Kind         string    `json:"kind"` // failed | resolved | test
	Channels     []string  `json:"channels"`
	Recipients   []string  `json:"recipients"`
	Suppressed   bool      `json:"suppressed"`
	Detail       string    `json:"detail,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

// StaleTriggerConfig configures a task_stale trigger: how long a card must
// stay in its current state, and optionally which board/states to watch.
type StaleTriggerConfig struct {
	Threshold string   `json:"threshold"`
	BoardID   string   `json:"board_id,omitempty"`
	StateKeys []string `json:"state_keys,omitempty"`
}

// BoardIDs lists the boards that the rule's trigger and alert routes name.
func (d *Definition) BoardIDs() []string {
	var trigger struct {
		BoardID string `json:"board_id"`
	}
	_ = json.Unmarshal(d.Trigger.Config, &trigger)
	ids := []string{}
	if trigger.BoardID != "" {
		ids = append(ids, trigger.BoardID)
	}
	for _, route := range d.Policy.AlertRouting {
		if route.BoardID != "" {
			ids = append(ids, route.BoardID)
		}
	}
	return ids
}

// StaleConfig reads and checks the trigger config of a task_stale rule. The
// threshold is 72h when it is omitted.
func (t TriggerSpec) StaleConfig() (StaleTriggerConfig, time.Duration, error) {
	config := StaleTriggerConfig{}
	if len(t.Config) > 0 {
		if err := json.Unmarshal(t.Config, &config); err != nil {
			return config, 0, fmt.Errorf("task_stale trigger config: %w", err)
		}
	}
	if config.BoardID != "" && !id.IsUUID(config.BoardID) {
		return config, 0, fmt.Errorf("task_stale trigger has board_id %q, which is not a board ID", config.BoardID)
	}
	if config.Threshold == "" {
		return config, 72 * time.Hour, nil
	}
	threshold, err := time.ParseDuration(config.Threshold)
	if err == nil && threshold <= 0 {
		err = ErrInvalidThreshold
	}
	if err != nil {
		return config, 0, fmt.Errorf("task_stale threshold %q: %w", config.Threshold, err)
	}
	return config, threshold, nil
}

// ErrInvalidThreshold rejects non-positive stale thresholds.
var ErrInvalidThreshold = errors.New("stale threshold must be positive")

// StaleTask is the task projection the stale scanner evaluates. EnteredAt is
// the moment the card entered StateKey, so a re-entry is a new aging period.
type StaleTask struct {
	// TriggerEvent identifies the rule's run for this card and stay in the state.
	TriggerEvent string `json:"-"`
	// AlreadyFired says that this run exists. Only a preview lists such cards.
	AlreadyFired bool `json:"-"`

	ID          string    `json:"id"`
	TenantID    string    `json:"tenant_id"`
	BoardID     string    `json:"board_id,omitempty"`
	StateKey    string    `json:"state_key"`
	Title       string    `json:"title"`
	TypeKey     string    `json:"type_key"`
	Priority    string    `json:"priority,omitempty"`
	AssigneeIDs []string  `json:"assignee_ids,omitempty"`
	Tags        []string  `json:"tags,omitempty"`
	EnteredAt   time.Time `json:"entered_at"`
}

// DueTask is the card a due-date rule evaluates. Its JSON form is the payload
// that conditions and actions see.
type DueTask struct {
	// TriggerEvent identifies the rule's run for this card and due date.
	TriggerEvent string    `json:"-"`
	ID           string    `json:"task_id"`
	TenantID     string    `json:"-"`
	BoardID      string    `json:"board_id"`
	StateKey     string    `json:"state_key"`
	Title        string    `json:"title"`
	TypeKey      string    `json:"type_key"`
	Priority     string    `json:"priority"`
	AssigneeIDs  []string  `json:"assignee_ids"`
	Tags         []string  `json:"tags"`
	DueDate      time.Time `json:"due_date"`
}

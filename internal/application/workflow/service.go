// Package workflow implements the configurable workflow engine (PRD 12):
// published definitions, declarative guard evaluation, instance state, and
// immutable transition history.
package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Repository abstracts workflow persistence.
type Repository interface {
	SavePublishedDefinition(ctx context.Context, w *dworkflow.Definition) error
	GetPublishedLatest(ctx context.Context, tenantID, key string) (*dworkflow.Definition, error)
	GetPublishedVersion(ctx context.Context, tenantID, key string, version int) (*dworkflow.Definition, error)
	ListPublished(ctx context.Context, tenantID string) ([]dworkflow.Definition, error)

	CreateInstance(ctx context.Context, wi *dworkflow.Instance) error
	GetInstanceByTask(ctx context.Context, tenantID, taskID string) (*dworkflow.Instance, error)
	UpdateInstanceState(ctx context.Context, tenantID, instanceID, toState string) error
	InsertHistory(ctx context.Context, h *dworkflow.History) error
	ListHistory(ctx context.Context, tenantID, taskID string) ([]dworkflow.History, error)
	ListHistoryPage(ctx context.Context, tenantID, taskID string, req pagination.CursorRequest) (pagination.CursorPage[dworkflow.History], error)
}

// Service implements workflow use cases.
type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service { return &Service{repo: repo} }

// MaterializePublished persists a published workflow document into the
// runtime definition table. Called by the configuration publication hook.
func (s *Service) MaterializePublished(ctx context.Context, tenantID, definitionID string, version int, document json.RawMessage) error {
	var doc dworkflow.DefinitionDocument
	if err := json.Unmarshal(document, &doc); err != nil {
		return apperrors.ConfigurationInvalid("invalid workflow document: %v", err)
	}
	return s.repo.SavePublishedDefinition(ctx, &dworkflow.Definition{
		ID:       definitionID,
		TenantID: tenantID,
		Key:      docKey(document),
		Version:  version,
		Document: doc,
	})
}

// docKey extracts the workflow key stored in the definition's document
// envelope. The configuration definition key is authoritative, so the
// materialization passes it through the document's "_key" convention:
// definitions are stored with key set by the caller; this fallback reads
// the envelope when present.
func docKey(document json.RawMessage) string {
	var envelope struct {
		Name string `json:"name"`
		Key  string `json:"_key"`
	}
	_ = json.Unmarshal(document, &envelope)
	return envelope.Key
}

// ValidateDefinitionDocument validates a workflow document (PRD 12.1).
func ValidateDefinitionDocument(document json.RawMessage) []dconfig.Issue {
	var doc dworkflow.DefinitionDocument
	if err := json.Unmarshal(document, &doc); err != nil {
		return []dconfig.Issue{{Path: "$", Code: "invalid_json", Message: err.Error()}}
	}
	var issues []dconfig.Issue
	if errStr := requireNonEmpty("$.name", doc.Name); errStr != "" {
		issues = append(issues, dconfig.Issue{Path: "$.name", Code: "required", Message: errStr})
	}
	if len(doc.States) == 0 {
		issues = append(issues, dconfig.Issue{Path: "$.states", Code: "required", Message: "a workflow requires at least one state"})
	}
	stateKeys := map[string]bool{}
	initialCount := 0
	for i, st := range doc.States {
		path := fmt.Sprintf("$.states[%d]", i)
		if errStr := requireKey(path+".key", st.Key); errStr != "" {
			issues = append(issues, dconfig.Issue{Path: path + ".key", Code: "invalid_key", Message: errStr})
		}
		if stateKeys[st.Key] {
			issues = append(issues, dconfig.Issue{Path: path + ".key", Code: "duplicate", Message: fmt.Sprintf("state key %q duplicated", st.Key)})
		}
		stateKeys[st.Key] = true
		if st.IsInitial {
			initialCount++
		}
	}
	if initialCount != 1 {
		issues = append(issues, dconfig.Issue{Path: "$.initial_state", Code: "invalid", Message: "exactly one state must be marked is_initial"})
	}
	if !stateKeys[doc.InitialState] {
		issues = append(issues, dconfig.Issue{Path: "$.initial_state", Code: "unknown_reference", Message: fmt.Sprintf("initial_state %q is not a defined state", doc.InitialState)})
	}
	transitionKeys := map[string]bool{}
	for i, tr := range doc.Transitions {
		path := fmt.Sprintf("$.transitions[%d]", i)
		if !stateKeys[tr.FromKey] {
			issues = append(issues, dconfig.Issue{Path: path + ".from", Code: "unknown_reference", Message: fmt.Sprintf("from state %q is not defined", tr.FromKey)})
		}
		if !stateKeys[tr.ToKey] {
			issues = append(issues, dconfig.Issue{Path: path + ".to", Code: "unknown_reference", Message: fmt.Sprintf("to state %q is not defined", tr.ToKey)})
		}
		if tr.FromKey == tr.ToKey {
			issues = append(issues, dconfig.Issue{Path: path, Code: "self_transition", Message: "from and to must differ"})
		}
		if tr.Key != "" && transitionKeys[tr.Key] {
			issues = append(issues, dconfig.Issue{Path: path + ".key", Code: "duplicate", Message: fmt.Sprintf("transition key %q duplicated", tr.Key)})
		}
		transitionKeys[tr.Key] = true
		for j, p := range tr.RequiredPermissions {
			if strings.TrimSpace(p) == "" {
				issues = append(issues, dconfig.Issue{Path: fmt.Sprintf("%s.required_permissions[%d]", path, j), Code: "required", Message: "a permission must not be blank"})
			}
		}
		for j, r := range tr.Rules {
			if err := r.Validate(); err != nil {
				issues = append(issues, dconfig.Issue{Path: fmt.Sprintf("%s.rules[%d]", path, j), Code: "invalid_rule", Message: err.Error()})
			}
		}
		for j, g := range tr.Guards {
			if !knownGuard(g.Type) {
				issues = append(issues, dconfig.Issue{Path: fmt.Sprintf("$.transitions[%d].guards[%d]", i, j), Code: "unknown_guard", Message: fmt.Sprintf("unknown guard type %q", string(g.Type))})
			}
		}
	}
	return issues
}

func knownGuard(t dworkflow.GuardType) bool {
	switch t {
	case dworkflow.GuardFieldExists, dworkflow.GuardFieldNotEquals, dworkflow.GuardFieldEquals,
		dworkflow.GuardFieldNotEmpty, dworkflow.GuardTagPresent, dworkflow.GuardApprovalCount,
		dworkflow.GuardSubtasksDone, dworkflow.GuardActorIsAssignee, dworkflow.GuardAgentArtifact:
		return true
	}
	return false
}

// GetPublished returns the latest published workflow definition.
func (s *Service) GetPublished(ctx context.Context, tenantID, key string) (*dworkflow.Definition, error) {
	return s.repo.GetPublishedLatest(ctx, tenantID, key)
}

// ValidateTransition is the service entry point for transition validation
// used by the task engine (see package-level ValidateTransition).
func (s *Service) ValidateTransition(def *dworkflow.Definition, currentState, transitionKey string, gc dworkflow.GuardContext) (*dworkflow.Transition, error) {
	return ValidateTransition(def, currentState, transitionKey, gc)
}

func (s *Service) GetPublishedVersion(ctx context.Context, tenantID, key string, version int) (*dworkflow.Definition, error) {
	return s.repo.GetPublishedVersion(ctx, tenantID, key, version)
}

func (s *Service) ListPublished(ctx context.Context, tenantID string) ([]dworkflow.Definition, error) {
	return s.repo.ListPublished(ctx, tenantID)
}

// AllowedTransitions returns transitions available from a state.
func AllowedTransitions(def *dworkflow.Definition, currentState string) []dworkflow.Transition {
	out := []dworkflow.Transition{}
	for _, t := range def.Document.Transitions {
		if t.FromKey == currentState {
			out = append(out, t)
		}
	}
	return out
}

// ValidateTransition evaluates a requested transition against the
// declarative guards and required fields (PRD 12.2, 12.3). No user code is
// ever executed (anti-pattern 34.8).
func ValidateTransition(def *dworkflow.Definition, currentState, transitionKey string, gc dworkflow.GuardContext) (*dworkflow.Transition, error) {
	if def == nil {
		return nil, apperrors.ConfigurationInvalid("workflow definition not found")
	}
	selected := dworkflow.SelectTransition(def, currentState, transitionKey)
	if selected == nil {
		return nil, apperrors.InvalidTransition("no transition %q from state %q in workflow %q", transitionKey, currentState, def.Key)
	}
	// Required fields must be present in task attributes. Report every
	// missing field once so the UI can mark the whole form, not just the
	// first input it happens to check.
	missing := []string{}
	for _, field := range selected.RequiredFields {
		v, ok := gc.TaskAttributes[field]
		if !ok || v == nil || v == "" {
			missing = append(missing, field)
		}
	}
	if len(missing) > 0 {
		err := apperrors.InvalidTransition("transition %q is missing required fields", selected.Key)
		return nil, err.WithDetails(map[string]any{
			"transition_key":  selected.Key,
			"required_fields": selected.RequiredFields,
			"missing_fields":  missing,
		})
	}
	for _, g := range selected.Guards {
		if ok, reason := dworkflow.EvaluateGuard(g, gc); !ok {
			return nil, apperrors.InvalidTransition("guard failed for transition %q: %s", selected.Key, reason)
		}
	}
	return selected, nil
}

// RecordTransition updates the workflow instance and appends immutable
// history. It must be called inside the caller's transaction.
func (s *Service) RecordTransition(ctx context.Context, tenantID, taskID string, def *dworkflow.Definition, from, to, transitionKey, actorType, actorID, note string) error {
	inst, err := s.repo.GetInstanceByTask(ctx, tenantID, taskID)
	if err != nil {
		return err
	}
	if err := s.repo.UpdateInstanceState(ctx, tenantID, inst.ID, to); err != nil {
		return err
	}
	h := &dworkflow.History{
		ID:              id.NewID(),
		TenantID:        tenantID,
		TaskID:          taskID,
		WorkflowKey:     def.Key,
		WorkflowVersion: def.Version,
		FromState:       from,
		ToState:         to,
		TransitionKey:   transitionKey,
		ActorType:       actorType,
		ActorID:         actorID,
		Note:            note,
		At:              clock.Now(),
	}
	return s.repo.InsertHistory(ctx, h)
}

// CreateInstance creates the lifecycle instance for a new task.
func (s *Service) CreateInstance(ctx context.Context, tenantID string, def *dworkflow.Definition, taskID string) error {
	wi := &dworkflow.Instance{
		ID:              id.NewID(),
		TenantID:        tenantID,
		WorkflowKey:     def.Key,
		WorkflowVersion: def.Version,
		TaskID:          taskID,
		CurrentState:    def.Document.InitialState,
		EnteredAt:       clock.Now(),
	}
	return s.repo.CreateInstance(ctx, wi)
}

func (s *Service) GetInstanceByTask(ctx context.Context, tenantID, taskID string) (*dworkflow.Instance, error) {
	return s.repo.GetInstanceByTask(ctx, tenantID, taskID)
}

func (s *Service) ListHistory(ctx context.Context, tenantID, taskID string) ([]dworkflow.History, error) {
	return s.repo.ListHistory(ctx, tenantID, taskID)
}

// ListHistoryPage returns one keyset page of transition history, newest first.
func (s *Service) ListHistoryPage(ctx context.Context, tenantID, taskID string, req pagination.CursorRequest) (pagination.CursorPage[dworkflow.History], error) {
	return s.repo.ListHistoryPage(ctx, tenantID, taskID, req)
}

func requireNonEmpty(path, v string) string {
	if v == "" {
		return path + " is required"
	}
	return ""
}

func requireKey(path, v string) string {
	if v == "" {
		return path + " must be a stable key"
	}
	return ""
}

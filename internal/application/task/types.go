package task

import (
	"context"
	"encoding/json"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// TaskTypeRepository persists task type definitions (materialized from the
// configuration engine or managed directly).
type TaskTypeRepository interface {
	Upsert(ctx context.Context, t *dtask.TaskType) error
	Get(ctx context.Context, tenantID, key string) (*dtask.TaskType, error)
	List(ctx context.Context, tenantID string, workspaceID *string, page pagination.PageRequest) ([]dtask.TaskType, int64, error)
}

// TaskTypeService manages task type definitions (PRD 13.1).
type TaskTypeService struct {
	repo     TaskTypeRepository
	enforcer apppolicy.Enforcer
}

func NewTaskTypeService(repo TaskTypeRepository, enforcer apppolicy.Enforcer) *TaskTypeService {
	return &TaskTypeService{repo: repo, enforcer: enforcer}
}

var _ TaskTypeReader = (*TaskTypeService)(nil)

func (s *TaskTypeService) Get(ctx context.Context, tenantID, key string) (*dtask.TaskType, error) {
	return s.repo.Get(ctx, tenantID, key)
}

func (s *TaskTypeService) List(ctx context.Context, tenantID string, workspaceID *string, page pagination.PageRequest) (pagination.Page[dtask.TaskType], error) {
	items, total, err := s.repo.List(ctx, tenantID, workspaceID, page.Normalize())
	if err != nil {
		return pagination.Page[dtask.TaskType]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

// Upsert creates or updates a task type directly; it needs configure. The
// configuration publication hook uses UpsertMaterialized instead.
func (s *TaskTypeService) Upsert(ctx context.Context, tenantID string, in TaskTypeInput) (*dtask.TaskType, error) {
	if err := apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "task_type", tenantID); err != nil {
		return nil, err
	}
	if err := validate.StableKey("key", in.Key); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	now := clock.Now()
	t := &dtask.TaskType{
		ID:                   id.NewID(),
		TenantID:             tenantID,
		WorkspaceID:          in.WorkspaceID,
		Key:                  in.Key,
		Name:                 in.Name,
		Description:          in.Description,
		Icon:                 in.Icon,
		Color:                in.Color,
		WorkflowKey:          in.WorkflowKey,
		RequiredCapabilities: in.RequiredCapabilities,
		AllowChildren:        in.AllowChildren,
		AttributeSchema:      in.AttributeSchema,
		DefaultPermissions:   in.DefaultPermissions,
		SortOrder:            in.SortOrder,
		Active:               true,
	}
	if err := s.repo.Upsert(ctx, t); err != nil {
		return nil, err
	}
	_ = now
	return t, nil
}

// TaskTypeInput mirrors the configuration document for task types.
type TaskTypeInput struct {
	WorkspaceID          *string                       `json:"workspace_id"`
	Key                  string                        `json:"key"`
	Name                 string                        `json:"name"`
	Description          string                        `json:"description"`
	Icon                 string                        `json:"icon"`
	Color                string                        `json:"color"`
	WorkflowKey          string                        `json:"workflow_key"`
	RequiredCapabilities []string                      `json:"required_capabilities"`
	AllowChildren        bool                          `json:"allow_children"`
	AttributeSchema      []dentity.AttributeDefinition `json:"attribute_schema"`
	DefaultPermissions   []string                      `json:"default_permissions"`
	SortOrder            int                           `json:"sort_order"`
}

// MaterializeFromDocument converts a published "task_type" configuration
// document into a task type record.
func MaterializeFromDocument(tenantID, key string, document json.RawMessage) (*dtask.TaskType, error) {
	var in TaskTypeInput
	if err := json.Unmarshal(document, &in); err != nil {
		return nil, apperrors.ConfigurationInvalid("invalid task type document: %v", err)
	}
	if in.Key == "" {
		in.Key = key
	}
	// Validate document shape minimally; full validation lives in the
	// configuration validator registry.
	var raw map[string]any
	if err := json.Unmarshal(document, &raw); err != nil {
		return nil, apperrors.ConfigurationInvalid("task type document must be an object")
	}
	return &dtask.TaskType{
		ID:                   id.NewID(), // kept only when the key is new
		TenantID:             tenantID,
		Key:                  in.Key,
		Name:                 in.Name,
		Description:          in.Description,
		Icon:                 in.Icon,
		Color:                in.Color,
		WorkflowKey:          in.WorkflowKey,
		RequiredCapabilities: in.RequiredCapabilities,
		AllowChildren:        in.AllowChildren,
		AttributeSchema:      in.AttributeSchema,
		DefaultPermissions:   in.DefaultPermissions,
		SortOrder:            in.SortOrder,
		Active:               true,
	}, nil
}

// ValidateTaskTypeDocument validates a "task_type" configuration document.
func ValidateTaskTypeDocument(document json.RawMessage) []dconfig.Issue {
	var in TaskTypeInput
	if err := json.Unmarshal(document, &in); err != nil {
		return []dconfig.Issue{{Path: "$", Code: "invalid_json", Message: err.Error()}}
	}
	var issues []dconfig.Issue
	if err := validate.RequiredString("$.name", in.Name, 120); err != nil {
		issues = append(issues, dconfig.Issue{Path: "$.name", Code: "required", Message: err.Error()})
	}
	if in.WorkflowKey == "" {
		issues = append(issues, dconfig.Issue{Path: "$.workflow_key", Code: "required", Message: "task types must reference a workflow"})
	}
	return issues
}

// UpsertMaterialized materializes a published task_type configuration
// document into the runtime table (configuration publication hook).
func (s *TaskTypeService) UpsertMaterialized(ctx context.Context, tenantID, key string, document json.RawMessage) error {
	tt, err := MaterializeFromDocument(tenantID, key, document)
	if err != nil {
		return err
	}
	return s.repo.Upsert(ctx, tt)
}

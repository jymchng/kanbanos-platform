// Package configuration implements the metadata-driven configuration engine
// (PRD 8): definitions, immutable versions, draft/publish lifecycle,
// inheritance, validation, import/export, and comparison.
package configuration

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
	"github.com/kanbanos/platform/internal/shared/validate"
)

// Repository abstracts configuration persistence.
type Repository interface {
	// InTx runs fn in one transaction that the repository joins through ctx.
	InTx(ctx context.Context, fn func(ctx context.Context) error) error

	// CreateDefinition may replace a definition without versions and then sets
	// def.ID to its id. A key with versions is a conflict.
	CreateDefinition(ctx context.Context, def *dconfig.Definition) error
	GetDefinition(ctx context.Context, tenantID, definitionID string) (*dconfig.Definition, error)
	GetDefinitionByKey(ctx context.Context, tenantID string, domain dconfig.Domain, key string) (*dconfig.Definition, error)
	ListDefinitions(ctx context.Context, tenantID string, domain *dconfig.Domain, workspaceID *string, page pagination.PageRequest) ([]dconfig.Definition, int64, error)
	UpdateDefinition(ctx context.Context, def *dconfig.Definition) error

	CreateVersion(ctx context.Context, v *dconfig.Version) error
	GetVersion(ctx context.Context, tenantID, definitionID string, version int) (*dconfig.Version, error)
	LatestVersion(ctx context.Context, tenantID, definitionID string) (*dconfig.Version, error)
	DraftVersion(ctx context.Context, tenantID, definitionID string) (*dconfig.Version, error)
	PublishedVersion(ctx context.Context, tenantID, definitionID string) (*dconfig.Version, error)
	ListVersions(ctx context.Context, tenantID, definitionID string) ([]dconfig.Version, error)
	UpdateVersionDocument(ctx context.Context, tenantID, versionID string, document json.RawMessage) error
	// PublishVersionCAS transitions draft->published atomically; returns false
	// when the version is not in draft status (immutability guard).
	PublishVersionCAS(ctx context.Context, tenantID, versionID, publishedBy string) (bool, error)
	SetDefinitionStatus(ctx context.Context, tenantID, definitionID string, status dconfig.DefinitionStatus) error
}

// Validator validates a configuration document for a domain and returns
// actionable issues with property paths (PRD 8.5).
type Validator func(document json.RawMessage) []dconfig.Issue

// PublicationHook materializes a published version for an engine (e.g. workflow
// runtime tables, hierarchy node types). It runs in the transaction that
// publishes the version, so an error undoes the publication.
type PublicationHook func(ctx context.Context, def *dconfig.Definition, version int, document json.RawMessage) error

// Service implements configuration use cases.
type Service struct {
	repo       Repository
	enforcer   apppolicy.Enforcer
	validators map[dconfig.Domain]Validator
	hooks      map[dconfig.Domain][]PublicationHook
}

func NewService(repo Repository, enforcer apppolicy.Enforcer) *Service {
	return &Service{
		repo:       repo,
		enforcer:   enforcer,
		validators: map[dconfig.Domain]Validator{},
		hooks:      map[dconfig.Domain][]PublicationHook{},
	}
}

// RegisterValidator registers a domain-specific document validator.
func (s *Service) RegisterValidator(domain dconfig.Domain, v Validator) {
	s.validators[domain] = v
}

// RegisterHook registers a post-publish materialization hook.
func (s *Service) RegisterHook(domain dconfig.Domain, h PublicationHook) {
	s.hooks[domain] = append(s.hooks[domain], h)
}

// requireConfigure authorizes changes to the tenant's configuration. A
// published document becomes workflows, task types and hierarchy schemas, so
// drafts are guarded too. Publication hooks are not: they run inside Publish.
func (s *Service) requireConfigure(ctx context.Context, tenantID string) error {
	return apppolicy.RequireTenant(ctx, s.enforcer, dpolicy.ActionConfigure, "configuration", tenantID)
}

// CreateDraftInput is the input for creating a new configuration draft.
type CreateDraftInput struct {
	WorkspaceID   *string           `json:"workspace_id"`
	Domain        dconfig.Domain    `json:"domain"`
	Key           string            `json:"key"`
	Name          string            `json:"name"`
	Description   string            `json:"description"`
	Document      json.RawMessage   `json:"document"`
	ParentKey     string            `json:"parent_key"`
	ParentVersion *int              `json:"parent_version"`
	ScopeType     dconfig.ScopeType `json:"scope_type"`
	ScopeID       *string           `json:"scope_id"`
	ChangeSummary string            `json:"change_summary"`
}

// CreateDraft creates a definition and its first draft version.
func (s *Service) CreateDraft(ctx context.Context, tenantID, actor string, in CreateDraftInput) (*dconfig.Definition, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	if !isValidDomain(in.Domain) {
		return nil, apperrors.Validation("unknown configuration domain %q", string(in.Domain))
	}
	if err := validate.StableKey("key", in.Key); err != nil {
		return nil, err
	}
	if err := validate.RequiredString("name", in.Name, 120); err != nil {
		return nil, err
	}
	if len(in.Document) == 0 {
		return nil, apperrors.Validation("document is required")
	}
	if existing, err := s.repo.GetDefinitionByKey(ctx, tenantID, in.Domain, in.Key); err == nil && existing != nil {
		if _, err := s.repo.LatestVersion(ctx, tenantID, existing.ID); err == nil {
			return nil, apperrors.Conflict("configuration %s/%s already exists", in.Domain, in.Key).OnField("key")
		} else if !apperrors.Is(err, apperrors.CodeNotFound) {
			return nil, err
		}
	}
	if in.ScopeType == "" {
		in.ScopeType = dconfig.ScopeTenant
	}
	if err := validate.OneOf("scope_type", string(in.ScopeType),
		string(dconfig.ScopeTenant), string(dconfig.ScopeWorkspace), string(dconfig.ScopeNode), string(dconfig.ScopeBoard)); err != nil {
		return nil, err
	}

	var parentID *string
	if in.ParentKey != "" {
		parent, err := s.repo.GetDefinitionByKey(ctx, tenantID, in.Domain, in.ParentKey)
		if err != nil || in.ParentKey == in.Key {
			return nil, apperrors.Validation("parent configuration %s/%s not found", in.Domain, in.ParentKey)
		}
		parentID = &parent.ID
	}

	issues := s.validateDocument(in.Domain, in.Document)
	if len(issues) > 0 {
		return nil, apperrors.ConfigurationInvalid("document failed validation: %s", issues[0].String()).WithDetail("issues", issues)
	}

	now := clock.Now()
	def := &dconfig.Definition{
		ID:            id.NewID(),
		TenantID:      tenantID,
		WorkspaceID:   in.WorkspaceID,
		Domain:        in.Domain,
		Key:           in.Key,
		Name:          in.Name,
		Description:   in.Description,
		ParentID:      parentID,
		ParentVersion: in.ParentVersion,
		ScopeType:     in.ScopeType,
		ScopeID:       in.ScopeID,
		LatestVersion: 1,
		Status:        dconfig.DefinitionDraft,
		CreatedBy:     actor,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	ver := &dconfig.Version{
		ID:            id.NewID(),
		TenantID:      tenantID,
		Version:       1,
		Status:        dconfig.VersionDraft,
		Document:      in.Document,
		ChangeSummary: in.ChangeSummary,
		CreatedBy:     actor,
		CreatedAt:     now,
	}
	err := s.repo.InTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateDefinition(ctx, def); err != nil {
			return err
		}
		ver.DefinitionID = def.ID
		err := s.repo.CreateVersion(ctx, ver)
		if apperrors.Is(err, apperrors.CodeConflict) {
			// Not a taken key, which an import skips.
			return apperrors.ConcurrencyConflict("configuration %s/%s was changed while it was created; try again", in.Domain, in.Key)
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return def, nil
}

// UpdateDraft modifies the current draft document. Published versions are
// immutable (PRD 8.3): if the definition is published, a new draft version
// is created from the published one.
func (s *Service) UpdateDraft(ctx context.Context, tenantID, actor, definitionID string, document json.RawMessage, changeSummary string) (*dconfig.Version, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	def, err := s.repo.GetDefinition(ctx, tenantID, definitionID)
	if err != nil {
		return nil, err
	}
	issues := s.validateDocument(def.Domain, document)
	if len(issues) > 0 {
		return nil, apperrors.ConfigurationInvalid("document failed validation: %s", issues[0].String()).WithDetail("issues", issues)
	}

	draft, err := s.repo.DraftVersion(ctx, tenantID, definitionID)
	if err == nil && draft != nil {
		if err := s.repo.UpdateVersionDocument(ctx, tenantID, draft.ID, document); err != nil {
			return nil, err
		}
		draft.Document = document
		return draft, nil
	}

	latest, err := s.repo.LatestVersion(ctx, tenantID, definitionID)
	if err != nil {
		return nil, err
	}
	ver := &dconfig.Version{
		ID:            id.NewID(),
		DefinitionID:  definitionID,
		TenantID:      tenantID,
		Version:       latest.Version + 1,
		Status:        dconfig.VersionDraft,
		Document:      document,
		ChangeSummary: changeSummary,
		CreatedBy:     actor,
		CreatedAt:     clock.Now(),
	}
	def.LatestVersion = ver.Version
	def.UpdatedAt = clock.Now()
	err = s.repo.InTx(ctx, func(ctx context.Context) error {
		if err := s.repo.CreateVersion(ctx, ver); err != nil {
			return err
		}
		return s.repo.UpdateDefinition(ctx, def)
	})
	if err != nil {
		return nil, err
	}
	return ver, nil
}

// Validate returns the validation issues for the given draft (PRD 8.5).
func (s *Service) Validate(ctx context.Context, tenantID, definitionID string) ([]dconfig.Issue, error) {
	def, err := s.repo.GetDefinition(ctx, tenantID, definitionID)
	if err != nil {
		return nil, err
	}
	ver, err := s.repo.DraftVersion(ctx, tenantID, definitionID)
	if err != nil || ver == nil {
		ver, err = s.repo.LatestVersion(ctx, tenantID, definitionID)
		if err != nil {
			return nil, err
		}
	}
	return s.validateDocument(def.Domain, ver.Document), nil
}

// Publish transitions the current draft to published, creating an immutable
// version and running registered materialization hooks (PRD 8.2).
func (s *Service) Publish(ctx context.Context, tenantID, actor, definitionID string, changeSummary string) (*dconfig.Version, error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return nil, err
	}
	def, err := s.repo.GetDefinition(ctx, tenantID, definitionID)
	if err != nil {
		return nil, err
	}
	draft, err := s.repo.DraftVersion(ctx, tenantID, definitionID)
	if err != nil || draft == nil {
		return nil, apperrors.Conflict("no draft version to publish for %s/%s", def.Domain, def.Key)
	}
	issues := s.validateDocument(def.Domain, draft.Document)
	if len(issues) > 0 {
		return nil, apperrors.ConfigurationInvalid("cannot publish: document failed validation").WithDetail("issues", issues)
	}
	now := clock.Now()
	draft.Status = dconfig.VersionPublished
	draft.PublishedBy = actor
	draft.PublishedAt = &now
	if changeSummary != "" {
		draft.ChangeSummary = changeSummary
	}
	def.Status = dconfig.DefinitionPublished
	def.UpdatedAt = now
	err = s.repo.InTx(ctx, func(ctx context.Context) error {
		ok, err := s.repo.PublishVersionCAS(ctx, tenantID, draft.ID, actor)
		if err != nil {
			return err
		}
		if !ok {
			return apperrors.Conflict("version %d is not in draft status", draft.Version)
		}
		if err := s.repo.UpdateDefinition(ctx, def); err != nil {
			return err
		}
		// A version whose hooks fail stays a draft. Were it published, the engine
		// tables would lack it and it could not be published again.
		for _, h := range s.hooks[def.Domain] {
			if err := h(ctx, def, draft.Version, draft.Document); err != nil {
				return apperrors.Internal("publication materialization failed: %v", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return draft, nil
}

// GetEffective resolves the effective document by walking the inheritance
// chain (PRD 8.4) and merging parent documents into the child. Cycles are
// rejected. Merging rules: objects merge by top-level key; arrays whose
// elements carry a "key" field merge by key (child overrides/extends);
// other arrays are replaced by the child.
func (s *Service) GetEffective(ctx context.Context, tenantID, definitionID string) (*dconfig.Version, []string, error) {
	var chain []string
	var doc json.RawMessage
	visited := map[string]bool{}

	ver, err := s.repo.LatestVersion(ctx, tenantID, definitionID)
	if err != nil {
		return nil, nil, err
	}
	current := ver
	def, err := s.repo.GetDefinition(ctx, tenantID, definitionID)
	if err != nil {
		return nil, nil, err
	}
	doc = current.Document
	chain = append(chain, fmt.Sprintf("%s/%s@v%d", def.Domain, def.Key, current.Version))
	visited[definitionID] = true

	for def.ParentID != nil {
		pid := *def.ParentID
		if visited[pid] {
			return nil, nil, apperrors.ConfigurationInvalid("circular inheritance detected at %s", pid)
		}
		visited[pid] = true
		parentDef, err := s.repo.GetDefinition(ctx, tenantID, pid)
		if err != nil {
			return nil, nil, err
		}
		parentVer, err := s.repo.LatestVersion(ctx, tenantID, pid)
		if err != nil {
			return nil, nil, err
		}
		chain = append(chain, fmt.Sprintf("%s/%s@v%d", parentDef.Domain, parentDef.Key, parentVer.Version))
		doc = mergeJSON(parentVer.Document, doc)
		def = parentDef
	}

	effective := &dconfig.Version{
		ID:           current.ID,
		DefinitionID: definitionID,
		Version:      current.Version,
		Status:       current.Status,
		Document:     doc,
		CreatedBy:    current.CreatedBy,
		CreatedAt:    current.CreatedAt,
	}
	return effective, chain, nil
}

// DeprecateDefinition marks a definition deprecated (PRD 8.2).
func (s *Service) DeprecateDefinition(ctx context.Context, tenantID, definitionID string) error {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return err
	}
	return s.repo.SetDefinitionStatus(ctx, tenantID, definitionID, dconfig.DefinitionDeprecated)
}

// ArchiveDefinition archives a definition.
func (s *Service) ArchiveDefinition(ctx context.Context, tenantID, definitionID string) error {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return err
	}
	return s.repo.SetDefinitionStatus(ctx, tenantID, definitionID, dconfig.DefinitionArchived)
}

func (s *Service) Get(ctx context.Context, tenantID, definitionID string) (*dconfig.Definition, error) {
	return s.repo.GetDefinition(ctx, tenantID, definitionID)
}

func (s *Service) GetByKey(ctx context.Context, tenantID string, domain dconfig.Domain, key string) (*dconfig.Definition, error) {
	return s.repo.GetDefinitionByKey(ctx, tenantID, domain, key)
}

func (s *Service) List(ctx context.Context, tenantID string, domain *dconfig.Domain, workspaceID *string, page pagination.PageRequest) (pagination.Page[dconfig.Definition], error) {
	items, total, err := s.repo.ListDefinitions(ctx, tenantID, domain, workspaceID, page.Normalize())
	if err != nil {
		return pagination.Page[dconfig.Definition]{}, err
	}
	return pagination.NewPage(items, total, page), nil
}

func (s *Service) ListVersions(ctx context.Context, tenantID, definitionID string) ([]dconfig.Version, error) {
	return s.repo.ListVersions(ctx, tenantID, definitionID)
}

func (s *Service) GetVersion(ctx context.Context, tenantID, definitionID string, version int) (*dconfig.Version, error) {
	return s.repo.GetVersion(ctx, tenantID, definitionID, version)
}

// DiffEntry describes one difference between two documents.
type DiffEntry struct {
	Path   string `json:"path"`
	Change string `json:"change"` // added | removed | changed
	Before any    `json:"before,omitempty"`
	After  any    `json:"after,omitempty"`
}

// CompareVersions produces a structural diff between two versions of the
// same definition (PRD 8.6).
func (s *Service) CompareVersions(ctx context.Context, tenantID, definitionID string, fromVersion, toVersion int) ([]DiffEntry, error) {
	a, err := s.repo.GetVersion(ctx, tenantID, definitionID, fromVersion)
	if err != nil {
		return nil, err
	}
	b, err := s.repo.GetVersion(ctx, tenantID, definitionID, toVersion)
	if err != nil {
		return nil, err
	}
	var av, bv any
	_ = json.Unmarshal(a.Document, &av)
	_ = json.Unmarshal(b.Document, &bv)
	var entries []DiffEntry
	diffValue("", av, bv, &entries)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	if entries == nil {
		entries = []DiffEntry{}
	}
	return entries, nil
}

// Export produces a portable configuration document (PRD 8.6).
func (s *Service) Export(ctx context.Context, tenantID string, domains []dconfig.Domain) (*dconfig.ImportDocument, error) {
	var defs []dconfig.Definition
	for _, dom := range domains {
		page, err := s.List(ctx, tenantID, &dom, nil, pagination.PageRequest{Limit: pagination.MaxLimit})
		if err != nil {
			return nil, err
		}
		defs = append(defs, page.Items...)
	}
	out := dconfig.ImportDocument{Format: "kanbanos.config/v1", Definitions: []dconfig.ExportedDefinition{}}
	for _, def := range defs {
		versions, err := s.repo.ListVersions(ctx, tenantID, def.ID)
		if err != nil {
			return nil, err
		}
		ex := dconfig.ExportedDefinition{
			Domain: def.Domain, Key: def.Key, Name: def.Name,
			Description: def.Description, ScopeType: def.ScopeType,
			Versions: []dconfig.ExportedVersion{},
		}
		if def.ParentID != nil {
			parent, err := s.repo.GetDefinition(ctx, tenantID, *def.ParentID)
			if err == nil {
				ex.ParentKey = parent.Key
			}
		}
		for _, v := range versions {
			ex.Versions = append(ex.Versions, dconfig.ExportedVersion{
				Version: v.Version, Status: v.Status, Document: v.Document, ChangeSummary: v.ChangeSummary,
			})
		}
		out.Definitions = append(out.Definitions, ex)
	}
	return &out, nil
}

// Import applies a portable configuration document, creating definitions and
// versions. Existing definitions with the same key are skipped. An import that
// fails changes nothing.
func (s *Service) Import(ctx context.Context, tenantID, actor string, doc *dconfig.ImportDocument) (created int, skipped int, err error) {
	if err := s.requireConfigure(ctx, tenantID); err != nil {
		return 0, 0, err
	}
	if doc.Format != "kanbanos.config/v1" {
		return 0, 0, apperrors.Validation("unsupported import format %q", doc.Format)
	}
	err = s.repo.InTx(ctx, func(ctx context.Context) (err error) {
		created, skipped, err = s.importDefinitions(ctx, tenantID, actor, doc)
		return err
	})
	if err != nil {
		return 0, 0, err
	}
	return created, skipped, nil
}

func (s *Service) importDefinitions(ctx context.Context, tenantID, actor string, doc *dconfig.ImportDocument) (created int, skipped int, err error) {
	// Import parents first: topologically order definitions by their
	// parent chain so a document listing a child before its parent still
	// imports correctly.
	byKey := make(map[string]dconfig.ExportedDefinition, len(doc.Definitions))
	for _, d := range doc.Definitions {
		byKey[d.Key] = d
	}
	var order []string
	visited := map[string]bool{}
	visiting := map[string]bool{}
	var addDef func(key string)
	addDef = func(key string) {
		if visited[key] {
			return
		}
		d, ok := byKey[key]
		if !ok {
			return
		}
		if d.ParentKey != "" && d.ParentKey != key {
			visiting[key] = true
			if !visiting[d.ParentKey] {
				addDef(d.ParentKey)
			}
			delete(visiting, key)
		}
		visited[key] = true
		order = append(order, key)
	}
	for _, d := range doc.Definitions {
		addDef(d.Key)
	}

	for _, key := range order {
		d := byKey[key]
		latest := 0
		for _, v := range d.Versions {
			if v.Version > latest {
				latest = v.Version
			}
		}
		if latest == 0 {
			skipped++
			continue
		}
		_, err := s.CreateDraft(ctx, tenantID, actor, CreateDraftInput{
			Domain: d.Domain, Key: d.Key, Name: d.Name, Description: d.Description,
			Document: d.Versions[0].Document, ParentKey: d.ParentKey,
			ScopeType: d.ScopeType, ChangeSummary: "imported",
		})
		if err != nil {
			if apperrors.Is(err, apperrors.CodeConflict) {
				skipped++
				continue
			}
			return created, skipped, err
		}
		created++
	}
	return created, skipped, nil
}

func (s *Service) validateDocument(domain dconfig.Domain, document json.RawMessage) []dconfig.Issue {
	var parsed any
	if err := json.Unmarshal(document, &parsed); err != nil {
		return []dconfig.Issue{{Path: "$", Code: "invalid_json", Message: err.Error()}}
	}
	if parsed == nil || !isJSONObject(parsed) {
		return []dconfig.Issue{{Path: "$", Code: "not_object", Message: "configuration document must be a JSON object"}}
	}
	if v, ok := s.validators[domain]; ok {
		return v(document)
	}
	return nil
}

func isValidDomain(d dconfig.Domain) bool {
	switch d {
	case dconfig.DomainHierarchySchema, dconfig.DomainEntityType, dconfig.DomainBoardType,
		dconfig.DomainWorkflow, dconfig.DomainTaskType, dconfig.DomainAutomation,
		dconfig.DomainPolicy, dconfig.DomainNaming, dconfig.DomainTemplate, dconfig.DomainView:
		return true
	}
	return false
}

// mergeJSON merges parent and child documents: top-level object keys merge;
// keyed arrays (elements with "key") merge by key; scalars/other arrays are
// replaced by the child value.
func mergeJSON(parent, child json.RawMessage) json.RawMessage {
	var pv, cv map[string]any
	_ = json.Unmarshal(parent, &pv)
	if err := json.Unmarshal(child, &cv); err != nil {
		return child
	}
	if pv == nil {
		return child
	}
	for k, v := range cv {
		old := pv[k]
		pv[k] = mergeValue(old, v)
	}
	out, err := json.Marshal(pv)
	if err != nil {
		return child
	}
	return out
}

func mergeValue(oldVal, newVal any) any {
	om, okOld := oldVal.(map[string]any)
	nm, okNew := newVal.(map[string]any)
	if okOld && okNew {
		for k, v := range nm {
			om[k] = mergeValue(om[k], v)
		}
		return om
	}
	oa, okOldA := oldVal.([]any)
	na, okNewA := newVal.([]any)
	if okOldA && okNewA && len(oa) > 0 && len(na) > 0 && isKeyed(oa) && isKeyed(na) {
		index := map[string]int{}
		for i, item := range oa {
			if k, ok := itemKey(item); ok {
				index[k] = i
			}
		}
		for _, item := range na {
			if k, ok := itemKey(item); ok {
				if i, exists := index[k]; exists {
					oa[i] = mergeValue(oa[i], item)
				} else {
					oa = append(oa, item)
					index[k] = len(oa) - 1
				}
			} else {
				oa = append(oa, item)
			}
		}
		return oa
	}
	return newVal
}

func isKeyed(arr []any) bool {
	if len(arr) == 0 {
		return false
	}
	m, ok := arr[0].(map[string]any)
	if !ok {
		return false
	}
	_, ok = m["key"]
	return ok
}

func itemKey(item any) (string, bool) {
	m, ok := item.(map[string]any)
	if !ok {
		return "", false
	}
	k, ok := m["key"].(string)
	return k, ok
}

func isJSONObject(v any) bool {
	_, ok := v.(map[string]any)
	return ok
}

func diffValue(path string, a, b any, out *[]DiffEntry) {
	if a == nil && b == nil {
		return
	}
	if a == nil {
		*out = append(*out, DiffEntry{Path: path, Change: "added", After: b})
		return
	}
	if b == nil {
		*out = append(*out, DiffEntry{Path: path, Change: "removed", Before: a})
		return
	}
	am, aMap := a.(map[string]any)
	bm, bMap := b.(map[string]any)
	if aMap && bMap {
		for k, bv := range bm {
			childPath := joinPath(path, k)
			av, exists := am[k]
			if !exists {
				*out = append(*out, DiffEntry{Path: childPath, Change: "added", After: bv})
				continue
			}
			diffValue(childPath, av, bv, out)
		}
		for k, av := range am {
			if _, exists := bm[k]; !exists {
				*out = append(*out, DiffEntry{Path: joinPath(path, k), Change: "removed", Before: av})
			}
		}
		return
	}
	if fmtAny(a) != fmtAny(b) {
		*out = append(*out, DiffEntry{Path: path, Change: "changed", Before: a, After: b})
	}
}

func joinPath(base, child string) string {
	if base == "" || base == "$" {
		return child
	}
	return strings.Join([]string{base, child}, ".")
}

func fmtAny(v any) string {
	switch t := v.(type) {
	case nil:
		return "null"
	case string:
		return t
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprintf("%v", t)
	}
}

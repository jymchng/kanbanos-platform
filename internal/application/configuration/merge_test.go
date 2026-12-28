package configuration_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	appconfig "github.com/kanbanos/platform/internal/application/configuration"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// fakeConfigRepo is an in-memory implementation of configuration.Repository
// used to exercise the configuration engine without a database.
type fakeConfigRepo struct {
	defs     map[string]*dconfig.Definition
	defOrder []string                      // insertion order (deterministic listing)
	versions map[string][]*dconfig.Version // definitionID -> ordered versions
	failCAS  bool                          // force PublishVersionCAS to report failure
	nextID   int
}

func newFakeConfigRepo() *fakeConfigRepo {
	return &fakeConfigRepo{
		defs:     map[string]*dconfig.Definition{},
		versions: map[string][]*dconfig.Version{},
	}
}

func (*fakeConfigRepo) InTx(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

func (f *fakeConfigRepo) CreateDefinition(_ context.Context, def *dconfig.Definition) error {
	for _, stored := range f.defs { // like the database
		if stored.Domain == def.Domain && stored.Key == def.Key {
			if len(f.versions[stored.ID]) > 0 {
				return apperrors.Conflict("configuration key already exists in this tenant")
			}
			def.ID = stored.ID
		}
	}
	if _, exists := f.defs[def.ID]; !exists {
		f.defOrder = append(f.defOrder, def.ID)
	}
	cp := *def
	f.defs[def.ID] = &cp
	return nil
}
func (f *fakeConfigRepo) GetDefinition(_ context.Context, _, definitionID string) (*dconfig.Definition, error) {
	def, ok := f.defs[definitionID]
	if !ok {
		return nil, apperrors.NotFound("definition %q not found", definitionID)
	}
	cp := *def
	return &cp, nil
}
func (f *fakeConfigRepo) GetDefinitionByKey(_ context.Context, _ string, domain dconfig.Domain, key string) (*dconfig.Definition, error) {
	for _, def := range f.defs {
		if def.Domain == domain && def.Key == key {
			cp := *def
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("definition %s/%s not found", domain, key)
}
func (f *fakeConfigRepo) ListDefinitions(_ context.Context, _ string, domain *dconfig.Domain, _ *string, _ pagination.PageRequest) ([]dconfig.Definition, int64, error) {
	var out []dconfig.Definition
	for _, id := range f.defOrder {
		def := f.defs[id]
		if domain == nil || def.Domain == *domain {
			out = append(out, *def)
		}
	}
	return out, int64(len(out)), nil
}
func (f *fakeConfigRepo) UpdateDefinition(_ context.Context, def *dconfig.Definition) error {
	cp := *def
	f.defs[def.ID] = &cp
	return nil
}
func (f *fakeConfigRepo) CreateVersion(_ context.Context, v *dconfig.Version) error {
	cp := *v
	f.versions[v.DefinitionID] = append(f.versions[v.DefinitionID], &cp)
	return nil
}
func (f *fakeConfigRepo) GetVersion(_ context.Context, _, definitionID string, version int) (*dconfig.Version, error) {
	for _, v := range f.versions[definitionID] {
		if v.Version == version {
			cp := *v
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("version %d not found", version)
}
func (f *fakeConfigRepo) LatestVersion(_ context.Context, _, definitionID string) (*dconfig.Version, error) {
	list := f.versions[definitionID]
	if len(list) == 0 {
		return nil, apperrors.NotFound("no versions for %q", definitionID)
	}
	latest := list[0]
	for _, v := range list {
		if v.Version > latest.Version {
			latest = v
		}
	}
	cp := *latest
	return &cp, nil
}
func (f *fakeConfigRepo) DraftVersion(_ context.Context, _, definitionID string) (*dconfig.Version, error) {
	for _, v := range f.versions[definitionID] {
		if v.Status == dconfig.VersionDraft {
			cp := *v
			return &cp, nil
		}
	}
	return nil, nil
}
func (f *fakeConfigRepo) PublishedVersion(_ context.Context, _, definitionID string) (*dconfig.Version, error) {
	for _, v := range f.versions[definitionID] {
		if v.Status == dconfig.VersionPublished {
			cp := *v
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("no published version for %q", definitionID)
}
func (f *fakeConfigRepo) ListVersions(_ context.Context, _, definitionID string) ([]dconfig.Version, error) {
	out := []dconfig.Version{}
	for _, v := range f.versions[definitionID] {
		out = append(out, *v)
	}
	return out, nil
}
func (f *fakeConfigRepo) UpdateVersionDocument(_ context.Context, _, versionID string, document json.RawMessage) error {
	for _, list := range f.versions {
		for _, v := range list {
			if v.ID == versionID {
				if v.Status != dconfig.VersionDraft {
					return apperrors.Conflict("version %d is published and immutable", v.Version)
				}
				v.Document = document
				return nil
			}
		}
	}
	return apperrors.NotFound("version %q not found", versionID)
}
func (f *fakeConfigRepo) PublishVersionCAS(_ context.Context, _, versionID, publishedBy string) (bool, error) {
	if f.failCAS {
		return false, nil
	}
	for _, list := range f.versions {
		for _, v := range list {
			if v.ID == versionID {
				if v.Status != dconfig.VersionDraft {
					return false, nil
				}
				v.Status = dconfig.VersionPublished
				v.PublishedBy = publishedBy
				return true, nil
			}
		}
	}
	return false, nil
}
func (f *fakeConfigRepo) SetDefinitionStatus(_ context.Context, _, definitionID string, status dconfig.DefinitionStatus) error {
	if def, ok := f.defs[definitionID]; ok {
		def.Status = status
	}
	return nil
}

func draftInput(domain dconfig.Domain, key, name string, doc json.RawMessage) appconfig.CreateDraftInput {
	return appconfig.CreateDraftInput{Domain: domain, Key: key, Name: name, Document: doc}
}

func TestCreateDraftHappyPath(t *testing.T) {
	repo := newFakeConfigRepo()
	svc := appconfig.NewService(repo, policytest.New(nil))
	def, err := svc.CreateDraft(context.Background(), "t1", "alice",
		draftInput(dconfig.DomainWorkflow, "software_dev", "Software Dev", json.RawMessage(`{"name":"Software Dev"}`)))
	if err != nil {
		t.Fatalf("CreateDraft failed: %v", err)
	}
	if def.LatestVersion != 1 || def.Status != dconfig.DefinitionDraft {
		t.Errorf("unexpected definition state: %+v", def)
	}
	if def.ScopeType != dconfig.ScopeTenant {
		t.Errorf("default scope should be tenant, got %q", def.ScopeType)
	}
	v, err := repo.LatestVersion(context.Background(), "t1", def.ID)
	if err != nil || v.Status != dconfig.VersionDraft || v.Version != 1 {
		t.Errorf("expected draft version 1, got %+v err=%v", v, err)
	}
}

func TestCreateDraftValidationFailures(t *testing.T) {
	repo := newFakeConfigRepo()
	svc := appconfig.NewService(repo, policytest.New(nil))
	ctx := context.Background()

	good := json.RawMessage(`{"name":"ok"}`)

	// Seed one definition for duplicate-key checks.
	if _, err := svc.CreateDraft(ctx, "t1", "alice", draftInput(dconfig.DomainWorkflow, "taken", "Taken", good)); err != nil {
		t.Fatalf("seed CreateDraft failed: %v", err)
	}

	cases := []struct {
		name    string
		in      appconfig.CreateDraftInput
		code    apperrors.Code
		message string
	}{
		{
			"unknown domain",
			draftInput("no_such_domain", "k1", "K", good),
			apperrors.CodeValidation, "unknown configuration domain",
		},
		{
			"invalid key",
			draftInput(dconfig.DomainWorkflow, "Not A Key", "K", good),
			apperrors.CodeValidation, "snake_case",
		},
		{
			"missing name",
			appconfig.CreateDraftInput{Domain: dconfig.DomainWorkflow, Key: "k2", Document: good},
			apperrors.CodeValidation, "name is required",
		},
		{
			"empty document",
			draftInput(dconfig.DomainWorkflow, "k3", "K", nil),
			apperrors.CodeValidation, "document is required",
		},
		{
			"duplicate key",
			draftInput(dconfig.DomainWorkflow, "taken", "K", good),
			apperrors.CodeConflict, "already exists",
		},
		{
			"unknown parent key",
			func() appconfig.CreateDraftInput {
				in := draftInput(dconfig.DomainWorkflow, "k4", "K", good)
				in.ParentKey = "ghost"
				return in
			}(),
			apperrors.CodeValidation, "parent configuration",
		},
		{
			"document is not a JSON object",
			draftInput(dconfig.DomainWorkflow, "k5", "K", json.RawMessage(`[1,2,3]`)),
			apperrors.CodeConfigurationInvalid, "not_object",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.CreateDraft(ctx, "t1", "alice", tc.in)
			if !apperrors.Is(err, tc.code) {
				t.Fatalf("expected %s error, got %v", tc.code, err)
			}
			if !strings.Contains(err.Error(), tc.message) {
				t.Errorf("error %q should contain %q", err.Error(), tc.message)
			}
		})
	}
}

func TestCreateDraftRunsRegisteredValidator(t *testing.T) {
	repo := newFakeConfigRepo()
	svc := appconfig.NewService(repo, policytest.New(nil))
	svc.RegisterValidator(dconfig.DomainWorkflow, func(document json.RawMessage) []dconfig.Issue {
		return []dconfig.Issue{{Path: "$.states", Code: "required", Message: "at least one state"}}
	})
	_, err := svc.CreateDraft(context.Background(), "t1", "alice",
		draftInput(dconfig.DomainWorkflow, "wf", "WF", json.RawMessage(`{"name":"WF"}`)))
	if !apperrors.Is(err, apperrors.CodeConfigurationInvalid) {
		t.Fatalf("expected configuration_invalid from registered validator, got %v", err)
	}
	if !strings.Contains(err.Error(), "$.states") {
		t.Errorf("error should surface the issue path, got %v", err)
	}
}

func TestPublishLifecycleAndImmutability(t *testing.T) {
	repo := newFakeConfigRepo()
	svc := appconfig.NewService(repo, policytest.New(nil))
	ctx := context.Background()
	def, err := svc.CreateDraft(ctx, "t1", "alice",
		draftInput(dconfig.DomainNaming, "naming_rules", "Naming", json.RawMessage(`{"prefix":"ACME"}`)))
	if err != nil {
		t.Fatalf("CreateDraft failed: %v", err)
	}

	pub, err := svc.Publish(ctx, "t1", "alice", def.ID, "first release")
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if pub.Status != dconfig.VersionPublished || pub.PublishedBy != "alice" || pub.PublishedAt == nil {
		t.Errorf("unexpected published version: %+v", pub)
	}
	if pub.ChangeSummary != "first release" {
		t.Errorf("change summary not applied: %q", pub.ChangeSummary)
	}

	// No draft remains -> second publish conflicts.
	_, err = svc.Publish(ctx, "t1", "alice", def.ID, "again")
	if !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("expected conflict for republish without draft, got %v", err)
	}

	// New draft of a published definition -> publish -> immutability of the
	// old document holds (published version untouched).
	v2, err := svc.UpdateDraft(ctx, "t1", "alice", def.ID, json.RawMessage(`{"prefix":"ACME2"}`), "bump")
	if err != nil {
		t.Fatalf("UpdateDraft after publish failed: %v", err)
	}
	if v2.Version != 2 || v2.Status != dconfig.VersionDraft {
		t.Fatalf("expected new draft version 2, got %+v", v2)
	}
	old, err := svc.GetVersion(ctx, "t1", def.ID, 1)
	if err != nil {
		t.Fatalf("GetVersion(1) failed: %v", err)
	}
	if old.Status != dconfig.VersionPublished || string(old.Document) != `{"prefix":"ACME"}` {
		t.Fatalf("published version 1 mutated: %+v", old)
	}

	// CAS failure (concurrent publication) surfaces as a conflict.
	repo.failCAS = true
	_, err = svc.Publish(ctx, "t1", "alice", def.ID, "racing")
	if !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("expected conflict when PublishVersionCAS fails, got %v", err)
	}
}

func TestGetEffectiveInheritanceMerge(t *testing.T) {
	repo := newFakeConfigRepo()
	svc := appconfig.NewService(repo, policytest.New(nil))
	ctx := context.Background()

	parent, err := svc.CreateDraft(ctx, "t1", "alice", appconfig.CreateDraftInput{
		Domain: dconfig.DomainWorkflow, Key: "base_flow", Name: "Base Flow",
		Document: json.RawMessage(`{
                        "name": "Base Flow",
                        "common": {"timeout": 30, "retries": 1},
                        "states": [{"key": "open", "label": "Open"}, {"key": "closed", "label": "Closed"}],
                        "plain_list": [1, 2]
                }`),
	})
	if err != nil {
		t.Fatalf("CreateDraft parent failed: %v", err)
	}

	child, err := svc.CreateDraft(ctx, "t1", "alice", appconfig.CreateDraftInput{
		Domain: dconfig.DomainWorkflow, Key: "team_flow", Name: "Team Flow", ParentKey: "base_flow",
		Document: json.RawMessage(`{
                        "name": "Team Flow",
                        "common": {"retries": 5},
                        "states": [{"key": "open", "label": "Open (team)"}, {"key": "blocked", "label": "Blocked"}],
                        "plain_list": [9]
                }`),
	})
	if err != nil {
		t.Fatalf("CreateDraft child failed: %v", err)
	}

	effective, chain, err := svc.GetEffective(ctx, "t1", child.ID)
	if err != nil {
		t.Fatalf("GetEffective failed: %v", err)
	}
	if len(chain) != 2 {
		t.Fatalf("expected 2 chain entries (child, parent), got %v", chain)
	}
	if !strings.Contains(chain[0], "team_flow") || !strings.Contains(chain[1], "base_flow") {
		t.Errorf("chain should list child then parent: %v", chain)
	}

	var doc map[string]any
	if err := json.Unmarshal(effective.Document, &doc); err != nil {
		t.Fatalf("unmarshal effective document: %v", err)
	}

	// Scalar in child wins; untouched sibling key from parent survives.
	common, _ := doc["common"].(map[string]any)
	if common == nil || common["retries"] != float64(5) || common["timeout"] != float64(30) {
		t.Errorf("object merge semantics broken: %v", doc["common"])
	}
	// Keyed arrays merge by "key"; child overrides the parent entry, new keys append.
	states, _ := doc["states"].([]any)
	if len(states) != 3 {
		t.Fatalf("keyed array merge expected 3 states, got %d: %v", len(states), doc["states"])
	}
	open := map[string]any{}
	blocked := map[string]any{}
	for _, s := range states {
		m := s.(map[string]any)
		switch m["key"] {
		case "open":
			open = m
		case "blocked":
			blocked = m
		}
	}
	if open["label"] != "Open (team)" {
		t.Errorf("child override lost: %v", open)
	}
	if len(blocked) == 0 {
		t.Errorf("child-added state missing: %v", states)
	}
	// Non-keyed arrays are replaced by the child.
	if plain, _ := doc["plain_list"].([]any); len(plain) != 1 || plain[0] != float64(9) {
		t.Errorf("non-keyed array should be replaced by child: %v", doc["plain_list"])
	}

	// Effective document for a parent without ancestors is its own document.
	parentEffective, parentChain, err := svc.GetEffective(ctx, "t1", parent.ID)
	if err != nil || len(parentChain) != 1 {
		t.Fatalf("parent GetEffective chain = %v err=%v", parentChain, err)
	}
	if !strings.Contains(string(parentEffective.Document), "Base Flow") {
		t.Errorf("parent effective document mismatch: %s", parentEffective.Document)
	}
}

func TestGetEffectiveRejectsInheritanceCycle(t *testing.T) {
	repo := newFakeConfigRepo()
	svc := appconfig.NewService(repo, policytest.New(nil))
	ctx := context.Background()
	doc := json.RawMessage(`{"name":"x"}`)
	a, err := svc.CreateDraft(ctx, "t1", "alice", draftInput(dconfig.DomainTemplate, "tpl_a", "A", doc))
	if err != nil {
		t.Fatalf("create A: %v", err)
	}
	b, err := svc.CreateDraft(ctx, "t1", "alice", draftInput(dconfig.DomainTemplate, "tpl_b", "B", doc))
	if err != nil {
		t.Fatalf("create B: %v", err)
	}
	// Wire the cycle directly through the fake repository.
	repo.defs[a.ID].ParentID = &b.ID
	repo.defs[b.ID].ParentID = &a.ID

	_, _, err = svc.GetEffective(ctx, "t1", a.ID)
	if !apperrors.Is(err, apperrors.CodeConfigurationInvalid) {
		t.Fatalf("expected configuration_invalid for circular inheritance, got %v", err)
	}
	if !strings.Contains(err.Error(), "circular") {
		t.Errorf("error should mention circularity: %v", err)
	}
}

func TestCompareVersionsDiff(t *testing.T) {
	repo := newFakeConfigRepo()
	svc := appconfig.NewService(repo, policytest.New(nil))
	ctx := context.Background()
	def, err := svc.CreateDraft(ctx, "t1", "alice", appconfig.CreateDraftInput{
		Domain: dconfig.DomainWorkflow, Key: "flow", Name: "Flow",
		Document: json.RawMessage(`{"name":"Flow","count":1,"legacy":"x"}`),
	})
	if err != nil {
		t.Fatalf("CreateDraft: %v", err)
	}
	if _, err := svc.Publish(ctx, "t1", "alice", def.ID, ""); err != nil {
		t.Fatalf("Publish v1: %v", err)
	}
	if _, err := svc.UpdateDraft(ctx, "t1", "alice", def.ID, json.RawMessage(`{"name":"Flow v2","count":1,"extra":true}`), ""); err != nil {
		t.Fatalf("UpdateDraft v2: %v", err)
	}

	entries, err := svc.CompareVersions(ctx, "t1", def.ID, 1, 2)
	if err != nil {
		t.Fatalf("CompareVersions failed: %v", err)
	}
	byPath := map[string]appconfig.DiffEntry{}
	for _, e := range entries {
		byPath[e.Path] = e
	}
	if e, ok := byPath["name"]; !ok || e.Change != "changed" {
		t.Errorf("expected changed entry for name, got %v", entries)
	}
	if e, ok := byPath["legacy"]; !ok || e.Change != "removed" {
		t.Errorf("expected removed entry for legacy, got %v", entries)
	}
	if e, ok := byPath["extra"]; !ok || e.Change != "added" {
		t.Errorf("expected added entry for extra, got %v", entries)
	}
	if _, ok := byPath["count"]; ok {
		t.Errorf("unchanged key must not appear in diff: %v", entries)
	}
	// Entries sorted by path.
	for i := 1; i < len(entries); i++ {
		if entries[i-1].Path > entries[i].Path {
			t.Fatalf("diff entries not sorted by path: %v", entries)
		}
	}
	// Identical versions yield an empty (non-nil) diff.
	same, err := svc.CompareVersions(ctx, "t1", def.ID, 2, 2)
	if err != nil || len(same) != 0 {
		t.Fatalf("identical versions must diff to empty, got %v err=%v", same, err)
	}
}

func TestExportImportRoundtrip(t *testing.T) {
	repo := newFakeConfigRepo()
	svc := appconfig.NewService(repo, policytest.New(nil))
	ctx := context.Background()

	parent, err := svc.CreateDraft(ctx, "t1", "alice", draftInput(dconfig.DomainWorkflow, "base_flow", "Base", json.RawMessage(`{"name":"Base"}`)))
	if err != nil {
		t.Fatalf("CreateDraft base: %v", err)
	}
	if _, err := svc.Publish(ctx, "t1", "alice", parent.ID, ""); err != nil {
		t.Fatalf("Publish base: %v", err)
	}
	child, err := svc.CreateDraft(ctx, "t1", "alice", appconfig.CreateDraftInput{
		Domain: dconfig.DomainWorkflow, Key: "team_flow", Name: "Team", ParentKey: "base_flow",
		Document: json.RawMessage(`{"name":"Team"}`),
	})
	if err != nil {
		t.Fatalf("CreateDraft child: %v", err)
	}

	packed, err := svc.Export(ctx, "t1", []dconfig.Domain{dconfig.DomainWorkflow})
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	if packed.Format != "kanbanos.config/v1" {
		t.Fatalf("export format = %q", packed.Format)
	}
	if len(packed.Definitions) != 2 {
		t.Fatalf("expected 2 exported definitions, got %d", len(packed.Definitions))
	}
	var childExport *dconfig.ExportedDefinition
	for i := range packed.Definitions {
		if packed.Definitions[i].Key == "team_flow" {
			childExport = &packed.Definitions[i]
		}
	}
	if childExport == nil || childExport.ParentKey != "base_flow" {
		t.Fatalf("child export missing parent key reference: %+v", childExport)
	}
	if childExport.Versions[0].Version != child.LatestVersion {
		t.Errorf("exported version should match latest version")
	}

	// Import into a fresh tenant: parents first, both created.
	fresh := newFakeConfigRepo()
	created, skipped, err := appconfig.NewService(fresh, policytest.New(nil)).Import(ctx, "t2", "bob", packed)
	if err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	if created != 2 || skipped != 0 {
		t.Fatalf("import created=%d skipped=%d, want 2/0", created, skipped)
	}
	importedChild, err := fresh.GetDefinitionByKey(ctx, "t2", dconfig.DomainWorkflow, "team_flow")
	if err != nil {
		t.Fatalf("imported child not found: %v", err)
	}
	if importedChild.ParentID == nil {
		t.Fatalf("imported child lost its parent linkage")
	}
	importedParent, err := fresh.GetDefinition(ctx, "t2", *importedChild.ParentID)
	if err != nil || importedParent.Key != "base_flow" {
		t.Fatalf("parent linkage broken: %v %v", importedParent, err)
	}

	// Re-importing skips existing keys.
	created2, skipped2, err := appconfig.NewService(fresh, policytest.New(nil)).Import(ctx, "t2", "bob", packed)
	if err != nil {
		t.Fatalf("re-import failed: %v", err)
	}
	if created2 != 0 || skipped2 != 2 {
		t.Fatalf("re-import created=%d skipped=%d, want 0/2", created2, skipped2)
	}
}

func TestImportRejectsUnknownFormat(t *testing.T) {
	repo := newFakeConfigRepo()
	svc := appconfig.NewService(repo, policytest.New(nil))
	_, _, err := svc.Import(context.Background(), "t1", "alice", &dconfig.ImportDocument{Format: "other/v9"})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error for unknown format, got %v", err)
	}
}

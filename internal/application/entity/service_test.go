package entity

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/application/policy/policytest"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"

	dentity "github.com/kanbanos/platform/internal/domain/entity"
)

// fakeRepo is an in-memory Repository for service tests.
type fakeRepo struct {
	types    map[string]*dentity.EntityTypeDefinition
	entities map[string]*dentity.Entity
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		types:    map[string]*dentity.EntityTypeDefinition{},
		entities: map[string]*dentity.Entity{},
	}
}

func (r *fakeRepo) UpsertType(_ context.Context, t *dentity.EntityTypeDefinition) error {
	cp := *t
	r.types[t.Key] = &cp
	return nil
}

func (r *fakeRepo) GetType(_ context.Context, _, key string) (*dentity.EntityTypeDefinition, error) {
	t, ok := r.types[key]
	if !ok {
		return nil, apperrors.NotFound("entity type %q not found", key)
	}
	cp := *t
	return &cp, nil
}

func (r *fakeRepo) ListTypes(_ context.Context, _ string, _ pagination.PageRequest) ([]dentity.EntityTypeDefinition, int64, error) {
	out := make([]dentity.EntityTypeDefinition, 0, len(r.types))
	for _, t := range r.types {
		out = append(out, *t)
	}
	return out, int64(len(out)), nil
}

func (r *fakeRepo) CreateEntity(_ context.Context, e *dentity.Entity) error {
	cp := *e
	r.entities[e.ID] = &cp
	return nil
}

// NodeWorkspace puts every node in the workspace "" these tests create in.
func (r *fakeRepo) NodeWorkspace(context.Context, string, string) (string, error) { return "", nil }

func (r *fakeRepo) GetEntity(_ context.Context, _, entityID string) (*dentity.Entity, error) {
	e, ok := r.entities[entityID]
	if !ok {
		return nil, apperrors.NotFound("entity %q not found", entityID)
	}
	cp := *e
	return &cp, nil
}

func (r *fakeRepo) UpdateEntity(_ context.Context, e *dentity.Entity) error {
	cp := *e
	r.entities[e.ID] = &cp
	return nil
}

func (r *fakeRepo) ArchiveEntity(_ context.Context, _, _ string, _ time.Time) error { return nil }
func (r *fakeRepo) RestoreEntity(_ context.Context, _, _ string) error              { return nil }

func (r *fakeRepo) ListEntities(_ context.Context, _ string, _ Filter, _ pagination.PageRequest) ([]dentity.Entity, int64, error) {
	out := make([]dentity.Entity, 0, len(r.entities))
	for _, e := range r.entities {
		out = append(out, *e)
	}
	return out, int64(len(out)), nil
}

func (r *fakeRepo) CreateRelationship(_ context.Context, _ *dentity.RelationshipInstance) error {
	return nil
}
func (r *fakeRepo) ListRelationships(_ context.Context, _, _ string) ([]dentity.RelationshipInstance, error) {
	return nil, nil
}
func (r *fakeRepo) GetRelationship(_ context.Context, _, relID string) (*dentity.RelationshipInstance, error) {
	return &dentity.RelationshipInstance{ID: relID, SourceID: "e1", TargetID: "e2"}, nil
}
func (r *fakeRepo) DeleteRelationship(_ context.Context, _, _ string) error { return nil }

func testContext() context.Context {
	return appctx.WithIdentity(context.Background(), appctx.IdentityContext{
		ID: "a1000000-0000-4000-8000-000000000001", TenantID: "a0000000-0000-4000-8000-000000000001",
	})
}

func orderSchema() []dentity.AttributeDefinition {
	return []dentity.AttributeDefinition{
		{Key: "price", Type: dentity.TypeDecimal},
		{Key: "qty", Type: dentity.TypeInteger},
		{Key: "subtotal", Type: dentity.TypeFormula, Expression: `price * qty`},
		{Key: "total", Type: dentity.TypeFormula, Expression: `subtotal + 5`},
	}
}

func TestUpsertTypeValidatesFormulasAndExposesDependencies(t *testing.T) {
	repo := newFakeRepo()
	svc := NewService(repo, policytest.AllowAll{})
	got, err := svc.UpsertType(testContext(), EntityTypeInput{Key: "order", Name: "Order", Attributes: orderSchema()})
	if err != nil {
		t.Fatalf("UpsertType: %v", err)
	}
	if len(got.Attributes[3].DependsOn) != 1 || got.Attributes[3].DependsOn[0] != "subtotal" {
		t.Errorf("total depends_on = %v, want [subtotal]", got.Attributes[3].DependsOn)
	}
	// The computed field is not persisted...
	if repo.types["order"].Attributes[3].DependsOn != nil {
		t.Errorf("depends_on must not be persisted: %v", repo.types["order"].Attributes[3].DependsOn)
	}
	// ...but is exposed on reads.
	stored, err := svc.GetType(testContext(), "a0000000-0000-4000-8000-000000000001", "order")
	if err != nil {
		t.Fatalf("GetType: %v", err)
	}
	if stored.Attributes[3].DependsOn == nil {
		t.Error("GetType should expose computed dependencies")
	}
}

func TestUpsertTypeRejectsFormulaCycle(t *testing.T) {
	svc := NewService(newFakeRepo(), policytest.AllowAll{})
	_, err := svc.UpsertType(testContext(), EntityTypeInput{Key: "order", Name: "Order", Attributes: []dentity.AttributeDefinition{
		{Key: "alpha", Type: dentity.TypeFormula, Expression: `beta`},
		{Key: "beta", Type: dentity.TypeFormula, Expression: `alpha`},
	}})
	if err == nil {
		t.Fatal("expected a cycle validation error")
	}
	if !apperrors.Is(err, apperrors.CodeValidation) || !strings.Contains(err.Error(), "cycle") {
		t.Errorf("error = %v, want validation cycle", err)
	}
}

func TestCreateEntityComputesFormulas(t *testing.T) {
	svc := NewService(newFakeRepo(), policytest.AllowAll{})
	if _, err := svc.UpsertType(testContext(), EntityTypeInput{Key: "order", Name: "Order", Attributes: orderSchema()}); err != nil {
		t.Fatal(err)
	}
	e, err := svc.CreateEntity(testContext(), EntityInput{
		TypeKey: "order", Title: "Order 1",
		Attributes: json.RawMessage(`{"price":10,"qty":3,"subtotal":999}`),
	})
	if err != nil {
		t.Fatalf("CreateEntity: %v", err)
	}
	attrs := map[string]any{}
	if err := json.Unmarshal(e.Attributes, &attrs); err != nil {
		t.Fatal(err)
	}
	if attrs["subtotal"] != float64(30) {
		t.Errorf("subtotal = %v, want 30 (client value must be overwritten)", attrs["subtotal"])
	}
	if attrs["total"] != float64(35) {
		t.Errorf("total = %v, want 35", attrs["total"])
	}
}

func TestGetAndListRecomputeFormulas(t *testing.T) {
	repo := newFakeRepo()
	svc := NewService(repo, policytest.AllowAll{})
	if _, err := svc.UpsertType(testContext(), EntityTypeInput{Key: "order", Name: "Order", Attributes: orderSchema()}); err != nil {
		t.Fatal(err)
	}
	e, err := svc.CreateEntity(testContext(), EntityInput{
		TypeKey: "order", Title: "Order 1", Attributes: json.RawMessage(`{"price":10,"qty":2}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a stale persisted value written before the formula changed.
	stale := *repo.entities[e.ID]
	stale.Attributes = json.RawMessage(`{"price":10,"qty":2,"subtotal":1,"total":1}`)
	repo.entities[e.ID] = &stale

	got, err := svc.Get(testContext(), "a0000000-0000-4000-8000-000000000001", e.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	attrs := map[string]any{}
	_ = json.Unmarshal(got.Attributes, &attrs)
	if attrs["subtotal"] != float64(20) || attrs["total"] != float64(25) {
		t.Errorf("Get attributes = %v, want subtotal 20 total 25", attrs)
	}

	page, err := svc.List(testContext(), "a0000000-0000-4000-8000-000000000001", Filter{}, pagination.PageRequest{})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	attrs = map[string]any{}
	_ = json.Unmarshal(page.Items[0].Attributes, &attrs)
	if attrs["subtotal"] != float64(20) || attrs["total"] != float64(25) {
		t.Errorf("List attributes = %v, want subtotal 20 total 25", attrs)
	}
}

func TestValidateTypeDocumentReportsFormulaProblems(t *testing.T) {
	doc := json.RawMessage(`{"key":"order","name":"Order","attributes":[
		{"key":"alpha","label":"A","type":"formula","expression":"beta"},
		{"key":"beta","label":"B","type":"formula","expression":"alpha"}]}`)
	issues := ValidateTypeDocument(doc)
	if len(issues) != 1 {
		t.Fatalf("issues = %v, want 1", issues)
	}
	if issues[0].Path != "$.attributes" || !strings.Contains(issues[0].Message, "cycle") {
		t.Errorf("issue = %+v, want a cycle at $.attributes", issues[0])
	}

	valid := json.RawMessage(`{"key":"order","name":"Order","attributes":[
		{"key":"price","label":"Price","type":"decimal"},
		{"key":"total","label":"Total","type":"formula","expression":"price * 2"}]}`)
	if issues := ValidateTypeDocument(valid); len(issues) != 0 {
		t.Errorf("valid document issues = %v, want none", issues)
	}
}

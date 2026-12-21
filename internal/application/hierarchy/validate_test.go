package hierarchy_test

import (
	"encoding/json"
	"strings"
	"testing"

	apphierarchy "github.com/kanbanos/platform/internal/application/hierarchy"
	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
)

// engineeringOrgDocument mirrors the seeded acme engineering_org schema:
// Federation > Organization > Department > Team > Project > Board.
func engineeringOrgDocument() dhierarchy.SchemaDocument {
	types := []dhierarchy.NodeTypeSpec{
		{Key: "federation", Label: "Federation", LabelPlural: "Federations", IsContainer: true},
		{Key: "organization", Label: "Organization", LabelPlural: "Organizations", IsContainer: true},
		{Key: "department", Label: "Department", LabelPlural: "Departments", IsContainer: true},
		{Key: "team", Label: "Team", LabelPlural: "Teams", IsContainer: true},
		{Key: "project", Label: "Project", LabelPlural: "Projects", IsContainer: true},
		{Key: "board", Label: "Board", LabelPlural: "Boards", IsBoard: true},
	}
	rels := make([]dhierarchy.RelationshipSpec, 0, len(types)-1)
	for i := 0; i < len(types)-1; i++ {
		rels = append(rels, dhierarchy.RelationshipSpec{Parent: types[i].Key, Child: types[i+1].Key})
	}
	return dhierarchy.SchemaDocument{
		Name:          "Engineering Organization",
		Description:   "Federation to Board structure",
		NodeTypes:     types,
		Relationships: rels,
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return raw
}

func hasIssue(issues []dconfig.Issue, path, code string) bool {
	for _, is := range issues {
		if is.Path == path && is.Code == code {
			return true
		}
	}
	return false
}

func issuesWithCode(issues []dconfig.Issue, code string) []dconfig.Issue {
	var out []dconfig.Issue
	for _, is := range issues {
		if is.Code == code {
			out = append(out, is)
		}
	}
	return out
}

func TestValidateSchemaDocumentValidEngineeringOrg(t *testing.T) {
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, engineeringOrgDocument()))
	if len(issues) != 0 {
		t.Fatalf("valid engineering-org document produced issues: %v", issues)
	}
}

func TestValidateSchemaDocumentInvalidJSON(t *testing.T) {
	issues := apphierarchy.ValidateSchemaDocument(json.RawMessage("not-json"))
	if len(issues) != 1 || issues[0].Code != "invalid_json" {
		t.Fatalf("expected invalid_json issue, got %v", issues)
	}
}

func TestValidateSchemaDocumentMissingName(t *testing.T) {
	doc := engineeringOrgDocument()
	doc.Name = "   "
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.name", "required") {
		t.Fatalf("expected required issue for missing name, got %v", issues)
	}
}

func TestValidateSchemaDocumentZeroNodeTypes(t *testing.T) {
	doc := dhierarchy.SchemaDocument{Name: "Empty"}
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.node_types", "required") {
		t.Fatalf("expected required issue for zero node types, got %v", issues)
	}
}

func TestValidateSchemaDocumentDuplicateNodeTypeKey(t *testing.T) {
	doc := engineeringOrgDocument()
	doc.NodeTypes = append(doc.NodeTypes, dhierarchy.NodeTypeSpec{Key: "team", Label: "Team"})
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc))
	dups := issuesWithCode(issues, "duplicate")
	if len(dups) != 1 {
		t.Fatalf("expected one duplicate issue, got %v", issues)
	}
	if !strings.Contains(dups[0].Path, "node_types") || !strings.Contains(dups[0].Path, ".key") {
		t.Errorf("duplicate path should point at node_types[i].key, got %q", dups[0].Path)
	}
	if !strings.Contains(dups[0].Message, "team") {
		t.Errorf("message should name the duplicated key, got %q", dups[0].Message)
	}
}

func TestValidateSchemaDocumentInvalidNodeTypeKey(t *testing.T) {
	doc := engineeringOrgDocument()
	doc.NodeTypes[0].Key = "Federation"
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.node_types[0].key", "invalid_key") {
		t.Fatalf("expected invalid_key issue, got %v", issues)
	}
}

func TestValidateSchemaDocumentUnknownRelationshipType(t *testing.T) {
	doc := engineeringOrgDocument()
	doc.Relationships = append(doc.Relationships, dhierarchy.RelationshipSpec{Parent: "ghost", Child: "team"})
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.relationships[5].parent", "unknown_reference") {
		t.Fatalf("expected unknown_reference for unknown parent type, got %v", issues)
	}

	doc2 := engineeringOrgDocument()
	doc2.Relationships = append(doc2.Relationships, dhierarchy.RelationshipSpec{Parent: "team", Child: "ghost"})
	issues2 := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc2))
	if !hasIssue(issues2, "$.relationships[5].child", "unknown_reference") {
		t.Fatalf("expected unknown_reference for unknown child type, got %v", issues2)
	}
}

func TestValidateSchemaDocumentSelfReference(t *testing.T) {
	doc := engineeringOrgDocument()
	doc.Relationships = append(doc.Relationships, dhierarchy.RelationshipSpec{Parent: "team", Child: "team"})
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.relationships[5]", "self_reference") {
		t.Fatalf("expected self_reference issue, got %v", issues)
	}
}

func TestValidateSchemaDocumentCycle(t *testing.T) {
	doc := engineeringOrgDocument()
	// a -> b -> a: organization becomes a parent of federation again.
	doc.Relationships = append(doc.Relationships, dhierarchy.RelationshipSpec{Parent: "organization", Child: "federation"})
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.relationships", "cycle") {
		t.Fatalf("expected cycle issue, got %v", issues)
	}
	if n := len(issuesWithCode(issues, "cycle")); n != 1 {
		t.Fatalf("cycle should be reported once, got %d", n)
	}
}

func TestValidateSchemaDocumentLongerCycle(t *testing.T) {
	doc := engineeringOrgDocument()
	// board -> project -> team -> board forms a 3-hop cycle.
	doc.Relationships = append(doc.Relationships,
		dhierarchy.RelationshipSpec{Parent: "board", Child: "project"})
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc))
	// board->project and project->team and team->project... team is already
	// a child of department; adding board->project closes the existing
	// project->board edge into a cycle.
	if !hasIssue(issues, "$.relationships", "cycle") {
		t.Fatalf("expected cycle issue for longer cycle, got %v", issues)
	}
}

func TestValidateSchemaDocumentBoardContainerConflict(t *testing.T) {
	doc := engineeringOrgDocument()
	doc.NodeTypes[5].IsContainer = true // board already is_board
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc))
	if !hasIssue(issues, "$.node_types[5]", "invalid") {
		t.Fatalf("expected invalid issue for board+container conflict, got %v", issues)
	}
	if !strings.Contains(issuesWithCode(issues, "invalid")[0].Message, "container") {
		t.Errorf("message should mention container, got %q", issues[0].Message)
	}
}

func TestValidateSchemaDocumentNoHardcodedNodeTypes(t *testing.T) {
	// Anti-pattern 34.1: no fixed hierarchy level enum. A completely custom
	// vocabulary must validate.
	doc := dhierarchy.SchemaDocument{
		Name: "Lab",
		NodeTypes: []dhierarchy.NodeTypeSpec{
			{Key: "laboratory", Label: "Laboratory", IsContainer: true},
			{Key: "experiment", Label: "Experiment", IsContainer: true},
			{Key: "dataset", Label: "Dataset"},
		},
		Relationships: []dhierarchy.RelationshipSpec{
			{Parent: "laboratory", Child: "experiment"},
			{Parent: "experiment", Child: "dataset"},
		},
	}
	issues := apphierarchy.ValidateSchemaDocument(mustJSON(t, doc))
	if len(issues) != 0 {
		t.Fatalf("custom node vocabulary must validate cleanly, got %v", issues)
	}
}

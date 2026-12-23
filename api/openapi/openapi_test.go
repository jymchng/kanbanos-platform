package openapi

import (
	"os"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestSpecificationParses keeps api/openapi/openapi.yaml loadable. A stray
// brace or an unquoted flow scalar must fail here, in the normal Go test job,
// instead of in a docs tool or SDK generator later.
func TestSpecificationParses(t *testing.T) {
	raw, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse spec: %v", err)
	}
	if doc["openapi"] == nil {
		t.Error("missing openapi version")
	}
	if paths, ok := doc["paths"].(map[string]any); !ok || len(paths) == 0 {
		t.Error("missing or empty paths")
	}

	// Round-trip: whatever parses must also re-encode and parse again.
	encoded, err := yaml.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	var again map[string]any
	if err := yaml.Unmarshal(encoded, &again); err != nil {
		t.Fatalf("re-parse spec: %v", err)
	}
	if len(again) != len(doc) {
		t.Errorf("round-trip changed top-level keys: %d != %d", len(again), len(doc))
	}
}

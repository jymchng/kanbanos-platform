package workflow_test

import (
	"encoding/json"
	"testing"

	appworkflow "github.com/kanbanos/platform/internal/application/workflow"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
)

func TestValidateDefinitionDocumentTransitionRules(t *testing.T) {
	cases := []struct {
		name, transition, path, code string
	}{
		{"valid", `"required_permissions":["approve"],"rules":[
			{"effect":"allow","type":"role","values":["lead"]},{"effect":"allow","type":"capability","values":["review"]},
			{"effect":"deny","type":"assignee"},{"effect":"deny","type":"reporter"}]`, "", ""},
		{"empty", `"rules":[]`, "", ""},
		{"unknown type", `"rules":[{"effect":"deny","type":"assignee"},{"effect":"deny","type":"team"}]`, "$.transitions[0].rules[1]", "invalid_rule"},
		{"missing type", `"rules":[{"effect":"deny"}]`, "$.transitions[0].rules[0]", "invalid_rule"},
		{"unknown effect", `"rules":[{"effect":"Deny","type":"assignee"}]`, "$.transitions[0].rules[0]", "invalid_rule"},
		{"missing effect", `"rules":[{"type":"assignee"}]`, "$.transitions[0].rules[0]", "invalid_rule"},
		{"role without values", `"rules":[{"effect":"allow","type":"role","value":"lead"}]`, "$.transitions[0].rules[0]", "invalid_rule"},
		{"blank capability", `"rules":[{"effect":"allow","type":"capability","values":[" "]}]`, "$.transitions[0].rules[0]", "invalid_rule"},
		{"padded role", `"rules":[{"effect":"deny","type":"role","values":["guest "]}]`, "$.transitions[0].rules[0]", "invalid_rule"},
		{"assignee with values", `"rules":[{"effect":"allow","type":"assignee","values":["u1"]}]`, "$.transitions[0].rules[0]", "invalid_rule"},
		{"rules not a list", `"rules":{"effect":"allow"}`, "$", "invalid_json"},
		{"blank permission", `"required_permissions":[""]`, "$.transitions[0].required_permissions[0]", "required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			issues := appworkflow.ValidateDefinitionDocument(json.RawMessage(`{"name":"W","initial_state":"a",
				"states":[{"key":"a","is_initial":true},{"key":"b"}],
				"transitions":[{"key":"go","from":"a","to":"b",` + tc.transition + `}]}`))
			if tc.code == "" {
				if len(issues) != 0 {
					t.Fatalf("issues = %v, want none", issues)
				}
				return
			}
			if len(issues) != 1 || issues[0].Path != tc.path || issues[0].Code != tc.code {
				t.Fatalf("issues = %v, want one %s at %s", issues, tc.code, tc.path)
			}
		})
	}
}

// Publication stores the decoded document again, so rules must survive the
// round trip, and a document without rules must not gain the key.
func TestTransitionRulesRoundTrip(t *testing.T) {
	in := `{"effect":"allow","type":"role","values":["lead"]}`
	var tr dworkflow.Transition
	if err := json.Unmarshal([]byte(`{"key":"go","rules":[`+in+`]}`), &tr); err != nil {
		t.Fatal(err)
	}
	if out, _ := json.Marshal(tr.Rules[0]); string(out) != in {
		t.Fatalf("round trip = %s", out)
	}
	out, _ := json.Marshal(dworkflow.Transition{Key: "go"})
	var keys map[string]any
	_ = json.Unmarshal(out, &keys)
	if _, ok := keys["rules"]; ok {
		t.Fatalf("a transition without rules serializes them: %s", out)
	}
}

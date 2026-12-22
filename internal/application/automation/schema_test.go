package automation_test

import (
	"reflect"
	"strings"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	appid "github.com/kanbanos/platform/internal/shared/id"
)

func TestRoutingRuleSchemaMatchesModel(t *testing.T) {
	schema := appautomation.RoutingRuleSchema()
	if schema["type"] != "array" {
		t.Fatalf("root type = %v, want array", schema["type"])
	}
	items := schema["items"].(map[string]any)
	properties := items["properties"].(map[string]any)

	modelFields := map[string]bool{}
	typ := reflect.TypeOf(dautomation.AlertRoute{})
	for i := 0; i < typ.NumField(); i++ {
		tag := typ.Field(i).Tag.Get("json")
		name := strings.Split(tag, ",")[0]
		if name != "" && name != "-" {
			modelFields[name] = true
		}
	}
	if len(properties) != len(modelFields) {
		t.Errorf("schema has %d properties, model has %d: %v vs %v", len(properties), len(modelFields), properties, modelFields)
	}
	for name := range modelFields {
		prop, ok := properties[name].(map[string]any)
		if !ok {
			t.Errorf("schema is missing model field %q", name)
			continue
		}
		if prop["description"] == "" || prop["description"] == nil {
			t.Errorf("field %q has no hint/description", name)
		}
	}

	required := items["required"].([]string)
	if len(required) != 1 || required[0] != "recipients" {
		t.Errorf("required = %v, want [recipients]", required)
	}
	recipients := properties["recipients"].(map[string]any)
	itemsProp := recipients["items"].(map[string]any)
	if itemsProp["pattern"] != appid.UUIDPattern {
		t.Errorf("recipient pattern = %v, want the shared UUID pattern", itemsProp["pattern"])
	}
	if !strings.Contains(schema["x-invariant"].(string), "catch-all") {
		t.Errorf("x-invariant = %v, want the catch-all invariant", schema["x-invariant"])
	}
}

package openapi

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appboard "github.com/kanbanos/platform/internal/application/board"
	appfeatureflag "github.com/kanbanos/platform/internal/application/featureflag"
	apptask "github.com/kanbanos/platform/internal/application/task"
	danalytics "github.com/kanbanos/platform/internal/domain/analytics"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dtask "github.com/kanbanos/platform/internal/domain/task"
)

// responseSchemas are only returned by the server, so their required list must
// be exactly the fields that are always present (no omitempty).
var responseSchemas = map[string]any{
	"AnalyticsReport":             danalytics.Report{},
	"AutomationAlert":             dautomation.AlertHistory{},
	"AutomationAlertState":        dautomation.AlertState{},
	"AutomationRoutingAudit":      dautomation.RoutingAudit{},
	"AutomationRoutingSimulation": dautomation.RoutingSimulation{},
	"AutomationRoutingSnapshot":   dautomation.RoutingSnapshot{},
	"AutomationRoutingWarning":    dautomation.RoutingWarning{},
	"AutomationRun":               dautomation.Run{},
	"AutomationStaleMatch":        appautomation.StaleMatch{},
	"AutomationStalePreview":      appautomation.StalePreview{},
	"AutomationWIPMatch":          appautomation.WIPMatch{},
	"AutomationWIPPreview":        appautomation.WIPPreview{},
	"AutomationWIPTrigger":        dautomation.WIPTriggerConfig{},
	"BoardTransferAction":         dboard.TransferAction{},
	"BoardTransferResult":         dboard.TransferResult{},
	"BoardTransferVersion":        dboard.TransferVersionInfo{},
	"CardTemplate":                dtask.CardTemplate{},
	"CardTiming":                  danalytics.CardTiming{},
	"Component":                   dtask.Component{},
	"FeatureFlag":                 appfeatureflag.View{},
	"Milestone":                   dtask.Milestone{},
	"ReleaseNotes":                dtask.ReleaseNotes{},
	"SavedView":                   dboard.SavedView{},
	"TriageBatch":                 apptask.TriageBatch{},
	"TriageItemResult":            apptask.TriageItemResult{},
	"Version":                     dtask.Version{},
}

// requestSchemas are accepted by the server, some of them in both directions.
// What a client must send is decided by validation code, not by the tags.
var requestSchemas = map[string]any{
	"AutomationAlertRoute":      dautomation.AlertRoute{},
	"AutomationAlertTask":       dautomation.AlertTaskContext{},
	"AutomationExecutionPolicy": dautomation.ExecutionPolicy{},
	"BoardExport":               dboard.BoardExport{},
	"BoardImportInput":          appboard.ImportInput{},
	"BoardTransferDocument":     dboard.TransferDocument{},
	"CardTemplateInput":         dtask.CardTemplateInput{},
	"FeatureFlagInput":          appfeatureflag.Input{},
	"MilestoneInput":            apptask.MilestoneInput{},
	"SavedViewExport":           dboard.SavedViewExport{},
	"SavedViewUpdate":           appboard.UpdateViewInput{},
	"TriageInput":               apptask.TriageInput{},
}

// checkFields compares a schema's properties, and those of schemas written
// inline inside it, with the JSON tags of a Go type.
func checkFields(schema map[string]any, goType reflect.Type, exactRequired bool, path string) []string {
	for goType.Kind() == reflect.Pointer || goType.Kind() == reflect.Slice {
		goType = goType.Elem()
	}
	if items, ok := schema["items"].(map[string]any); ok {
		return checkFields(items, goType, exactRequired, path+"[]")
	}
	properties, ok := schema["properties"].(map[string]any)
	if !ok || goType.Kind() != reflect.Struct {
		return nil // a $ref, a scalar or a free-form object
	}
	var problems, fields, always []string
	for i := range goType.NumField() {
		field := goType.Field(i)
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			continue
		}
		fields = append(fields, name)
		if !strings.Contains(options, "omitempty") {
			always = append(always, name)
		}
		if property, ok := properties[name].(map[string]any); ok {
			problems = append(problems, checkFields(property, field.Type, exactRequired, path+"."+name)...)
		} else {
			problems = append(problems, path+"."+name+": in "+goType.String()+" but not in the schema")
		}
	}
	for name := range properties {
		if !slices.Contains(fields, name) {
			problems = append(problems, path+"."+name+": in the schema but not in "+goType.String())
		}
	}
	var required []string
	for _, name := range asList(schema["required"]) {
		required = append(required, name.(string))
	}
	for _, name := range fields {
		if exactRequired && slices.Contains(required, name) != slices.Contains(always, name) {
			problems = append(problems, path+"."+name+": required must mean \"no omitempty\"")
		}
	}
	slices.Sort(problems)
	return problems
}

func asList(value any) []any {
	list, _ := value.([]any)
	return list
}

func TestSchemaFieldsMatchGoTypes(t *testing.T) {
	doc := loadSpec(t)
	for exact, schemas := range map[bool]map[string]any{true: responseSchemas, false: requestSchemas} {
		for name, value := range schemas {
			raw, found := resolveRef(doc, "#/components/schemas/"+name)
			schema, ok := raw.(map[string]any)
			if !found || !ok {
				t.Errorf("schema %s is missing", name)
				continue
			}
			for _, problem := range checkFields(schema, reflect.TypeOf(value), exact, name) {
				t.Error(problem)
			}
		}
	}
}

func TestCheckFieldsReportsDrift(t *testing.T) {
	type inner struct {
		Key string `json:"key"`
	}
	type sample struct {
		ID    string  `json:"id"`
		Note  string  `json:"note,omitempty"`
		Items []inner `json:"items"`
	}
	schema := map[string]any{
		"required": []any{"note", "items"},
		"properties": map[string]any{
			"id":    map[string]any{"type": "string"},
			"notes": map[string]any{"type": "string"},
			"items": map[string]any{"items": map[string]any{"properties": map[string]any{"label": map[string]any{}}}},
		},
	}
	got := checkFields(schema, reflect.TypeOf(sample{}), true, "S")
	want := []string{
		`S.id: required must mean "no omitempty"`,
		`S.items[].key: in openapi.inner but not in the schema`,
		`S.items[].key: required must mean "no omitempty"`,
		`S.items[].label: in the schema but not in openapi.inner`,
		`S.note: in openapi.sample but not in the schema`,
		`S.note: required must mean "no omitempty"`,
		`S.notes: in the schema but not in openapi.sample`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems = %q\nwant %q", got, want)
	}
}

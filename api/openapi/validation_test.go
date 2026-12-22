package openapi

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

var httpMethods = []string{"get", "post", "put", "patch", "delete", "head", "options", "trace"}

func loadSpec(t *testing.T) map[string]any {
	t.Helper()
	raw, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatalf("read spec: %v", err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse spec: %v", err)
	}
	return doc
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func childPath(parent, key string) string {
	plain := key != "" && strings.IndexFunc(key, func(r rune) bool {
		return !(r == '_' || r == '-' || r == '.' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	}) == -1
	if plain {
		return parent + "." + key
	}
	return fmt.Sprintf("%s[%q]", parent, key)
}

// resolveRef resolves a local JSON pointer ("#/…") inside the document.
func resolveRef(doc map[string]any, ref string) (any, bool) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, false
	}
	var current any = doc
	for _, raw := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
		part := strings.ReplaceAll(strings.ReplaceAll(raw, "~1", "/"), "~0", "~")
		switch node := current.(type) {
		case map[string]any:
			next, ok := node[part]
			if !ok {
				return nil, false
			}
			current = next
		case []any:
			index, err := strconv.Atoi(part)
			if err != nil || index < 0 || index >= len(node) {
				return nil, false
			}
			current = node[index]
		default:
			return nil, false
		}
	}
	return current, true
}

// checkRefs walks the whole document and reports every unresolvable $ref with
// the JSON path where it was used.
func checkRefs(doc map[string]any) []string {
	var errs []string
	var walk func(value any, path string)
	walk = func(value any, path string) {
		switch node := value.(type) {
		case map[string]any:
			if ref, ok := node["$ref"].(string); ok {
				if _, found := resolveRef(doc, ref); !found {
					errs = append(errs, fmt.Sprintf("%s: $ref %q does not resolve", path, ref))
				}
			}
			for _, key := range sortedKeys(node) {
				walk(node[key], childPath(path, key))
			}
		case []any:
			for index, item := range node {
				walk(item, fmt.Sprintf("%s[%d]", path, index))
			}
		}
	}
	walk(doc, "$")
	return errs
}

// checkOperations walks every path/operation, validates the path shape and
// checks that operationIds are unique (they are optional in OpenAPI).
func checkOperations(doc map[string]any) (operations int, operationIDs int, errs []string) {
	seen := map[string]string{}
	paths, _ := doc["paths"].(map[string]any)
	for _, path := range sortedKeys(paths) {
		base := childPath("$.paths", path)
		if !strings.HasPrefix(path, "/") {
			errs = append(errs, base+": path must start with /")
		}
		item, ok := paths[path].(map[string]any)
		if !ok {
			errs = append(errs, base+": path item must be an object")
			continue
		}
		if ref, ok := item["$ref"].(string); ok {
			resolved, found := resolveRef(doc, ref)
			if !found {
				continue // checkRefs reports it
			}
			if mapped, ok := resolved.(map[string]any); ok {
				item = mapped
			}
		}
		for _, method := range httpMethods {
			rawOp, ok := item[method]
			if !ok {
				continue
			}
			operations++
			opBase := base + "." + method
			op, ok := rawOp.(map[string]any)
			if !ok {
				errs = append(errs, opBase+": operation must be an object")
				continue
			}
			id, ok := op["operationId"].(string)
			if !ok || id == "" {
				continue
			}
			operationIDs++
			if previous, duplicate := seen[id]; duplicate {
				errs = append(errs, fmt.Sprintf("%s: operationId %q is already used by %s", opBase, id, previous))
			} else {
				seen[id] = opBase
			}
		}
	}
	return operations, operationIDs, errs
}

func asObject(doc map[string]any, raw any) (map[string]any, bool) {
	object, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	if ref, ok := object["$ref"].(string); ok {
		resolved, found := resolveRef(doc, ref)
		if !found {
			return nil, false
		}
		object, ok = resolved.(map[string]any)
		return object, ok
	}
	return object, true
}

// validateExamples checks request/response media-type examples against their
// schema. Returns how many examples were validated.
func validateExamples(doc map[string]any) (int, []string) {
	var errs []string
	checked := 0
	paths, _ := doc["paths"].(map[string]any)
	for _, path := range sortedKeys(paths) {
		item, ok := paths[path].(map[string]any)
		if !ok {
			continue
		}
		// Path items may be a $ref; resolve it so their examples are not skipped.
		if ref, ok := item["$ref"].(string); ok {
			resolved, found := resolveRef(doc, ref)
			if !found {
				continue // checkRefs reports it
			}
			if mapped, ok := resolved.(map[string]any); ok {
				item = mapped
			}
		}
		for _, method := range httpMethods {
			rawOp, ok := item[method]
			if !ok {
				continue
			}
			op, ok := rawOp.(map[string]any)
			if !ok {
				continue
			}
			base := childPath("$.paths", path) + "." + method
			if body, ok := op["requestBody"]; ok {
				checked += validateContent(doc, body, base+".requestBody", &errs)
			}
			responses, _ := op["responses"].(map[string]any)
			for _, code := range sortedKeys(responses) {
				checked += validateContent(doc, responses[code], base+".responses"+fmt.Sprintf("[%q]", code), &errs)
			}
		}
	}
	return checked, errs
}

func validateContent(doc map[string]any, raw any, path string, errs *[]string) int {
	object, ok := asObject(doc, raw)
	if !ok {
		return 0
	}
	content, ok := object["content"].(map[string]any)
	if !ok {
		return 0
	}
	checked := 0
	for _, media := range sortedKeys(content) {
		mediaType, ok := content[media].(map[string]any)
		if !ok {
			continue
		}
		schema := mediaType["schema"]
		if schema == nil {
			continue
		}
		base := childPath(childPath(path, "content"), media)
		if example, ok := mediaType["example"]; ok {
			checked++
			validateValue(doc, schema, example, base+".example", errs)
		}
		if examples, ok := mediaType["examples"].(map[string]any); ok {
			for _, name := range sortedKeys(examples) {
				entry, ok := asObject(doc, examples[name])
				if !ok {
					continue
				}
				value, ok := entry["value"]
				if !ok {
					continue
				}
				checked++
				validateValue(doc, schema, value, base+".examples"+fmt.Sprintf("[%q]", name)+".value", errs)
			}
		}
	}
	return checked
}

func containsValue(list []any, value any) bool {
	for _, item := range list {
		if sameJSON(item, value) {
			return true
		}
	}
	return false
}

func sameJSON(a, b any) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

func isNumber(value any) bool {
	switch value.(type) {
	case int, int64, uint64, float64:
		return true
	}
	return false
}

func isInteger(value any) bool {
	switch number := value.(type) {
	case int, int64, uint64:
		return true
	case float64:
		return number == math.Trunc(number)
	}
	return false
}

func validAgainst(doc map[string]any, schema any, value any) bool {
	var errs []string
	validateValue(doc, schema, value, "$", &errs)
	return len(errs) == 0
}

// validateValue is a deliberately small JSON Schema subset covering the
// keywords the OpenAPI document uses. It reports the precise JSON path.
func validateValue(doc map[string]any, schema any, value any, path string, errs *[]string) {
	schemaMap, ok := schema.(map[string]any)
	if !ok || schemaMap == nil {
		return
	}
	if ref, ok := schemaMap["$ref"].(string); ok {
		resolved, found := resolveRef(doc, ref)
		if !found {
			*errs = append(*errs, fmt.Sprintf("%s: cannot resolve schema %q", path, ref))
			return
		}
		validateValue(doc, resolved, value, path, errs)
		return
	}
	if value == nil {
		if schemaMap["nullable"] == true {
			return
		}
		if _, hasType := schemaMap["type"]; hasType {
			*errs = append(*errs, path+": null is not allowed")
		}
		return
	}
	if enum, ok := schemaMap["enum"].([]any); ok && !containsValue(enum, value) {
		*errs = append(*errs, fmt.Sprintf("%s: %v is not one of the allowed values", path, value))
	}
	if allOf, ok := schemaMap["allOf"].([]any); ok {
		for _, sub := range allOf {
			validateValue(doc, sub, value, path, errs)
		}
	}
	if anyOf, ok := schemaMap["anyOf"].([]any); ok {
		matched := false
		for _, sub := range anyOf {
			if validAgainst(doc, sub, value) {
				matched = true
				break
			}
		}
		if !matched {
			*errs = append(*errs, path+": matches none of the anyOf schemas")
		}
	}
	if oneOf, ok := schemaMap["oneOf"].([]any); ok {
		matches := 0
		for _, sub := range oneOf {
			if validAgainst(doc, sub, value) {
				matches++
			}
		}
		if matches != 1 {
			*errs = append(*errs, fmt.Sprintf("%s: matches %d oneOf schemas, want exactly 1", path, matches))
		}
	}

	switch schemaMap["type"] {
	case "object":
		object, ok := value.(map[string]any)
		if !ok {
			*errs = append(*errs, fmt.Sprintf("%s: %T is not an object", path, value))
			return
		}
		if required, ok := schemaMap["required"].([]any); ok {
			for _, raw := range required {
				name, _ := raw.(string)
				if _, present := object[name]; !present {
					*errs = append(*errs, childPath(path, name)+": required property is missing")
				}
			}
		}
		properties, _ := schemaMap["properties"].(map[string]any)
		for _, name := range sortedKeys(properties) {
			if property, present := object[name]; present {
				validateValue(doc, properties[name], property, childPath(path, name), errs)
			}
		}
		if additional, ok := schemaMap["additionalProperties"].(bool); ok && !additional {
			for _, name := range sortedKeys(object) {
				if _, defined := properties[name]; !defined {
					*errs = append(*errs, childPath(path, name)+": additional property is not allowed")
				}
			}
		}
	case "array":
		array, ok := value.([]any)
		if !ok {
			*errs = append(*errs, fmt.Sprintf("%s: %T is not an array", path, value))
			return
		}
		if items, ok := schemaMap["items"]; ok {
			for index, item := range array {
				validateValue(doc, items, item, fmt.Sprintf("%s[%d]", path, index), errs)
			}
		}
	case "string":
		if _, ok := value.(string); !ok {
			*errs = append(*errs, fmt.Sprintf("%s: %T is not a string", path, value))
		}
	case "integer":
		if !isInteger(value) {
			*errs = append(*errs, fmt.Sprintf("%s: %v is not an integer", path, value))
		}
	case "number":
		if !isNumber(value) {
			*errs = append(*errs, fmt.Sprintf("%s: %v is not a number", path, value))
		}
	case "boolean":
		if _, ok := value.(bool); !ok {
			*errs = append(*errs, fmt.Sprintf("%s: %T is not a boolean", path, value))
		}
	}
}

// The example check covers media-type-level `example` and `examples[].value`
// only. `schema.example` and parameter examples are out of scope by design.
func TestSpecificationOperationsRefsAndExamples(t *testing.T) {
	doc := loadSpec(t)
	if errs := checkRefs(doc); len(errs) > 0 {
		t.Errorf("unresolved $refs:\n%s", strings.Join(errs, "\n"))
	}
	operations, operationIDs, opErrs := checkOperations(doc)
	if len(opErrs) > 0 {
		t.Errorf("operation errors:\n%s", strings.Join(opErrs, "\n"))
	}
	checked, exampleErrs := validateExamples(doc)
	if len(exampleErrs) > 0 {
		t.Errorf("example errors:\n%s", strings.Join(exampleErrs, "\n"))
	}
	if operations == 0 {
		t.Fatal("no operations found")
	}
	if checked == 0 {
		t.Fatal("no examples were validated")
	}
	paths, _ := doc["paths"].(map[string]any)
	t.Logf(
		"%d paths, %d operations (%d operationIds), %d examples validated",
		len(paths), operations, operationIDs, checked,
	)
}

func TestUnresolvedRefIsReportedWithPath(t *testing.T) {
	doc := loadSpec(t)
	paths, _ := doc["paths"].(map[string]any)
	for _, path := range sortedKeys(paths) {
		item, _ := paths[path].(map[string]any)
		for _, method := range httpMethods {
			op, ok := item[method].(map[string]any)
			if !ok {
				continue
			}
			op["responses"] = map[string]any{"200": map[string]any{"$ref": "#/components/responses/DoesNotExist"}}
			errs := checkRefs(doc)
			if len(errs) == 0 {
				t.Fatal("expected an unresolved ref error")
			}
			if !strings.Contains(errs[0], "DoesNotExist") || !strings.Contains(errs[0], path) {
				t.Fatalf("error lacks the ref or the JSON path: %s", errs[0])
			}
			return
		}
	}
	t.Fatal("no operation found to break")
}

func TestInvalidExampleIsReportedWithJSONPath(t *testing.T) {
	doc := map[string]any{
		"paths": map[string]any{
			"/x": map[string]any{
				"get": map[string]any{
					"responses": map[string]any{
						"200": map[string]any{
							"content": map[string]any{
								"application/json": map[string]any{
									"schema": map[string]any{
										"type":     "object",
										"required": []any{"id"},
										"properties": map[string]any{
											"id": map[string]any{"type": "string"},
										},
									},
									"example": map[string]any{"id": 42},
								},
							},
						},
					},
				},
			},
		},
	}

	checked, errs := validateExamples(doc)
	if checked != 1 {
		t.Fatalf("validated %d examples, want 1", checked)
	}
	want := `$.paths["/x"].get.responses["200"].content["application/json"].example.id`
	if len(errs) == 0 || !strings.Contains(errs[0], want) {
		t.Fatalf("want an error at %s, got %v", want, errs)
	}
}

func TestDuplicateOperationIdIsReportedWithBothPaths(t *testing.T) {
	doc := map[string]any{
		"paths": map[string]any{
			"/a": map[string]any{"get": map[string]any{"operationId": "listThings"}},
			"/b": map[string]any{"post": map[string]any{"operationId": "listThings"}},
		},
	}

	operations, operationIDs, errs := checkOperations(doc)

	if operations != 2 || operationIDs != 2 {
		t.Fatalf("operations=%d operationIDs=%d, want 2 and 2", operations, operationIDs)
	}
	if len(errs) != 1 {
		t.Fatalf("want one duplicate error, got %v", errs)
	}
	for _, want := range []string{`listThings`, `$.paths["/a"].get`, `$.paths["/b"].post`} {
		if !strings.Contains(errs[0], want) {
			t.Errorf("error %q does not mention %q", errs[0], want)
		}
	}
}

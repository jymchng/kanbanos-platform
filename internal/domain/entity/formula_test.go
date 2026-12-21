package entity

import (
	"strings"
	"testing"
)

func evalFormula(t *testing.T, src string, attrs map[string]any) any {
	t.Helper()
	f, err := ParseFormula(src)
	if err != nil {
		t.Fatalf("ParseFormula(%q): %v", src, err)
	}
	v, err := f.Evaluate(attrs)
	if err != nil {
		t.Fatalf("Evaluate(%q): %v", src, err)
	}
	return v
}

func TestFormulaArithmeticAndPrecedence(t *testing.T) {
	cases := []struct {
		src  string
		want any
	}{
		{"1 + 2 * 3", float64(7)},
		{"(1 + 2) * 3", float64(9)},
		{"10 / 4", float64(2.5)},
		{"10 % 4", float64(2)},
		{"-3 + 1", float64(-2)},
		{"2 * -3", float64(-6)},
	}
	for _, tc := range cases {
		if got := evalFormula(t, tc.src, nil); got != tc.want {
			t.Errorf("%q = %v, want %v", tc.src, got, tc.want)
		}
	}
}

func TestFormulaStringsBooleansAndComparisons(t *testing.T) {
	cases := []struct {
		src  string
		want any
	}{
		{`"a" + "b"`, "ab"},
		{`"n=" + 3`, "n=3"},
		{`1 < 2`, true},
		{`2 <= 2`, true},
		{`"abc" < "abd"`, true},
		{`1 == 1`, true},
		{`1 != 2`, true},
		{`null == null`, true},
		{`true and not false`, true},
		{`false or true`, true},
	}
	for _, tc := range cases {
		if got := evalFormula(t, tc.src, nil); got != tc.want {
			t.Errorf("%q = %v, want %v", tc.src, got, tc.want)
		}
	}
}

func TestFormulaShortCircuits(t *testing.T) {
	// The right operand would fail with a division by zero if evaluated.
	if got := evalFormula(t, `false and (1 / 0 > 0)`, nil); got != false {
		t.Errorf("and short-circuit = %v, want false", got)
	}
	if got := evalFormula(t, `true or (1 / 0 > 0)`, nil); got != true {
		t.Errorf("or short-circuit = %v, want true", got)
	}
	if got := evalFormula(t, `if(true, 1, 1 / 0)`, nil); got != float64(1) {
		t.Errorf("if lazy branch = %v, want 1", got)
	}
}

func TestFormulaReferencesAndFunctions(t *testing.T) {
	attrs := map[string]any{"price": float64(12.5), "qty": float64(4), "name": " Widget "}
	if got := evalFormula(t, `price * qty`, attrs); got != float64(50) {
		t.Errorf("price * qty = %v, want 50", got)
	}
	cases := []struct {
		src  string
		want any
	}{
		{`min(price, qty)`, float64(4)},
		{`max(price, qty)`, float64(12.5)},
		{`abs(-2) + ceil(1.2) + floor(1.8) + round(2.5)`, float64(8)},
		{`len(trim(name))`, float64(6)},
		{`lower(trim(name))`, "widget"},
		{`upper("ab")`, "AB"},
		{`concat("x", 1, true)`, "x1true"},
		{`coalesce(missing, "fallback")`, "fallback"},
		{`contains(name, "Wid")`, true},
		{`starts_with(trim(name), "Wid")`, true},
		{`ends_with(trim(name), "get")`, true},
		{`number("2.5") + 1`, float64(3.5)},
		{`string(2.5)`, "2.5"},
		{`bool("true")`, true},
	}
	for _, tc := range cases {
		if got := evalFormula(t, tc.src, attrs); got != tc.want {
			t.Errorf("%q = %v, want %v", tc.src, got, tc.want)
		}
	}

	f, err := ParseFormula(`price * qty + price`)
	if err != nil {
		t.Fatal(err)
	}
	refs := f.References()
	if len(refs) != 2 || refs[0] != "price" || refs[1] != "qty" {
		t.Errorf("References() = %v, want [price qty]", refs)
	}
}

func TestFormulaErrors(t *testing.T) {
	cases := []string{
		``,
		`1 +`,
		`(1 + 2`,
		`"unterminated`,
		`1 / 0`,
		`1 + true`,
		`not 1`,
		`unknown_fn(1)`,
		`min()`,
		`min("a")`,
	}
	for _, src := range cases {
		f, err := ParseFormula(src)
		if err == nil {
			_, err = f.Evaluate(nil)
		}
		if err == nil {
			t.Errorf("%q should fail", src)
		}
	}

	// Parse errors carry a position.
	if _, err := ParseFormula(`1 +`); err == nil {
		t.Fatal("expected a parse error")
	} else if !strings.Contains(err.Error(), "position") {
		t.Errorf("error %q should mention the position", err)
	}

	// Unsupported attribute value types are reported, not silently coerced.
	f, _ := ParseFormula(`obj`)
	if _, err := f.Evaluate(map[string]any{"obj": map[string]any{}}); err == nil {
		t.Error("object attribute should be rejected")
	}
}

func TestValidateAttributeFormulas(t *testing.T) {
	valid := []AttributeDefinition{
		{Key: "price", Type: TypeDecimal},
		{Key: "qty", Type: TypeInteger},
		{Key: "subtotal", Type: TypeFormula, Expression: `price * qty`},
		{Key: "tax", Type: TypeFormula, Expression: `subtotal * 0.2`},
		{Key: "total", Type: TypeFormula, Expression: `subtotal + tax`},
	}
	deps, err := ValidateAttributeFormulas(valid)
	if err != nil {
		t.Fatalf("valid schema rejected: %v", err)
	}
	if got := strings.Join(deps["total"], ","); got != "subtotal,tax" {
		t.Errorf("total dependencies = %q, want subtotal,tax", got)
	}

	cases := []struct {
		name string
		attr []AttributeDefinition
		want string
	}{
		{"unknown reference", []AttributeDefinition{
			{Key: "a", Type: TypeFormula, Expression: `missing + 1`},
		}, "unknown attribute"},
		{"self cycle", []AttributeDefinition{
			{Key: "a", Type: TypeFormula, Expression: `a + 1`},
		}, "cycle"},
		{"two-node cycle", []AttributeDefinition{
			{Key: "a", Type: TypeFormula, Expression: `b + 1`},
			{Key: "b", Type: TypeFormula, Expression: `a + 1`},
		}, "cycle"},
		{"missing expression", []AttributeDefinition{
			{Key: "a", Type: TypeFormula},
		}, "empty"},
		{"expression on non-formula", []AttributeDefinition{
			{Key: "a", Type: TypeText, Expression: `1 + 1`},
		}, "only allowed on formula"},
		{"parse error", []AttributeDefinition{
			{Key: "a", Type: TypeFormula, Expression: `1 +`},
		}, "position"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ValidateAttributeFormulas(tc.attr)
			if err == nil {
				t.Fatalf("expected an error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %q, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestEvaluateFormulasInDependencyOrder(t *testing.T) {
	schema := []AttributeDefinition{
		{Key: "price", Type: TypeDecimal},
		{Key: "qty", Type: TypeInteger},
		{Key: "total", Type: TypeFormula, Expression: `subtotal + tax`},
		{Key: "subtotal", Type: TypeFormula, Expression: `price * qty`},
		{Key: "tax", Type: TypeFormula, Expression: `round(subtotal * 0.2)`},
	}
	// "total" is declared before its dependencies and a stale client value is
	// supplied for it: evaluation must still use fresh dependency order.
	got, err := EvaluateFormulas(schema, map[string]any{
		"price":   float64(10),
		"qty":     float64(3),
		"total":   float64(-1),
		"unknown": "kept",
	})
	if err != nil {
		t.Fatalf("EvaluateFormulas: %v", err)
	}
	if got["subtotal"] != float64(30) {
		t.Errorf("subtotal = %v, want 30", got["subtotal"])
	}
	if got["tax"] != float64(6) {
		t.Errorf("tax = %v, want 6", got["tax"])
	}
	if got["total"] != float64(36) {
		t.Errorf("total = %v, want 36 (stale value must be overwritten)", got["total"])
	}
	if got["unknown"] != "kept" {
		t.Errorf("non-formula attribute was dropped: %v", got["unknown"])
	}
}

func TestEvaluateFormulasRejectsCycle(t *testing.T) {
	schema := []AttributeDefinition{
		{Key: "a", Type: TypeFormula, Expression: `b`},
		{Key: "b", Type: TypeFormula, Expression: `a`},
	}
	if _, err := EvaluateFormulas(schema, nil); err == nil {
		t.Fatal("expected a cycle error")
	}
}

func TestEvaluateFormulasReportsAttribute(t *testing.T) {
	schema := []AttributeDefinition{
		{Key: "a", Type: TypeFormula, Expression: `1 / 0`},
	}
	_, err := EvaluateFormulas(schema, nil)
	if err == nil {
		t.Fatal("expected a division by zero error")
	}
	if !strings.Contains(err.Error(), "attribute \"a\"") {
		t.Errorf("error = %q, want it to name the attribute", err)
	}
}

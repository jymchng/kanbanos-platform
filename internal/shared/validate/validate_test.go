package validate_test

import (
	"errors"
	"strings"
	"testing"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/validate"
)

func TestStableKey(t *testing.T) {
	accept := []string{
		"workflow", "task_id", "a1", "ab", "engineering_org",
		strings.Repeat("a", 64), // max length 64
		"v2_plan", "deeply_nested_key_with_numbers_42",
	}
	for _, k := range accept {
		if err := validate.StableKey("$.key", k); err != nil {
			t.Errorf("StableKey(%q) unexpected error: %v", k, err)
		}
	}

	reject := []string{
		"",                      // empty
		"a",                     // too short (pattern needs 2+ chars total)
		"Workflow",              // uppercase
		"1abc",                  // must start with a letter
		"_abc",                  // must start with a letter
		"a-b",                   // dash not allowed
		"a b",                   // space not allowed
		"key!",                  // punctuation
		strings.Repeat("a", 65), // too long
		"ключ",                  // non-ascii
	}
	for _, k := range reject {
		if err := validate.StableKey("$.key", k); err == nil {
			t.Errorf("StableKey(%q) = nil, want error", k)
		}
	}
}

func TestRequiredString(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		maxLen  int
		wantErr bool
	}{
		{"ok", "hello", 10, false},
		{"empty", "", 10, true},
		{"whitespace only", "   ", 10, true},
		{"at max boundary", "12345", 5, false},
		{"over max", "123456", 5, true},
		{"zero max means unbounded", strings.Repeat("x", 500), 0, false},
		{"no max and empty", "", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validate.RequiredString("name", tc.value, tc.maxLen)
			if tc.wantErr && err == nil {
				t.Fatalf("expected error for value %q (max %d)", tc.value, tc.maxLen)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr && !apperrors.Is(err, apperrors.CodeValidation) {
				t.Fatalf("expected validation error, got %v", err)
			}
		})
	}
}

func TestOneOf(t *testing.T) {
	if err := validate.OneOf("scope", "tenant", "tenant", "workspace", "board"); err != nil {
		t.Errorf("OneOf accepted value unexpectedly failed: %v", err)
	}
	err := validate.OneOf("scope", "galaxy", "tenant", "workspace", "board")
	if err == nil {
		t.Fatalf("OneOf with disallowed value must fail")
	}
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error, got %v", err)
	}
	if !strings.Contains(err.Error(), "galaxy") || !strings.Contains(err.Error(), "tenant, workspace, board") {
		t.Errorf("error message should name the value and the allowed set, got: %v", err)
	}
	if err := validate.OneOf("scope", "", "tenant"); err == nil {
		t.Errorf("OneOf empty value against non-empty set must fail")
	}
}

func TestMaxDepth(t *testing.T) {
	if err := validate.MaxDepth("$.conditions", 5, 5); err != nil {
		t.Errorf("MaxDepth(depth=max) unexpected error: %v", err)
	}
	if err := validate.MaxDepth("$.conditions", 0, 5); err != nil {
		t.Errorf("MaxDepth(0) unexpected error: %v", err)
	}
	err := validate.MaxDepth("$.conditions", 6, 5)
	if err == nil {
		t.Fatalf("MaxDepth(depth>max) must fail")
	}
	if !apperrors.Is(err, apperrors.CodeConfigurationInvalid) {
		t.Fatalf("expected configuration_invalid error, got %v", err)
	}
	if !strings.Contains(err.Error(), "$.conditions") || !strings.Contains(err.Error(), "5") {
		t.Errorf("error should mention path and limit, got: %v", err)
	}
}

func TestErrorsNameTheField(t *testing.T) {
	for name, err := range map[string]error{
		"required": validate.RequiredString("name", " ", 10),
		"too long": validate.RequiredString("name", "abc", 2),
		"key":      validate.StableKey("name", "Not a key"),
		"one of":   validate.OneOf("name", "c", "a", "b"),
	} {
		var appErr *apperrors.AppError
		if !errors.As(err, &appErr) || appErr.Details["field"] != "name" {
			t.Errorf("%s: %v, want details.field = name", name, err)
		}
	}
}

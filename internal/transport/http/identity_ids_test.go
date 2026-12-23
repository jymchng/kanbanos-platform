package http

import (
	"strings"
	"testing"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestParseIdentityIDs(t *testing.T) {
	a := "a1000000-0000-4000-8000-000000000001"
	b := "a1000000-0000-4000-8000-000000000002"
	ids, err := parseIdentityIDs([]string{a + "," + b, a})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if len(ids) != 2 || ids[0] != a || ids[1] != b {
		t.Errorf("ids = %v, want [%s %s]", ids, a, b)
	}

	if _, err := parseIdentityIDs([]string{"not-a-uuid"}); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Errorf("invalid id error = %v, want validation", err)
	}

	tooMany := make([]string, maxIdentityIDs+1)
	for i := range tooMany {
		// Canonical v4 UUIDs, all distinct in the last group.
		tooMany[i] = strings.Replace(a, "000000000001", pad(i), 1)
	}
	if _, err := parseIdentityIDs(tooMany); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Errorf("cap error = %v, want validation", err)
	}
}

func pad(n int) string {
	digits := "0123456789"
	s := "000000000000"
	out := []byte(s)
	value := n
	for i := len(out) - 1; i >= 0 && value > 0; i-- {
		out[i] = digits[value%10]
		value /= 10
	}
	return string(out)
}

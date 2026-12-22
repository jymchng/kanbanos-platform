package id_test

import (
	"strings"
	"testing"

	"github.com/kanbanos/platform/internal/shared/id"
)

func TestNewIDFormat(t *testing.T) {
	got := id.NewID()
	if !id.IsValid(got) {
		t.Fatalf("NewID produced %q which fails IsValid", got)
	}
	if len(got) != 36 || strings.Count(got, "-") != 4 {
		t.Fatalf("NewID %q is not canonical 8-4-4-4-12 form", got)
	}
}

func TestNewIDVersionAndVariantBits(t *testing.T) {
	// Version nibble must be 4; variant nibble must be 8, 9, a or b.
	if got := id.NewID()[14]; got != '4' {
		t.Fatalf("version nibble = %q, want '4'", got)
	}
	for i := 0; i < 100; i++ {
		switch v := id.NewID()[19]; v {
		case '8', '9', 'a', 'b':
		default:
			t.Fatalf("variant nibble = %q, want one of 8/9/a/b", v)
		}
	}
}

func TestNewIDUniqueness1000(t *testing.T) {
	seen := make(map[string]bool, 1000)
	for i := 0; i < 1000; i++ {
		got := id.NewID()
		if seen[got] {
			t.Fatalf("duplicate ID %q after %d iterations", got, i)
		}
		seen[got] = true
	}
	if len(seen) != 1000 {
		t.Fatalf("expected 1000 unique ids, got %d", len(seen))
	}
}

func TestIsValidAcceptsValidUUIDv4(t *testing.T) {
	valid := []string{
		"a2000000-0000-4000-8000-000000000001",
		"c1000000-0000-4000-8000-000000000011",
		"deadc0de-1234-4567-89ab-cdef01234567",
		"00000000-0000-4000-b000-000000000000",
	}
	for _, s := range valid {
		if !id.IsValid(s) {
			t.Errorf("IsValid(%q) = false, want true", s)
		}
	}
}

func TestIsValidRejectsMalformed(t *testing.T) {
	invalid := []string{
		"",
		"not-a-uuid",
		"a2000000-0000-4000-8000-00000000000",    // too short
		"a2000000-0000-4000-8000-0000000000011",  // too long
		"a2000000_0000_4000_8000_000000000001",   // wrong separators
		"a2000000-0000-4000-8000-000000000001:",  // trailing junk
		"A2000000-0000-4000-8000-000000000001",   // uppercase hex
		"a2000000-0000-1000-8000-000000000001",   // version 1
		"a2000000-0000-4000-c000-000000000001",   // invalid variant nibble c
		"a2000000-0000-4000-3000-000000000001",   // invalid variant nibble 3
		"a2000000000040008000000000000001",       // no dashes
		"{a2000000-0000-4000-8000-000000000001}", // braces
	}
	for _, s := range invalid {
		if id.IsValid(s) {
			t.Errorf("IsValid(%q) = true, want false", s)
		}
	}
}

func TestIsUUIDAcceptsAnyVersionAndRejectsJunk(t *testing.T) {
	valid := []string{
		"a2000000-0000-4000-8000-000000000001", // v4
		"a2000000-0000-1000-8000-000000000001", // v1
		"A2000000-0000-4000-8000-000000000001", // uppercase
	}
	for _, s := range valid {
		if !id.IsUUID(s) {
			t.Errorf("IsUUID(%q) = false, want true", s)
		}
	}
	invalid := []string{
		"",
		"not-a-uuid",
		"a2000000-0000-4000-8000-00000000000",    // too short
		"a2000000_0000_4000_8000_000000000001",   // wrong separators
		"a2000000000040008000000000000001",       // no dashes
		"{a2000000-0000-4000-8000-000000000001}", // braces
	}
	for _, s := range invalid {
		if id.IsUUID(s) {
			t.Errorf("IsUUID(%q) = true, want false", s)
		}
	}
}

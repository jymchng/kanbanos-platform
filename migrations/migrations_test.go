package migrations

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// TestVersionNumbersAreUnique guards the migrate tool's contract: it tracks
// only the numeric version in schema_migrations, so two different migrations
// sharing a number means whichever sorts second is silently skipped forever.
func TestVersionNumbersAreUnique(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read migrations dir: %v", err)
	}
	pattern := regexp.MustCompile(`^(\d+)_.*\.(up|down)\.sql$`)
	seen := map[int64]string{}
	for _, entry := range entries {
		name := entry.Name()
		match := pattern.FindStringSubmatch(name)
		if match == nil {
			continue
		}
		version, err := strconv.ParseInt(match[1], 10, 64)
		if err != nil {
			t.Errorf("%s: unparsable version: %v", name, err)
			continue
		}
		// The up/down pair of one migration legitimately shares a version.
		base := strings.TrimSuffix(strings.TrimSuffix(name, ".up.sql"), ".down.sql")
		if previous, ok := seen[version]; ok && previous != base {
			t.Errorf("migration version %d is used by both %q and %q", version, previous, base)
			continue
		}
		seen[version] = base
	}
}

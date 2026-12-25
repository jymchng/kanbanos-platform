package notification

import "testing"

func TestStorableText(t *testing.T) {
	for _, c := range []struct {
		name, in string
		limit    int
		want     string
	}{
		{"short", "héllo", 10, "héllo"},
		{"exact length", "héllo", 6, "héllo"},
		{"cut between characters", "héllo", 3, "hé"},
		{"cut inside a character", "héllo", 2, "h"},
		{"cut inside a four-byte character", "ab😀", 5, "ab"},
		{"latin-1", "re\xe7u", 10, "re\uFFFDu"},
		{"nul", "a\x00b", 10, "ab"},
		{"replacement stays within the limit", "\xe7ab", 2, ""},
		{"empty", "", 5, ""},
	} {
		if got := storableText(c.in, c.limit); got != c.want {
			t.Errorf("%s: storableText(%q, %d) = %q, want %q", c.name, c.in, c.limit, got, c.want)
		}
	}
}

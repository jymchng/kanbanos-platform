package notification

import (
	"strings"
	"unicode/utf8"
)

// storableText makes text from outside (a receiver's response, a server's
// error, a long comment) safe for a PostgreSQL text column, which rejects
// invalid UTF-8 and NUL, and cuts it to at most limit bytes without splitting
// a character.
func storableText(s string, limit int) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, string(utf8.RuneError)), "\x00", "")
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

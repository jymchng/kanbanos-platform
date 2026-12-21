package task

import (
	"regexp"
	"strings"
)

// MaxMentions caps how many @mentions one comment may resolve. It keeps a
// single comment from fanning out into an unbounded number of notifications.
const MaxMentions = 50

// mentionPattern matches @username tokens. Usernames follow the identity
// validation rule (lowercase letters, digits, dot, underscore, hyphen) but
// matching is case-insensitive here; resolution lowercases the name.
// The leading group prevents matching the local part of an email address
// such as alice@example.com.
var mentionPattern = regexp.MustCompile(`(^|[^\w@])@([A-Za-z0-9][A-Za-z0-9._-]{0,63})`)

// fencedCodePattern and inlineCodePattern strip code from a body before
// mention parsing, so `@alice` inside a code sample is not a mention.
var (
	fencedCodePattern = regexp.MustCompile("(?s)```.*?```")
	inlineCodePattern = regexp.MustCompile("`[^`\\n]*`")
)

// ParseMentions extracts unique @usernames from a comment body in first
// appearance order. Code blocks and inline code are ignored, trailing
// punctuation (for example "@alice.") is trimmed, and at most MaxMentions
// names are returned.
func ParseMentions(body string) []string {
	if body == "" {
		return nil
	}
	body = fencedCodePattern.ReplaceAllString(body, " ")
	body = inlineCodePattern.ReplaceAllString(body, " ")
	matches := mentionPattern.FindAllStringSubmatch(body, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(matches))
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		name := strings.ToLower(strings.TrimRight(m[2], "."))
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
		if len(out) == MaxMentions {
			break
		}
	}
	return out
}

// MergeMentions combines explicitly supplied identity IDs with resolved
// mention IDs, preserving order and dropping duplicates, empty values and
// the author's own identity (self-mentions never notify).
func MergeMentions(explicit, resolved []string, selfID string) []string {
	total := len(explicit) + len(resolved)
	if total == 0 {
		return nil
	}
	seen := make(map[string]bool, total)
	out := make([]string, 0, total)
	for _, list := range [][]string{explicit, resolved} {
		for _, id := range list {
			if id == "" || id == selfID || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

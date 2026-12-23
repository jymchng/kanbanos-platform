package task

import (
	"fmt"
	"strings"
	"time"

	"github.com/kanbanos/platform/internal/shared/id"
)

// QueryError is a validation error with the byte offset in the query.
type QueryError struct {
	Pos int
	Msg string
}

func (e *QueryError) Error() string { return fmt.Sprintf("query at byte %d: %s", e.Pos, e.Msg) }

// Query is the structured result of the JQL-style card query. It only carries
// allowlisted fields; values are always bound as parameters by the repository.
type Query struct {
	Filter Filter
	Sort   ListSort
	Text   string
}

type tokenKind int

const (
	tokWord tokenKind = iota
	tokString
	tokOp
	tokLParen
	tokRParen
	tokComma
	tokEOF
)

type token struct {
	kind tokenKind
	text string
	pos  int
}

func lexQuery(input string) ([]token, error) {
	var out []token
	for i := 0; i < len(input); {
		c := input[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		switch c {
		case '(':
			out = append(out, token{tokLParen, "(", i})
			i++
			continue
		case ')':
			out = append(out, token{tokRParen, ")", i})
			i++
			continue
		case ',':
			out = append(out, token{tokComma, ",", i})
			i++
			continue
		}
		if strings.ContainsRune("=!~<>", rune(c)) {
			start := i
			i++
			if i < len(input) && input[i] == '=' && (c == '!' || c == '>' || c == '<') {
				i++
			}
			out = append(out, token{tokOp, input[start:i], start})
			continue
		}
		if c == '"' || c == '\'' {
			quote := c
			start := i
			i++
			var b strings.Builder
			closed := false
			for i < len(input) {
				ch := input[i]
				if ch == '\\' && i+1 < len(input) {
					b.WriteByte(input[i+1])
					i += 2
					continue
				}
				if ch == quote {
					i++
					closed = true
					break
				}
				b.WriteByte(ch)
				i++
			}
			if !closed {
				return nil, &QueryError{Pos: start, Msg: "unterminated quoted value"}
			}
			out = append(out, token{tokString, b.String(), start})
			continue
		}
		start := i
		for i < len(input) && !strings.ContainsRune(" \t\n\r()=,!<>~", rune(input[i])) {
			i++
		}
		if start == i {
			return nil, &QueryError{Pos: i, Msg: fmt.Sprintf("unexpected character %q", input[i])}
		}
		out = append(out, token{tokWord, input[start:i], start})
	}
	out = append(out, token{tokEOF, "", len(input)})
	return out, nil
}

type queryParser struct {
	input string
	toks  []token
	at    int
	q     Query
}

func (p *queryParser) peek() token { return p.toks[p.at] }
func (p *queryParser) next() token {
	t := p.toks[p.at]
	if p.at < len(p.toks)-1 {
		p.at++
	}
	return t
}
func (p *queryParser) fail(t token, format string, args ...any) error {
	return &QueryError{Pos: t.pos, Msg: fmt.Sprintf(format, args...)}
}
func (p *queryParser) isWord(word string) bool {
	t := p.peek()
	return t.kind == tokWord && strings.EqualFold(t.text, word)
}
func (p *queryParser) acceptWord(word string) bool {
	if p.isWord(word) {
		p.next()
		return true
	}
	return false
}

// multi-value fields accept "=", "!=", IN and NOT IN.
var queryMultiFields = map[string]string{
	"state": "state", "status": "state",
	"assignee": "assignee", "assigned": "assignee",
	"tag": "tag", "tags": "tag", "label": "tag",
	"priority": "priority",
	"type":     "type",
}

// single-value fields accept one comparison.
var querySingleFields = map[string]string{
	"text": "text", "search": "text",
	"due": "due", "created": "created", "updated": "updated",
	"blocked": "blocked", "parent": "parent", "link": "link",
}

func canonicalField(name string) (string, bool) {
	lower := strings.ToLower(name)
	if f, ok := queryMultiFields[lower]; ok {
		return f, true
	}
	if f, ok := querySingleFields[lower]; ok {
		return f, true
	}
	return "", false
}

// ParseQuery parses the allowlisted JQL-style subset:
//
//	field = value | field != value | field IN (a, b) | field NOT IN (a, b)
//	text ~ "words" | due > 2026-01-01 | blocked = true | parent = <id>
//	... AND ...   [ORDER BY number|created|priority [ASC|DESC]]
//
// Date fields are day-granular: > and >= (and < and <=) resolve to the same
// bound, matching the repository's strict comparisons.
//
// OR is deliberately not part of the v1 grammar: the repository filter is a
// conjunction, and rejecting it is better than silently misreading it.
func ParseQuery(input string) (*Query, error) {
	toks, err := lexQuery(input)
	if err != nil {
		return nil, err
	}
	p := &queryParser{input: input, toks: toks}
	if p.peek().kind == tokEOF {
		return &p.q, nil
	}
	if err := p.parseConjunction(); err != nil {
		return nil, err
	}
	if p.acceptWord("ORDER") {
		if !p.acceptWord("BY") {
			return nil, p.fail(p.peek(), "expected BY after ORDER")
		}
		t := p.next()
		if t.kind != tokWord {
			return nil, p.fail(t, "expected a sort field")
		}
		switch strings.ToLower(t.text) {
		case "number":
			p.q.Sort.Field = SortNumber
		case "created", "created_at":
			p.q.Sort.Field = SortCreatedAt
		case "priority":
			p.q.Sort.Field = SortPriority
		default:
			return nil, p.fail(t, "cannot sort by %q (number, created, priority)", t.text)
		}
		p.q.Sort.Order = SortDescending
		if p.acceptWord("ASC") || p.acceptWord("ASCENDING") {
			p.q.Sort.Order = SortAscending
		} else if p.acceptWord("DESC") || p.acceptWord("DESCENDING") {
			p.q.Sort.Order = SortDescending
		}
	}
	if t := p.peek(); t.kind != tokEOF {
		return nil, p.fail(t, "unexpected %q (only AND is supported)", t.text)
	}
	return &p.q, nil
}

func (p *queryParser) parseConjunction() error {
	if err := p.parseTerm(); err != nil {
		return err
	}
	for p.acceptWord("AND") {
		if err := p.parseTerm(); err != nil {
			return err
		}
	}
	if p.isWord("OR") {
		return p.fail(p.peek(), "OR is not supported; use AND or separate queries")
	}
	return nil
}

func (p *queryParser) parseTerm() error {
	if p.peek().kind == tokLParen {
		p.next()
		if err := p.parseConjunction(); err != nil {
			return err
		}
		if t := p.next(); t.kind != tokRParen {
			return p.fail(t, "expected )")
		}
		return nil
	}
	fieldTok := p.next()
	if fieldTok.kind != tokWord {
		return p.fail(fieldTok, "expected a field name")
	}
	field, ok := canonicalField(fieldTok.text)
	if !ok {
		return p.fail(fieldTok, "unknown field %q (state, assignee, tag, priority, type, text, due, created, updated, blocked, parent, link)", fieldTok.text)
	}

	op := ""
	if p.acceptWord("NOT") {
		if !p.acceptWord("IN") {
			return p.fail(p.peek(), "expected IN after NOT")
		}
		op = "not in"
	} else if p.acceptWord("IN") {
		op = "in"
	} else {
		t := p.next()
		if t.kind != tokOp {
			return p.fail(t, "expected an operator (=, !=, ~, >, <, >=, <=, IN, NOT IN)")
		}
		op = t.text
	}

	_, multi := queryMultiFields[strings.ToLower(fieldTok.text)]
	if multi && op == "~" {
		return p.fail(fieldTok, "~ is only valid for text")
	}
	if !multi && (op == "in" || op == "not in") {
		return p.fail(fieldTok, "IN is not valid for %s", field)
	}

	var values []string
	if p.peek().kind == tokLParen {
		p.next()
		for {
			v := p.next()
			if v.kind != tokWord && v.kind != tokString {
				return p.fail(v, "expected a value")
			}
			values = append(values, v.text)
			if p.peek().kind == tokComma {
				p.next()
				continue
			}
			if t := p.next(); t.kind != tokRParen {
				return p.fail(t, "expected ) after the value list")
			}
			break
		}
	} else {
		v := p.next()
		if v.kind != tokWord && v.kind != tokString {
			return p.fail(v, "expected a value")
		}
		values = append(values, v.text)
	}
	return p.apply(field, op, values, fieldTok)
}

func (p *queryParser) apply(field, op string, values []string, at token) error {
	f := &p.q.Filter
	if _, multi := queryMultiFields[field]; multi {
		if op != "=" && op != "!=" && op != "in" && op != "not in" {
			return p.fail(at, "%s only supports =, !=, IN and NOT IN", field)
		}
		negate := op == "!=" || op == "not in"
		for _, v := range values {
			switch field {
			case "state":
				if negate {
					f.ExcludeStateKeys = append(f.ExcludeStateKeys, v)
				} else {
					f.StateKeys = append(f.StateKeys, v)
				}
			case "assignee":
				if !negate && (strings.EqualFold(v, "unassigned") || strings.EqualFold(v, "none")) {
					f.Unassigned = true
					continue
				}
				if negate {
					f.ExcludeAssigneeIDs = append(f.ExcludeAssigneeIDs, v)
				} else {
					f.AssigneeIDs = append(f.AssigneeIDs, v)
				}
			case "tag":
				if negate {
					f.ExcludeTags = append(f.ExcludeTags, v)
				} else {
					f.Tags = append(f.Tags, v)
				}
			case "priority":
				if negate {
					f.ExcludePriorities = append(f.ExcludePriorities, v)
				} else {
					f.Priorities = append(f.Priorities, v)
				}
			case "type":
				if negate {
					f.ExcludeTypeKeys = append(f.ExcludeTypeKeys, v)
				} else {
					f.TypeKeys = append(f.TypeKeys, v)
				}
			}
		}
		return nil
	}

	if len(values) != 1 {
		return p.fail(at, "%s takes exactly one value", field)
	}
	value := values[0]
	switch field {
	case "text":
		if op != "=" && op != "~" {
			return p.fail(at, "text only supports = and ~")
		}
		p.q.Filter.Search = value
		p.q.Text = value
	case "blocked":
		if op != "=" && op != "!=" {
			return p.fail(at, "blocked only supports = and !=")
		}
		switch strings.ToLower(value) {
		case "true", "yes", "1":
			v := op != "!="
			p.q.Filter.Blocked = &v
		case "false", "no", "0":
			v := op == "!="
			p.q.Filter.Blocked = &v
		default:
			return p.fail(at, "blocked must be true or false")
		}
	case "parent":
		if op != "=" {
			return p.fail(at, "parent only supports =")
		}
		if !id.IsUUID(value) {
			return p.fail(at, "parent must be a task UUID")
		}
		v := value
		p.q.Filter.ParentID = &v
	case "link":
		if op != "=" {
			return p.fail(at, "link only supports =")
		}
		if !id.IsUUID(value) {
			return p.fail(at, "link must be a task UUID")
		}
		v := value
		p.q.Filter.LinkedTaskID = &v
	case "due", "created", "updated":
		when, err := parseQueryDate(value)
		if err != nil {
			return p.fail(at, "%s: %v", field, err)
		}
		if op != ">" && op != ">=" && op != "<" && op != "<=" {
			return p.fail(at, "%s only supports >, >=, < and <=", field)
		}
		after := op == ">" || op == ">="
		switch field {
		case "created":
			if after {
				p.q.Filter.CreatedAfter = &when
			} else {
				p.q.Filter.CreatedBefore = &when
			}
		case "updated":
			if after {
				p.q.Filter.UpdatedAfter = &when
			} else {
				p.q.Filter.UpdatedBefore = &when
			}
		default:
			if after {
				p.q.Filter.DueAfter = &when
			} else {
				p.q.Filter.DueBefore = &when
			}
		}
	}
	return nil
}

func parseQueryDate(value string) (time.Time, error) {
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, value); err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("expected RFC3339 or YYYY-MM-DD")
}

// LooksStructuredQuery keeps a bare phrase ("fix login") as text search while
// sending operator-shaped input through the validating parser.
func LooksStructuredQuery(raw string) bool {
	if strings.ContainsAny(raw, "=~<>()") {
		return true
	}
	upper := strings.ToUpper(raw)
	return strings.Contains(upper, " AND ") || strings.Contains(upper, " IN ") ||
		strings.Contains(upper, "ORDER BY")
}

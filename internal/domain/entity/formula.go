package entity

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Formula attributes are declarative expressions over other attributes of
// the same entity type. They are parsed into a typed AST and interpreted by
// this file: nothing is ever eval'ed, compiled or executed as code (PRD
// anti-pattern 34.8).
//
// Grammar (lowest to highest precedence):
//
//	expr    := or
//	or      := and ("or" and)*
//	and     := not ("and" not)*
//	not     := "not" not | cmp
//	cmp     := add (("==" | "!=" | "<" | "<=" | ">" | ">=") add)?
//	add     := mul (("+" | "-") mul)*
//	mul     := unary (("*" | "/" | "%") unary)*
//	unary   := "-" unary | primary
//	primary := number | string | true | false | null
//	         | identifier | identifier "(" [expr ("," expr)*] ")"
//	         | "(" expr ")"
//
// Bare identifiers are attribute references; identifiers followed by "(" are
// calls to the whitelisted function set below.

// FormulaError is a parse or evaluation error with a byte offset into the
// expression so configuration authors can locate the problem.
type FormulaError struct {
	Pos int
	Msg string
}

func (e *FormulaError) Error() string {
	return fmt.Sprintf("formula error at position %d: %s", e.Pos, e.Msg)
}

func formulaErrorf(pos int, format string, args ...any) *FormulaError {
	return &FormulaError{Pos: pos, Msg: fmt.Sprintf(format, args...)}
}

// Formula is a parsed expression.
type Formula struct {
	source string
	root   node
}

// Source returns the original expression text.
func (f *Formula) Source() string { return f.source }

// References returns the distinct attribute keys referenced by the formula,
// in first-appearance order. Function names are not references.
func (f *Formula) References() []string {
	var refs []string
	f.root.refs(&refs)
	seen := map[string]bool{}
	out := refs[:0]
	for _, r := range refs {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// Evaluate interprets the formula against attribute values. Missing
// attributes evaluate to null; type mismatches are reported as errors.
func (f *Formula) Evaluate(attributes map[string]any) (any, error) {
	v, err := f.root.eval(attributes)
	if err != nil {
		return nil, err
	}
	return v.goValue(), nil
}

// ParseFormula parses an expression into a Formula.
func ParseFormula(source string) (*Formula, error) {
	if strings.TrimSpace(source) == "" {
		return nil, formulaErrorf(0, "expression is empty")
	}
	tokens, err := lexFormula(source)
	if err != nil {
		return nil, err
	}
	p := &parser{tokens: tokens}
	root, err := p.parseExpression()
	if err != nil {
		return nil, err
	}
	if tok := p.peek(); tok.kind != tokEOF {
		return nil, formulaErrorf(tok.pos, "unexpected token %q", tok.text)
	}
	return &Formula{source: source, root: root}, nil
}

// ValidateAttributeFormulas parses every formula attribute, checks that
// references point at declared attributes, and rejects dependency cycles.
// It returns the dependency list of each formula attribute.
func ValidateAttributeFormulas(attrs []AttributeDefinition) (map[string][]string, error) {
	defs := make(map[string]AttributeDefinition, len(attrs))
	for _, a := range attrs {
		defs[a.Key] = a
	}
	deps := map[string][]string{}
	for _, a := range attrs {
		if a.Type != TypeFormula {
			if strings.TrimSpace(a.Expression) != "" {
				return nil, fmt.Errorf("attribute %q: expression is only allowed on formula attributes", a.Key)
			}
			continue
		}
		f, err := ParseFormula(a.Expression)
		if err != nil {
			return nil, fmt.Errorf("attribute %q: %w", a.Key, err)
		}
		refs := f.References()
		for _, ref := range refs {
			if _, ok := defs[ref]; !ok {
				return nil, fmt.Errorf("attribute %q: formula references unknown attribute %q", a.Key, ref)
			}
		}
		deps[a.Key] = refs
	}

	// Depth-first cycle detection over formula-to-formula edges.
	const (
		unvisited = 0
		visiting  = 1
		done      = 2
	)
	state := map[string]int{}
	var stack []string
	var visit func(key string) error
	visit = func(key string) error {
		switch state[key] {
		case visiting:
			start := 0
			for i, k := range stack {
				if k == key {
					start = i
					break
				}
			}
			cycle := append(append([]string{}, stack[start:]...), key)
			return fmt.Errorf("formula dependency cycle: %s", strings.Join(cycle, " -> "))
		case done:
			return nil
		}
		state[key] = visiting
		stack = append(stack, key)
		for _, dep := range deps[key] {
			if defs[dep].Type == TypeFormula {
				if err := visit(dep); err != nil {
					return err
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[key] = done
		return nil
	}
	for _, a := range attrs {
		if a.Type != TypeFormula {
			continue
		}
		if err := visit(a.Key); err != nil {
			return nil, err
		}
	}
	return deps, nil
}

// EvaluateFormulas computes every formula attribute in dependency order on a
// copy of attributes and returns the merged result. Formula attributes are
// read-only: any caller-supplied value for them is replaced by the computed
// value.
func EvaluateFormulas(schema []AttributeDefinition, attributes map[string]any) (map[string]any, error) {
	out := make(map[string]any, len(attributes)+len(schema))
	for k, v := range attributes {
		out[k] = v
	}
	formulas := map[string]*Formula{}
	for _, a := range schema {
		if a.Type != TypeFormula {
			continue
		}
		f, err := ParseFormula(a.Expression)
		if err != nil {
			return nil, fmt.Errorf("attribute %q: %w", a.Key, err)
		}
		formulas[a.Key] = f
	}
	// Post-order DFS yields dependencies before dependents and reports a
	// cycle instead of looping (schemas are validated on write, but stored
	// data may predate that validation).
	visited := map[string]bool{}
	visiting := map[string]bool{}
	var order []string
	var visit func(key string) error
	visit = func(key string) error {
		if visited[key] {
			return nil
		}
		if visiting[key] {
			return fmt.Errorf("formula dependency cycle involving attribute %q", key)
		}
		visiting[key] = true
		for _, ref := range formulas[key].References() {
			if _, ok := formulas[ref]; ok {
				if err := visit(ref); err != nil {
					return err
				}
			}
		}
		delete(visiting, key)
		visited[key] = true
		order = append(order, key)
		return nil
	}
	for _, a := range schema {
		if a.Type == TypeFormula {
			if err := visit(a.Key); err != nil {
				return nil, err
			}
		}
	}
	for _, key := range order {
		v, err := formulas[key].Evaluate(out)
		if err != nil {
			return nil, fmt.Errorf("attribute %q: %w", key, err)
		}
		out[key] = v
	}
	return out, nil
}

// ---- lexer ----

type tokenKind int

const (
	tokEOF tokenKind = iota
	tokNumber
	tokString
	tokIdent
	tokOp
)

type token struct {
	kind tokenKind
	text string
	num  float64
	pos  int
}

func lexFormula(src string) ([]token, error) {
	var tokens []token
	for i := 0; i < len(src); {
		r, size := utf8.DecodeRuneInString(src[i:])
		switch {
		case unicode.IsSpace(r):
			i += size
		case r >= '0' && r <= '9':
			start := i
			for i < len(src) && (isDigit(src[i]) || src[i] == '.') {
				i++
			}
			if i < len(src) && (src[i] == 'e' || src[i] == 'E') {
				i++
				if i < len(src) && (src[i] == '+' || src[i] == '-') {
					i++
				}
				for i < len(src) && isDigit(src[i]) {
					i++
				}
			}
			text := src[start:i]
			n, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return nil, formulaErrorf(start, "invalid number %q", text)
			}
			tokens = append(tokens, token{kind: tokNumber, text: text, num: n, pos: start})
		case r == '"' || r == '\'':
			quote := byte(r)
			start := i
			i += size
			var b strings.Builder
			closed := false
			for i < len(src) {
				c := src[i]
				if c == quote {
					i++
					closed = true
					break
				}
				if c == '\\' && i+1 < len(src) {
					i++
					switch src[i] {
					case 'n':
						b.WriteByte('\n')
					case 't':
						b.WriteByte('\t')
					case 'r':
						b.WriteByte('\r')
					case '\\', '"', '\'':
						b.WriteByte(src[i])
					default:
						b.WriteByte('\\')
						b.WriteByte(src[i])
					}
					i++
					continue
				}
				b.WriteByte(c)
				i++
			}
			if !closed {
				return nil, formulaErrorf(start, "unterminated string literal")
			}
			tokens = append(tokens, token{kind: tokString, text: b.String(), pos: start})
		case isIdentStart(r):
			start := i
			for i < len(src) {
				c, sz := utf8.DecodeRuneInString(src[i:])
				if !isIdentPart(c) {
					break
				}
				i += sz
			}
			tokens = append(tokens, token{kind: tokIdent, text: src[start:i], pos: start})
		default:
			start := i
			two := ""
			if i+1 < len(src) {
				two = src[i : i+2]
			}
			switch two {
			case "==", "!=", "<=", ">=":
				tokens = append(tokens, token{kind: tokOp, text: two, pos: start})
				i += 2
				continue
			}
			switch r {
			case '+', '-', '*', '/', '%', '<', '>', '(', ')', ',':
				tokens = append(tokens, token{kind: tokOp, text: string(r), pos: start})
				i += size
			default:
				return nil, formulaErrorf(start, "unexpected character %q", r)
			}
		}
	}
	tokens = append(tokens, token{kind: tokEOF, pos: len(src)})
	return tokens, nil
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func isIdentStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r)
}

func isIdentPart(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// ---- parser ----

type parser struct {
	tokens []token
	pos    int
}

func (p *parser) peek() token { return p.tokens[p.pos] }

func (p *parser) next() token {
	t := p.tokens[p.pos]
	if t.kind != tokEOF {
		p.pos++
	}
	return t
}

func (p *parser) matchIdent(word string) bool {
	t := p.peek()
	if t.kind == tokIdent && t.text == word {
		p.pos++
		return true
	}
	return false
}

func (p *parser) matchOp(op string) bool {
	t := p.peek()
	if t.kind == tokOp && t.text == op {
		p.pos++
		return true
	}
	return false
}

func (p *parser) parseExpression() (node, error) { return p.parseOr() }

func (p *parser) parseOr() (node, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.matchIdent("or") {
		pos := p.tokens[p.pos-1].pos
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = &binaryNode{op: "or", left: left, right: right, pos: pos}
	}
	return left, nil
}

func (p *parser) parseAnd() (node, error) {
	left, err := p.parseNot()
	if err != nil {
		return nil, err
	}
	for p.matchIdent("and") {
		pos := p.tokens[p.pos-1].pos
		right, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		left = &binaryNode{op: "and", left: left, right: right, pos: pos}
	}
	return left, nil
}

func (p *parser) parseNot() (node, error) {
	if p.matchIdent("not") {
		pos := p.tokens[p.pos-1].pos
		operand, err := p.parseNot()
		if err != nil {
			return nil, err
		}
		return &unaryNode{op: "not", operand: operand, pos: pos}, nil
	}
	return p.parseComparison()
}

func (p *parser) parseComparison() (node, error) {
	left, err := p.parseAdditive()
	if err != nil {
		return nil, err
	}
	t := p.peek()
	if t.kind == tokOp {
		switch t.text {
		case "==", "!=", "<", "<=", ">", ">=":
			p.next()
			right, err := p.parseAdditive()
			if err != nil {
				return nil, err
			}
			return &binaryNode{op: t.text, left: left, right: right, pos: t.pos}, nil
		}
	}
	return left, nil
}

func (p *parser) parseAdditive() (node, error) {
	left, err := p.parseMultiplicative()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tokOp || (t.text != "+" && t.text != "-") {
			return left, nil
		}
		p.next()
		right, err := p.parseMultiplicative()
		if err != nil {
			return nil, err
		}
		left = &binaryNode{op: t.text, left: left, right: right, pos: t.pos}
	}
}

func (p *parser) parseMultiplicative() (node, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		if t.kind != tokOp || (t.text != "*" && t.text != "/" && t.text != "%") {
			return left, nil
		}
		p.next()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = &binaryNode{op: t.text, left: left, right: right, pos: t.pos}
	}
}

func (p *parser) parseUnary() (node, error) {
	if p.matchOp("-") {
		pos := p.tokens[p.pos-1].pos
		operand, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &unaryNode{op: "-", operand: operand, pos: pos}, nil
	}
	return p.parsePrimary()
}

func (p *parser) parsePrimary() (node, error) {
	t := p.next()
	switch t.kind {
	case tokNumber:
		return &literalNode{value: numberValue(t.num), pos: t.pos}, nil
	case tokString:
		return &literalNode{value: stringValue(t.text), pos: t.pos}, nil
	case tokIdent:
		switch t.text {
		case "true":
			return &literalNode{value: boolValue(true), pos: t.pos}, nil
		case "false":
			return &literalNode{value: boolValue(false), pos: t.pos}, nil
		case "null":
			return &literalNode{value: nullValue(), pos: t.pos}, nil
		}
		if p.matchOp("(") {
			var args []node
			if !p.matchOp(")") {
				for {
					arg, err := p.parseExpression()
					if err != nil {
						return nil, err
					}
					args = append(args, arg)
					if p.matchOp(",") {
						continue
					}
					if p.matchOp(")") {
						break
					}
					return nil, formulaErrorf(p.peek().pos, "expected \",\" or \")\" in argument list")
				}
			}
			return &callNode{name: t.text, args: args, pos: t.pos}, nil
		}
		return &refNode{name: t.text, pos: t.pos}, nil
	case tokOp:
		if t.text == "(" {
			inner, err := p.parseExpression()
			if err != nil {
				return nil, err
			}
			if !p.matchOp(")") {
				return nil, formulaErrorf(p.peek().pos, "expected \")\"")
			}
			return inner, nil
		}
	}
	if t.kind == tokEOF {
		return nil, formulaErrorf(t.pos, "unexpected end of expression")
	}
	return nil, formulaErrorf(t.pos, "unexpected token %q", t.text)
}

// ---- typed values ----

type valueKind int

const (
	kindNull valueKind = iota
	kindNumber
	kindString
	kindBool
)

type value struct {
	kind valueKind
	num  float64
	str  string
	flag bool
}

func nullValue() value            { return value{kind: kindNull} }
func numberValue(n float64) value { return value{kind: kindNumber, num: n} }
func stringValue(s string) value  { return value{kind: kindString, str: s} }
func boolValue(b bool) value      { return value{kind: kindBool, flag: b} }

func (v value) typeName() string {
	switch v.kind {
	case kindNumber:
		return "number"
	case kindString:
		return "string"
	case kindBool:
		return "boolean"
	default:
		return "null"
	}
}

func (v value) display() string {
	switch v.kind {
	case kindNumber:
		return strconv.FormatFloat(v.num, 'f', -1, 64)
	case kindString:
		return v.str
	case kindBool:
		return strconv.FormatBool(v.flag)
	default:
		return "null"
	}
}

func (v value) goValue() any {
	switch v.kind {
	case kindNumber:
		return v.num
	case kindString:
		return v.str
	case kindBool:
		return v.flag
	default:
		return nil
	}
}

func rawValue(v any) (value, error) {
	switch x := v.(type) {
	case nil:
		return nullValue(), nil
	case float64:
		return numberValue(x), nil
	case float32:
		return numberValue(float64(x)), nil
	case int:
		return numberValue(float64(x)), nil
	case int64:
		return numberValue(float64(x)), nil
	case json.Number:
		n, err := x.Float64()
		if err != nil {
			return value{}, fmt.Errorf("invalid number %q", x.String())
		}
		return numberValue(n), nil
	case string:
		return stringValue(x), nil
	case bool:
		return boolValue(x), nil
	default:
		return value{}, fmt.Errorf("unsupported attribute value type %T", v)
	}
}

// ---- AST ----

type node interface {
	eval(attributes map[string]any) (value, error)
	refs(out *[]string)
}

type literalNode struct {
	value value
	pos   int
}

func (n *literalNode) eval(map[string]any) (value, error) { return n.value, nil }
func (n *literalNode) refs(*[]string)                     {}

type refNode struct {
	name string
	pos  int
}

func (n *refNode) eval(attributes map[string]any) (value, error) {
	raw, ok := attributes[n.name]
	if !ok {
		return nullValue(), nil
	}
	v, err := rawValue(raw)
	if err != nil {
		return value{}, formulaErrorf(n.pos, "attribute %q: %v", n.name, err)
	}
	return v, nil
}
func (n *refNode) refs(out *[]string) { *out = append(*out, n.name) }

type unaryNode struct {
	op      string
	operand node
	pos     int
}

func (n *unaryNode) eval(attributes map[string]any) (value, error) {
	v, err := n.operand.eval(attributes)
	if err != nil {
		return value{}, err
	}
	switch n.op {
	case "not":
		if v.kind != kindBool {
			return value{}, formulaErrorf(n.pos, "operator \"not\" expects a boolean, got %s", v.typeName())
		}
		return boolValue(!v.flag), nil
	case "-":
		if v.kind != kindNumber {
			return value{}, formulaErrorf(n.pos, "unary \"-\" expects a number, got %s", v.typeName())
		}
		return numberValue(-v.num), nil
	}
	return value{}, formulaErrorf(n.pos, "unknown unary operator %q", n.op)
}
func (n *unaryNode) refs(out *[]string) { n.operand.refs(out) }

type binaryNode struct {
	op          string
	left, right node
	pos         int
}

func (n *binaryNode) eval(attributes map[string]any) (value, error) {
	switch n.op {
	case "and", "or":
		left, err := n.left.eval(attributes)
		if err != nil {
			return value{}, err
		}
		if left.kind != kindBool {
			return value{}, formulaErrorf(n.pos, "operator %q expects booleans, got %s", n.op, left.typeName())
		}
		// Short-circuit: the right operand is only evaluated when it can
		// change the result.
		if n.op == "and" && !left.flag {
			return boolValue(false), nil
		}
		if n.op == "or" && left.flag {
			return boolValue(true), nil
		}
		right, err := n.right.eval(attributes)
		if err != nil {
			return value{}, err
		}
		if right.kind != kindBool {
			return value{}, formulaErrorf(n.pos, "operator %q expects booleans, got %s", n.op, right.typeName())
		}
		if n.op == "and" {
			return boolValue(left.flag && right.flag), nil
		}
		return boolValue(left.flag || right.flag), nil
	}

	left, err := n.left.eval(attributes)
	if err != nil {
		return value{}, err
	}
	right, err := n.right.eval(attributes)
	if err != nil {
		return value{}, err
	}
	switch n.op {
	case "==":
		return boolValue(equalValues(left, right)), nil
	case "!=":
		return boolValue(!equalValues(left, right)), nil
	case "<", "<=", ">", ">=":
		return compareValues(n.op, left, right, n.pos)
	case "+":
		if left.kind == kindString || right.kind == kindString {
			return stringValue(left.display() + right.display()), nil
		}
		if left.kind != kindNumber || right.kind != kindNumber {
			return value{}, formulaErrorf(n.pos, "operator \"+\" expects numbers or strings, got %s and %s", left.typeName(), right.typeName())
		}
		return numberValue(left.num + right.num), nil
	case "-", "*", "/", "%":
		if left.kind != kindNumber || right.kind != kindNumber {
			return value{}, formulaErrorf(n.pos, "operator %q expects numbers, got %s and %s", n.op, left.typeName(), right.typeName())
		}
		switch n.op {
		case "-":
			return numberValue(left.num - right.num), nil
		case "*":
			return numberValue(left.num * right.num), nil
		case "/":
			if right.num == 0 {
				return value{}, formulaErrorf(n.pos, "division by zero")
			}
			return numberValue(left.num / right.num), nil
		default:
			if right.num == 0 {
				return value{}, formulaErrorf(n.pos, "modulo by zero")
			}
			return numberValue(math.Mod(left.num, right.num)), nil
		}
	}
	return value{}, formulaErrorf(n.pos, "unknown operator %q", n.op)
}
func (n *binaryNode) refs(out *[]string) {
	n.left.refs(out)
	n.right.refs(out)
}

func equalValues(a, b value) bool {
	if a.kind != b.kind {
		return false
	}
	switch a.kind {
	case kindNumber:
		return a.num == b.num
	case kindString:
		return a.str == b.str
	case kindBool:
		return a.flag == b.flag
	default:
		return true
	}
}

func compareValues(op string, a, b value, pos int) (value, error) {
	var cmp int
	switch {
	case a.kind == kindNumber && b.kind == kindNumber:
		switch {
		case a.num < b.num:
			cmp = -1
		case a.num > b.num:
			cmp = 1
		}
	case a.kind == kindString && b.kind == kindString:
		cmp = strings.Compare(a.str, b.str)
	default:
		return value{}, formulaErrorf(pos, "operator %q expects two numbers or two strings, got %s and %s", op, a.typeName(), b.typeName())
	}
	switch op {
	case "<":
		return boolValue(cmp < 0), nil
	case "<=":
		return boolValue(cmp <= 0), nil
	case ">":
		return boolValue(cmp > 0), nil
	default:
		return boolValue(cmp >= 0), nil
	}
}

// ---- function calls ----

type callNode struct {
	name string
	args []node
	pos  int
}

func (n *callNode) eval(attributes map[string]any) (value, error) {
	if n.name == "if" {
		if len(n.args) != 3 {
			return value{}, formulaErrorf(n.pos, "function \"if\" expects 3 arguments, got %d", len(n.args))
		}
		cond, err := n.args[0].eval(attributes)
		if err != nil {
			return value{}, err
		}
		if cond.kind != kindBool {
			return value{}, formulaErrorf(n.pos, "function \"if\" condition must be a boolean, got %s", cond.typeName())
		}
		// Lazy branches: only the selected branch is evaluated.
		if cond.flag {
			return n.args[1].eval(attributes)
		}
		return n.args[2].eval(attributes)
	}
	def, ok := formulaFunctions[n.name]
	if !ok {
		return value{}, formulaErrorf(n.pos, "unknown function %q", n.name)
	}
	if len(n.args) < def.minArgs || (def.maxArgs >= 0 && len(n.args) > def.maxArgs) {
		return value{}, formulaErrorf(n.pos, "function %q expects %d-%d arguments, got %d", n.name, def.minArgs, def.maxArgs, len(n.args))
	}
	args := make([]value, len(n.args))
	for i, arg := range n.args {
		v, err := arg.eval(attributes)
		if err != nil {
			return value{}, err
		}
		args[i] = v
	}
	v, err := def.fn(args)
	if err != nil {
		return value{}, formulaErrorf(n.pos, "function %q: %v", n.name, err)
	}
	return v, nil
}
func (n *callNode) refs(out *[]string) {
	for _, a := range n.args {
		a.refs(out)
	}
}

type functionDef struct {
	minArgs int
	maxArgs int // -1 means variadic
	fn      func(args []value) (value, error)
}

func numberArg(v value) (float64, error) {
	if v.kind != kindNumber {
		return 0, fmt.Errorf("expected a number, got %s", v.typeName())
	}
	return v.num, nil
}

func stringArg(v value) (string, error) {
	if v.kind != kindString {
		return "", fmt.Errorf("expected a string, got %s", v.typeName())
	}
	return v.str, nil
}

var formulaFunctions = map[string]functionDef{
	"abs": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		n, err := numberArg(a[0])
		if err != nil {
			return value{}, err
		}
		return numberValue(math.Abs(n)), nil
	}},
	"ceil": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		n, err := numberArg(a[0])
		if err != nil {
			return value{}, err
		}
		return numberValue(math.Ceil(n)), nil
	}},
	"floor": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		n, err := numberArg(a[0])
		if err != nil {
			return value{}, err
		}
		return numberValue(math.Floor(n)), nil
	}},
	"round": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		n, err := numberArg(a[0])
		if err != nil {
			return value{}, err
		}
		return numberValue(math.Round(n)), nil
	}},
	"min": {minArgs: 1, maxArgs: -1, fn: func(a []value) (value, error) {
		m, err := numberArg(a[0])
		if err != nil {
			return value{}, err
		}
		for _, v := range a[1:] {
			n, err := numberArg(v)
			if err != nil {
				return value{}, err
			}
			m = math.Min(m, n)
		}
		return numberValue(m), nil
	}},
	"max": {minArgs: 1, maxArgs: -1, fn: func(a []value) (value, error) {
		m, err := numberArg(a[0])
		if err != nil {
			return value{}, err
		}
		for _, v := range a[1:] {
			n, err := numberArg(v)
			if err != nil {
				return value{}, err
			}
			m = math.Max(m, n)
		}
		return numberValue(m), nil
	}},
	"len": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		s, err := stringArg(a[0])
		if err != nil {
			return value{}, err
		}
		return numberValue(float64(utf8.RuneCountInString(s))), nil
	}},
	"lower": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		s, err := stringArg(a[0])
		if err != nil {
			return value{}, err
		}
		return stringValue(strings.ToLower(s)), nil
	}},
	"upper": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		s, err := stringArg(a[0])
		if err != nil {
			return value{}, err
		}
		return stringValue(strings.ToUpper(s)), nil
	}},
	"trim": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		s, err := stringArg(a[0])
		if err != nil {
			return value{}, err
		}
		return stringValue(strings.TrimSpace(s)), nil
	}},
	"concat": {minArgs: 0, maxArgs: -1, fn: func(a []value) (value, error) {
		var b strings.Builder
		for _, v := range a {
			b.WriteString(v.display())
		}
		return stringValue(b.String()), nil
	}},
	"coalesce": {minArgs: 1, maxArgs: -1, fn: func(a []value) (value, error) {
		for _, v := range a {
			if v.kind != kindNull {
				return v, nil
			}
		}
		return nullValue(), nil
	}},
	"contains": {minArgs: 2, maxArgs: 2, fn: func(a []value) (value, error) {
		s, err := stringArg(a[0])
		if err != nil {
			return value{}, err
		}
		sub, err := stringArg(a[1])
		if err != nil {
			return value{}, err
		}
		return boolValue(strings.Contains(s, sub)), nil
	}},
	"starts_with": {minArgs: 2, maxArgs: 2, fn: func(a []value) (value, error) {
		s, err := stringArg(a[0])
		if err != nil {
			return value{}, err
		}
		prefix, err := stringArg(a[1])
		if err != nil {
			return value{}, err
		}
		return boolValue(strings.HasPrefix(s, prefix)), nil
	}},
	"ends_with": {minArgs: 2, maxArgs: 2, fn: func(a []value) (value, error) {
		s, err := stringArg(a[0])
		if err != nil {
			return value{}, err
		}
		suffix, err := stringArg(a[1])
		if err != nil {
			return value{}, err
		}
		return boolValue(strings.HasSuffix(s, suffix)), nil
	}},
	"number": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		switch a[0].kind {
		case kindNumber:
			return a[0], nil
		case kindString:
			n, err := strconv.ParseFloat(strings.TrimSpace(a[0].str), 64)
			if err != nil {
				return value{}, fmt.Errorf("cannot convert %q to a number", a[0].str)
			}
			return numberValue(n), nil
		default:
			return value{}, fmt.Errorf("cannot convert %s to a number", a[0].typeName())
		}
	}},
	"string": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		return stringValue(a[0].display()), nil
	}},
	"bool": {minArgs: 1, maxArgs: 1, fn: func(a []value) (value, error) {
		switch a[0].kind {
		case kindBool:
			return a[0], nil
		case kindNumber:
			return boolValue(a[0].num != 0), nil
		case kindString:
			b, err := strconv.ParseBool(strings.TrimSpace(a[0].str))
			if err != nil {
				return value{}, fmt.Errorf("cannot convert %q to a boolean", a[0].str)
			}
			return boolValue(b), nil
		default:
			return value{}, fmt.Errorf("cannot convert %s to a boolean", a[0].typeName())
		}
	}},
}

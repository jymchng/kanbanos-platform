package openapi

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	transportDir = "../../internal/transport/http"
	apiPrefix    = "/api/v1"
)

// outOfScopeRoutes are deliberately not part of the REST specification.
var outOfScopeRoutes = []string{
	"GET /api/v1/ws", // WebSocket upgrade; see the spec's info.description
}

// undocumentedRoutes are known gaps in openapi.yaml. The list may only shrink:
// document a new route instead of adding it here, and delete the entry when a
// listed route becomes documented (the test fails until you do).
var undocumentedRoutes = []string{
	"DELETE /api/v1/automations/{id}/alert-mute",
	"DELETE /api/v1/card-templates/{id}",
	"DELETE /api/v1/components/{id}",
	"DELETE /api/v1/feature-flags/{key}",
	"DELETE /api/v1/milestones/{id}",
	"DELETE /api/v1/milestones/{id}/tasks/{taskId}",
	"DELETE /api/v1/versions/{id}",
	"GET /api/v1/analytics",
	"GET /api/v1/automations/routing-schema",
	"GET /api/v1/automations/{id}/alert-state",
	"GET /api/v1/automations/{id}/alerts",
	"GET /api/v1/automations/{id}/routing-audit",
	"GET /api/v1/automations/{id}/routing-audit/export",
	"GET /api/v1/automations/{id}/runs/{runId}",
	"GET /api/v1/boards/{id}/export",
	"GET /api/v1/card-templates",
	"GET /api/v1/card-templates/{id}",
	"GET /api/v1/components",
	"GET /api/v1/feature-flags",
	"GET /api/v1/feature-flags/{key}",
	"GET /api/v1/milestones",
	"GET /api/v1/milestones/{id}",
	"GET /api/v1/milestones/{id}/release-notes",
	"GET /api/v1/triage",
	"GET /api/v1/versions",
	"POST /api/v1/automations/routing-warnings",
	"POST /api/v1/automations/{id}/alert-mute",
	"POST /api/v1/automations/{id}/dry-run",
	"POST /api/v1/automations/{id}/runs/{runId}/replay",
	"POST /api/v1/automations/{id}/runs/{runId}/retry",
	"POST /api/v1/automations/{id}/simulate-routing",
	"POST /api/v1/automations/{id}/test-alert",
	"POST /api/v1/boards/import",
	"POST /api/v1/card-templates",
	"POST /api/v1/components",
	"POST /api/v1/milestones",
	"POST /api/v1/triage/actions",
	"POST /api/v1/versions",
	"PUT /api/v1/card-templates/{id}",
	"PUT /api/v1/components/{id}",
	"PUT /api/v1/feature-flags/{key}",
	"PUT /api/v1/milestones/{id}",
	"PUT /api/v1/milestones/{id}/tasks/{taskId}",
	"PUT /api/v1/versions/{id}",
	"PUT /api/v1/views/{id}",
}

// muxPrefixes names the two muxes built in Server.Handler and the prefix each
// one's patterns are relative to.
var muxPrefixes = map[string]string{"mux": "", "api": apiPrefix}

var (
	routePattern  = regexp.MustCompile(`^(GET|POST|PUT|PATCH|DELETE) (/\S*)$`)
	pathParameter = regexp.MustCompile(`\{[^}]*\}`)
)

// routeKey ignores parameter names, which differ between code and spec.
func routeKey(route string) string { return pathParameter.ReplaceAllString(route, "{}") }

// parseRoutes reads the registrations from the transport's syntax tree, because
// http.ServeMux cannot list its patterns. Every use of a mux must be a form it
// understands; anything else is an error, so a route cannot be missed silently.
func parseRoutes(fset *token.FileSet, files []*ast.File) (routes, errs []string) {
	fail := func(node ast.Node, format string, args ...any) {
		errs = append(errs, fmt.Sprintf("%s: %s", fset.Position(node.Pos()), fmt.Sprintf(format, args...)))
	}
	for _, file := range files {
		understood := map[*ast.Ident]bool{}
		constructors := map[*ast.SelectorExpr]bool{}
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.AssignStmt: // mux := http.NewServeMux()
				if len(n.Lhs) != 1 || len(n.Rhs) != 1 {
					return true
				}
				name, isIdent := n.Lhs[0].(*ast.Ident)
				call, isCall := n.Rhs[0].(*ast.CallExpr)
				if !isIdent || !isCall {
					return true
				}
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "NewServeMux" {
					if _, known := muxPrefixes[name.Name]; known {
						understood[name] = true
						constructors[sel] = true
					}
				}
			case *ast.CallExpr:
				sel, ok := n.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch sel.Sel.Name {
				case "requireAuth", "authMiddleware": // wrap a finished mux
					for _, arg := range n.Args {
						if ident, ok := arg.(*ast.Ident); ok {
							understood[ident] = true
						}
					}
				case "Handle", "HandleFunc":
					receiver, ok := sel.X.(*ast.Ident)
					if !ok {
						fail(n, "route registered on an unrecognised receiver")
						return true
					}
					prefix, known := muxPrefixes[receiver.Name]
					if !known {
						fail(n, "route registered on unknown mux %q", receiver.Name)
						return true
					}
					understood[receiver] = true
					if len(n.Args) != 2 {
						fail(n, "registration must have a pattern and a handler")
						return true
					}
					literal, ok := n.Args[0].(*ast.BasicLit)
					if !ok || literal.Kind != token.STRING {
						fail(n, "route pattern must be a string literal")
						return true
					}
					pattern, err := strconv.Unquote(literal.Value)
					if err != nil {
						fail(n, "route pattern: %v", err)
						return true
					}
					if receiver.Name == "mux" && pattern == apiPrefix+"/" {
						return true // mounts the api mux
					}
					match := routePattern.FindStringSubmatch(pattern)
					if match == nil {
						fail(n, "route pattern %q is not \"METHOD /path\"", pattern)
						return true
					}
					routes = append(routes, match[1]+" "+prefix+match[2])
				}
			}
			return true
		})
		// A mux that is aliased, passed to a helper or built elsewhere could
		// gain routes this parser does not see.
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.Ident:
				if _, isMux := muxPrefixes[n.Name]; isMux && !understood[n] {
					fail(n, "unrecognised use of mux %q", n.Name)
				}
			case *ast.SelectorExpr:
				if n.Sel.Name == "NewServeMux" && !constructors[n] {
					fail(n, "unrecognised http.NewServeMux")
				}
			}
			return true
		})
	}
	return routes, errs
}

func registeredRoutes(t *testing.T) []string {
	t.Helper()
	fset := token.NewFileSet()
	names, err := filepath.Glob(filepath.Join(transportDir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, file)
	}
	routes, errs := parseRoutes(fset, files)
	if len(errs) > 0 {
		t.Fatalf("route forms this test does not recognise (extend parseRoutes):\n%s", strings.Join(errs, "\n"))
	}
	if len(routes) == 0 {
		t.Fatalf("no routes found in %s", transportDir)
	}
	return routes
}

func documentedRoutes(doc map[string]any) []string {
	var routes []string
	paths, _ := doc["paths"].(map[string]any)
	for path, raw := range paths {
		item, _ := raw.(map[string]any)
		for _, method := range httpMethods {
			if _, ok := item[method]; ok {
				routes = append(routes, strings.ToUpper(method)+" "+path)
			}
		}
	}
	return routes
}

// compareRoutes returns every disagreement between the route table, the
// specification and the list of accepted gaps.
func compareRoutes(registered, documented, outOfScope, gaps []string) []string {
	index := func(routes []string) map[string]bool {
		keys := map[string]bool{}
		for _, route := range routes {
			keys[routeKey(route)] = true
		}
		return keys
	}
	isRegistered, isDocumented, isExempt := index(registered), index(documented), index(outOfScope)
	isGap := index(gaps)
	var problems []string
	for _, route := range registered {
		key := routeKey(route)
		if !isDocumented[key] && !isExempt[key] && !isGap[key] {
			problems = append(problems, route+": registered but not documented in openapi.yaml")
		}
	}
	for _, route := range documented {
		if !isRegistered[routeKey(route)] {
			problems = append(problems, route+": documented but not registered")
		}
	}
	for _, route := range slices.Concat(outOfScope, gaps) {
		key := routeKey(route)
		if !isRegistered[key] {
			problems = append(problems, route+": listed as undocumented but not registered; remove it from the list")
		} else if isDocumented[key] {
			problems = append(problems, route+": now documented; remove it from the list")
		}
	}
	slices.Sort(problems)
	return problems
}

func TestSpecificationMatchesRouteTable(t *testing.T) {
	registered, documented := registeredRoutes(t), documentedRoutes(loadSpec(t))
	if problems := compareRoutes(registered, documented, outOfScopeRoutes, undocumentedRoutes); len(problems) > 0 {
		t.Errorf("route table and openapi.yaml disagree:\n%s", strings.Join(problems, "\n"))
	}
	t.Logf("%d routes registered, %d documented, %d known gaps, %d out of scope",
		len(registered), len(documented), len(undocumentedRoutes), len(outOfScopeRoutes))
}

func TestCompareRoutesReportsEveryDrift(t *testing.T) {
	const a, b = "GET /a/{id}", "GET /b"
	for name, tc := range map[string]struct {
		registered, documented, gaps []string
		want                         string
	}{
		"parameter names are ignored": {[]string{a}, []string{"GET /a/{taskId}"}, nil, ""},
		"known gap":                   {[]string{a, b}, []string{a}, []string{b}, ""},
		"new undocumented route":      {[]string{a, b}, []string{a}, nil, b + ": registered but not"},
		"gap now documented":          {[]string{a, b}, []string{a, b}, []string{b}, b + ": now documented"},
		"gap for a removed route":     {[]string{a}, []string{a}, []string{b}, b + ": listed as undocumented"},
		"documented but gone":         {[]string{a}, []string{a, b}, nil, b + ": documented but not"},
		"method matters":              {[]string{"POST /b"}, []string{"POST /b", b}, nil, b + ": documented but not"},
	} {
		t.Run(name, func(t *testing.T) {
			got := compareRoutes(tc.registered, tc.documented, nil, tc.gaps)
			if tc.want == "" && len(got) != 0 || tc.want != "" && (len(got) != 1 || !strings.HasPrefix(got[0], tc.want)) {
				t.Errorf("problems = %q, want prefix %q", got, tc.want)
			}
		})
	}
}

func TestParseRoutesRejectsUnknownForms(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"recognised":          {`api := http.NewServeMux(); api.HandleFunc("GET /x", h); mux := http.NewServeMux(); mux.Handle("/api/v1/", s.requireAuth(api))`, ""},
		"pattern constant":    {`api.HandleFunc(pattern, h)`, "must be a string literal"},
		"pattern expression":  {`api.HandleFunc("GET "+path, h)`, "must be a string literal"},
		"pattern no method":   {`api.HandleFunc("/x", h)`, "is not \"METHOD /path\""},
		"other mux":           {`other.HandleFunc("GET /x", h)`, "unknown mux"},
		"chained receiver":    {`s.router().HandleFunc("GET /x", h)`, "unrecognised receiver"},
		"registration helper": {`registerRoutes(api)`, "unrecognised use of mux"},
		"method value":        {`register := api.HandleFunc; register("GET /x", h)`, "unrecognised use of mux"},
		"extra mux":           {`other := http.NewServeMux()`, "unrecognised http.NewServeMux"},
	} {
		t.Run(name, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "routes.go", "package p\nfunc f() {"+tc.body+"}", 0)
			if err != nil {
				t.Fatal(err)
			}
			routes, errs := parseRoutes(fset, []*ast.File{file})
			if tc.want == "" {
				if len(errs) != 0 || !slices.Equal(routes, []string{"GET /api/v1/x"}) {
					t.Errorf("routes = %q, errors = %q", routes, errs)
				}
			} else if !strings.Contains(strings.Join(errs, "\n"), tc.want) {
				t.Errorf("errors = %q, want %q", errs, tc.want)
			}
		})
	}
}

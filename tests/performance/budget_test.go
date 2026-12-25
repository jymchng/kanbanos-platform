package performance

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
)

// budgetFile holds, per dataset shape, the pages each path may read.
const budgetFile = "budget.json"

// A path is over budget when it reads budgetFactor times its recorded pages and
// budgetSlack more. The planner works from sampled statistics, so the same code
// does not read exactly the same pages in every run.
const (
	budgetFactor = 1.25
	budgetSlack  = 50
)

// pageBudget compares a run with the recorded pages per request, or records
// them. It judges pages and not times, so it also works on a busy machine.
type pageBudget struct {
	mode  string // "", "check" or "update"
	shape string
	all   map[string]map[string]float64
	got   map[string]float64
}

func loadBudget(tb testing.TB, shape string) *pageBudget {
	tb.Helper()
	p := &pageBudget{mode: os.Getenv("KANBANOS_PERF_BUDGET"), shape: shape,
		all: map[string]map[string]float64{}, got: map[string]float64{}}
	switch p.mode {
	case "":
		return p
	case "check", "update":
	default:
		tb.Fatalf("KANBANOS_PERF_BUDGET=%q: want check or update", p.mode)
	}
	if os.Getenv("KANBANOS_PERF_CARDS") != "" {
		tb.Fatal("KANBANOS_PERF_BUDGET applies to the standard sizes: unset KANBANOS_PERF_CARDS")
	}
	raw, err := os.ReadFile(budgetFile)
	if errors.Is(err, fs.ErrNotExist) && p.mode == "update" {
		return p
	}
	if err == nil {
		err = json.Unmarshal(raw, &p.all)
	}
	if err != nil {
		tb.Fatalf("%s: %v", budgetFile, err)
	}
	return p
}

func (p *pageBudget) record(path string, pages float64) { p.got[path] = math.Ceil(pages) }

// finish checks or writes the file, for the paths that ran.
func (p *pageBudget) finish(tb testing.TB) {
	tb.Helper()
	switch p.mode {
	case "check":
		over, unrecorded := overBudget(p.all[p.shape], p.got)
		for _, problem := range over {
			tb.Error(problem)
		}
		if len(unrecorded) > 0 {
			tb.Logf("not checked, no budget recorded: %s", strings.Join(unrecorded, ", "))
		}
	case "update":
		if p.all[p.shape] == nil {
			p.all[p.shape] = map[string]float64{}
		}
		maps.Copy(p.all[p.shape], p.got)
		raw, err := json.MarshalIndent(p.all, "", "  ")
		if err == nil {
			err = os.WriteFile(budgetFile, append(raw, '\n'), 0o644)
		}
		if err != nil {
			tb.Fatal(err)
		}
	}
}

// overBudget describes the paths over their budget and names those without one.
func overBudget(budget, got map[string]float64) (over, unrecorded []string) {
	for _, path := range slices.Sorted(maps.Keys(got)) {
		allowed, ok := budget[path]
		switch {
		case !ok:
			unrecorded = append(unrecorded, path)
		case got[path] > allowed*budgetFactor+budgetSlack:
			over = append(over, fmt.Sprintf("%s: reads %.0f pages per request, the budget is %.0f", path, got[path], allowed))
		}
	}
	return over, unrecorded
}

func TestOverBudget(t *testing.T) {
	budget := map[string]float64{"list": 1000, "detail": 10}
	if over, unrecorded := overBudget(budget, map[string]float64{"list": 1300, "detail": 62}); len(over)+len(unrecorded) != 0 {
		t.Errorf("within the tolerance: over %v, unrecorded %v", over, unrecorded)
	}
	over, unrecorded := overBudget(budget, map[string]float64{"list": 1301, "detail": 63, "new": 1})
	if len(over) != 2 || len(unrecorded) != 1 {
		t.Errorf("over %v, unrecorded %v; want list and detail over, new unrecorded", over, unrecorded)
	}
}

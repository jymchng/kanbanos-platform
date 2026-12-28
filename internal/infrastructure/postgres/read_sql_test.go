package postgres

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// unlimitedReads are the functions and constants that select cards, boards or
// nodes without ReadableCards, ReadableBoards or ReadableNodes, by reason.
var unlimitedReads = map[string][]string{
	"limited by readableDeliveries": {"AgentEventRepo.PendingPushes"},
	"asked by the hub, which compares the places with the scope of each connection": {"Store.EventPlaces"},
	"for one board or node that the service has checked, which makes all of it readable": {
		"BoardRepo.GetDefinition", "HierarchyRepo.GetNode", "boardFeedCount", "boardFeedPage", "feedFloor", "feedRowsSinceQuick",
		"HierarchyRepo.DescendantsByPath", "TaskRepo.ListBoardDependencies",
	},
	"the hierarchy service leaves out the names of hidden nodes": {"HierarchyRepo.NodesByIDs"},
	"needs a tenant-wide view role, which reads everything":      {"AnalyticsRepo.Completions", "milestoneRollup", "TaskRepo.MilestoneTasks", "TaskRepo.WorklogRollup"},
	"enforces a rule for changes and must count every card": {
		"BoardRepo.HasCards", "BoardRepo.GetDefinitionByKey", "HierarchyRepo.SetNodePosition", "HierarchyRepo.CountChildren",
		"TaskRepo.MilestoneClosedTaskIDs", "TaskRepo.SetClassification", "TaskRepo.CountByStates", "TaskRepo.SubtaskStates", "blockedTaskExpr", "blockedTask",
	},
	"limited by buildTaskWhere, or checked by the task service": {
		"TaskRepo.Get", "TaskRepo.exactTaskCount", "TaskRepo.CountPerState", "TaskRepo.listTaskPage", "TaskRepo.findTasks", "estimateTaskCount",
		"TaskRepo.ListCursor", "AgentRepo.CreateExecution",
	},
	"locates a record for authorization": {
		"PolicyRepo.Placement", "PolicyRepo.NodesAndBoardsBelow", "TagRepo.TargetResource", "TaskRepo.BoardWorkspace",
		"TaskRepo.BoardOwnerNode", "TaskRepo.ActiveBoardWorkspace", "nodeWorkspace", "membershipWorkspace",
	},
	"worker, on behalf of the tenant": {
		"AgentEventRepo.FanOut", "AgentRepo.BoardIDsForTasks", "staleCards", "AutomationRepo.TaskAlertContext",
		"AutomationRepo.ListDueTasks", "NotificationRepo.ListDueReminders",
	},
	"counts for who may turn the limit on, names no card": {"TenantRepo.ReadingSnapshot"},
	"access report of the operator":                       {"PolicyRepo.StaleMemberships", "PolicyRepo.ReportResources"},
}

var (
	limitedTables = regexp.MustCompile(`(?i)\b(FROM|JOIN)\s+(tasks|board_definitions|hierarchy_nodes)\b`)
	limiters      = regexp.MustCompile(`^Readable(Cards|Boards|Nodes)$`)
)

// TestQueriesLimitReading fails for a new query over cards, boards or nodes that
// neither limits reading nor says above why it need not.
func TestQueriesLimitReading(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	limited := map[string]bool{} // name -> calls a limiter
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		inspect := func(name string, node ast.Node) {
			var reads, limits bool
			ast.Inspect(node, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.BasicLit:
					reads = reads || n.Kind == token.STRING && limitedTables.MatchString(n.Value)
				case *ast.Ident:
					limits = limits || limiters.MatchString(n.Name)
				}
				return true
			})
			if reads {
				limited[name] = limits
			}
		}
		for _, decl := range parsed.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				name := d.Name.Name
				if d.Recv != nil {
					if star, ok := d.Recv.List[0].Type.(*ast.StarExpr); ok {
						name = star.X.(*ast.Ident).Name + "." + name
					}
				}
				inspect(name, d)
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					if value, ok := spec.(*ast.ValueSpec); ok {
						inspect(value.Names[0].Name, value)
					}
				}
			}
		}
	}
	listed := map[string]bool{}
	for reason, names := range unlimitedReads {
		for _, name := range names {
			if limits, reads := limited[name]; !reads || limits || listed[name] {
				t.Errorf("%s (%s): reads = %v, limited = %v, listed twice = %v", name, reason, reads, limits, listed[name])
			}
			listed[name] = true
		}
	}
	for _, name := range slices.Sorted(maps.Keys(limited)) {
		if !limited[name] && !listed[name] {
			t.Errorf("%s selects cards, boards or nodes without limiting them to the caller's ReadScope", name)
		}
	}
}

package automation_test

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	appboard "github.com/kanbanos/platform/internal/application/board"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

const (
	wipBoard   = "77777777-7777-4777-8777-777777777777"
	otherBoard = "88888888-8888-4888-8888-888888888888"
)

// kanban is two boards with the columns doing (limit 1), review (limit 1) and
// done (no limit), and their cards. reads counts how often it is asked.
type kanban struct {
	boards map[string]*dboard.BoardDefinition
	cards  map[string]*dtask.Task
	reads  int
}

func newKanban() *kanban {
	k := &kanban{boards: map[string]*dboard.BoardDefinition{}, cards: map[string]*dtask.Task{}}
	for _, id := range []string{wipBoard, otherBoard} {
		one := 1
		k.boards[id] = &dboard.BoardDefinition{ID: id, TenantID: "t1", WorkspaceID: "w1", Name: "Team", Columns: []dboard.Column{
			{Key: "doing", Label: "Doing", StateKeys: []string{"doing", "blocked"}, WIPLimit: &one},
			{Key: "review", Label: "Review", StateKeys: []string{"review"}, WIPLimit: &one},
			{Key: "done", Label: "Done", StateKeys: []string{"done"}},
		}}
	}
	return k
}

func (k *kanban) GetDefinition(_ context.Context, _, boardID string) (*dboard.BoardDefinition, error) {
	k.reads++
	if b, ok := k.boards[boardID]; ok {
		return b, nil
	}
	return nil, apperrors.NotFound("no board")
}
func (k *kanban) ListDefinitions(context.Context, string, string, string, dpolicy.ReadScope, pagination.PageRequest) ([]dboard.BoardDefinition, int64, error) {
	k.reads++
	return []dboard.BoardDefinition{*k.boards[wipBoard], *k.boards[otherBoard]}, 2, nil
}
func (k *kanban) Get(_ context.Context, _, taskID string) (*dtask.Task, error) {
	k.reads++
	if c, ok := k.cards[taskID]; ok {
		return c, nil
	}
	return nil, apperrors.NotFound("no card")
}
func (k *kanban) CountPerState(_ context.Context, _ string, f dtask.Filter) (map[string]dtask.StateCount, error) {
	k.reads++
	out := map[string]dtask.StateCount{}
	for _, card := range k.cards {
		if *card.BoardID == *f.BoardID {
			count := out[card.StateKey]
			count.Active++
			out[card.StateKey] = count
		}
	}
	return out, nil
}

// put places card n and returns the event of it.
func (k *kanban) put(n int, board, state, payload string) devent.Event {
	id := fmt.Sprintf("99999999-9999-4999-8999-%012d", n)
	k.cards[id] = &dtask.Task{ID: id, TenantID: "t1", BoardID: &board, StateKey: state, Title: "Card", TriageState: dtask.TriageAccepted}
	evt := devent.Event{TenantID: "t1", Type: devent.TypeTaskTransitioned, AggregateType: "task", AggregateID: id, ActorID: execActor}
	if strings.Contains(payload, "changed_fields") {
		evt.Type = devent.TypeTaskUpdated
	}
	evt.Payload = json.RawMessage(payload)
	return evt
}

func wipRule(config string) dautomation.Definition {
	return dautomation.Definition{ID: "r", TenantID: "t1", Key: "rule", Enabled: true,
		Trigger: dautomation.TriggerSpec{Type: dautomation.TriggerWIPLimitExceeded, Config: json.RawMessage(config)},
		Actions: []dautomation.Action{{Type: dautomation.ActionAssignUser, Config: json.RawMessage(`{"identity_id":"reporter"}`)}}}
}

func wipService(k *kanban, rules ...dautomation.Definition) (*appautomation.Service, *fakeAutoRepo) {
	repo := &fakeAutoRepo{enabled: rules}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, &fakeExecutor{}).WithBoardLoads(appboard.NewLoadReader(k, k))
	return svc, repo
}

func TestWIPLimitRules(t *testing.T) {
	type step struct {
		card         int
		board, state string
		payload      string
		runs         int // of the rule so far
	}
	move := func(card int, state string, runs int) step { return step{card, wipBoard, state, `{}`, runs} }
	const toBoard = `{"changed_fields":["board_id"]}`
	for name, tc := range map[string]struct {
		config string
		steps  []step
	}{
		"once, and again after it was back within": {``, []step{
			move(1, "doing", 0), move(2, "doing", 1), move(3, "blocked", 1), // both states are in the column
			move(3, "done", 1), move(3, "doing", 1), // still over in between
			move(3, "done", 1), move(2, "done", 1), move(2, "doing", 2),
		}},
		"each column on its own": {``, []step{
			move(1, "doing", 0), move(2, "doing", 1), move(3, "review", 1), move(4, "review", 2),
		}},
		"column without a limit": {``, []step{move(1, "done", 0), move(2, "done", 0)}},
		"other column": {`{"board_id":"` + wipBoard + `","column_key":"review"}`, []step{
			move(1, "doing", 0), move(2, "doing", 0), move(3, "review", 0), move(4, "review", 1),
		}},
		"other board": {`{"board_id":"` + otherBoard + `"}`, []step{move(1, "doing", 0), move(2, "doing", 0)}},
		"moved between boards": {``, []step{
			move(1, "doing", 0), {2, wipBoard, "doing", toBoard, 1},
			{2, otherBoard, "doing", toBoard, 1}, // the first board is within its limit again
			{2, wipBoard, "doing", toBoard, 2},
		}},
		"an edit moves nothing": {``, []step{
			move(1, "doing", 0), {2, wipBoard, "doing", `{"changed_fields":["title"]}`, 0}, move(2, "doing", 1),
		}},
	} {
		t.Run(name, func(t *testing.T) {
			k := newKanban()
			svc, repo := wipService(k, wipRule(tc.config))
			for i, s := range tc.steps {
				if err := svc.HandleEvent(context.Background(), k.put(s.card, s.board, s.state, s.payload)); err != nil {
					t.Fatal(err)
				}
				if len(repo.runOrder) != s.runs {
					t.Fatalf("after step %d: %d runs, want %d", i+1, len(repo.runOrder), s.runs)
				}
			}
		})
	}
}

func TestWIPLimitRulesStopTheirOwnLoop(t *testing.T) {
	for name, payload := range map[string]string{
		"own effect": `{"_automation":"rule","_automation_root":"rule","_automation_depth":1}`,
		"long chain": `{"_automation":"other","_automation_root":"first","_automation_depth":5}`,
	} {
		t.Run(name, func(t *testing.T) {
			k := newKanban()
			svc, repo := wipService(k, wipRule(``))
			k.put(1, wipBoard, "doing", `{}`)
			if err := svc.HandleEvent(context.Background(), k.put(2, wipBoard, "doing", payload)); err != nil {
				t.Fatal(err)
			}
			if len(repo.runOrder) != 1 {
				t.Fatalf("%d runs, want the stopped one", len(repo.runOrder))
			}
			run := repo.runs[repo.runOrder[0]]
			if run.Status != "failed" || !strings.Contains(run.Error, "loop protection") || len(run.ActionResults) != 0 {
				t.Errorf("run = %+v, want a stopped loop", run)
			}
		})
	}
}

func TestWIPLimitConditionsSeeTheCardAndTheColumn(t *testing.T) {
	condition := func(field, value string) []dautomation.Condition {
		return []dautomation.Condition{{Type: "field", Field: field, Op: "equals", Value: json.RawMessage(value)}}
	}
	for field, value := range map[string]string{"column_key": `"doing"`, "wip_count": `2`, "wip_limit": `1`, "title": `"Card"`} {
		for want, value := range map[int]string{1: value, 0: `"else"`} {
			k := newKanban()
			rule := wipRule(``)
			rule.Conditions = condition(field, value)
			svc, repo := wipService(k, rule)
			k.put(1, wipBoard, "doing", `{}`)
			if err := svc.HandleEvent(context.Background(), k.put(2, wipBoard, "doing", `{}`)); err != nil {
				t.Fatal(err)
			}
			if len(repo.runOrder) != want {
				t.Errorf("%s = %s: %d runs, want %d", field, value, len(repo.runOrder), want)
			}
		}
	}
}

// Without a WIP rule, a moved card costs the worker no board read.
func TestMovesCostNothingWithoutAWIPLimitRule(t *testing.T) {
	k := newKanban()
	other := wipRule(``)
	other.Trigger = dautomation.TriggerSpec{Type: dautomation.TriggerTaskAssigned}
	svc, _ := wipService(k, other)
	k.put(1, wipBoard, "doing", `{}`)
	if err := svc.HandleEvent(context.Background(), k.put(2, wipBoard, "doing", `{}`)); err != nil {
		t.Fatal(err)
	}
	if k.reads != 0 {
		t.Errorf("%d board reads, want none", k.reads)
	}
}

func TestWIPLimitRuleProblems(t *testing.T) {
	archived := time.Now()
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: execPerson, TenantID: "t1", Type: appctx.ActorHuman})
	onBoard := func(rest string) string { return `{"board_id":"` + wipBoard + `"` + rest + `}` }
	for name, tc := range map[string]struct {
		config string
		change func(*kanban)
		want   string
	}{
		"fine":                  {onBoard(``), func(*kanban) {}, ""},
		"archived board":        {onBoard(``), func(k *kanban) { k.boards[wipBoard].ArchivedAt = &archived }, "is archived"},
		"deleted board":         {onBoard(``), func(k *kanban) { delete(k.boards, wipBoard) }, "does not exist"},
		"no limit on board":     {onBoard(``), func(k *kanban) { k.boards[wipBoard].Columns = k.boards[wipBoard].Columns[2:] }, "no column"},
		"no limit on column":    {onBoard(`,"column_key":"done"`), func(*kanban) {}, "has no WIP limit"},
		"column does not exist": {onBoard(`,"column_key":"gone"`), func(*kanban) {}, `no column "gone"`},
	} {
		t.Run(name, func(t *testing.T) {
			k := newKanban()
			tc.change(k)
			rule := wipRule(tc.config)
			svc, repo := wipService(k, rule)

			read, err := svc.Get(ctx, "t1", "r")
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(read.Problems(), "\n"); (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
				t.Errorf("problems = %q, want %q", got, tc.want)
			}
			in := appautomation.CreateInput{Key: "new", Name: "New", Enabled: true, Trigger: rule.Trigger, Actions: rule.Actions}
			if _, err := svc.Create(ctx, in); (err == nil) != (tc.want == "") {
				t.Errorf("saved enabled: %v", err)
			}
			in.Enabled = false
			if _, err := svc.Create(ctx, in); err != nil {
				t.Errorf("saved disabled: %v", err)
			}

			inTx := func(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }
			for range 3 {
				if err := svc.ScanWIPRules(ctx, archived, inTx); err != nil {
					t.Fatal(err)
				}
			}
			if tc.want == "" {
				if len(repo.runOrder) != 0 {
					t.Error("a rule without a problem has a run")
				}
				return
			}
			if len(repo.runOrder) != 1 || !strings.Contains(repo.runs[repo.runOrder[0]].Error, tc.want) {
				t.Errorf("%d runs, want one that says %q", len(repo.runOrder), tc.want)
			}
		})
	}
}

func TestStartingAWIPLimitRuleIgnoresColumnsThatAreOverAlready(t *testing.T) {
	ctx := appctx.WithIdentity(context.Background(), appctx.IdentityContext{ID: execPerson, TenantID: "t1", Type: appctx.ActorHuman})
	k := newKanban()
	rule := wipRule(``)
	rule.Enabled = false
	svc, repo := wipService(k, rule)
	k.put(1, wipBoard, "doing", `{}`)
	k.put(2, wipBoard, "doing", `{}`)
	in := appautomation.CreateInput{Name: "Rule", Enabled: true, Trigger: rule.Trigger, Actions: rule.Actions}
	if _, err := svc.Update(ctx, "t1", "r", in); err != nil {
		t.Fatal(err)
	}
	if want := []dautomation.WIPColumn{{BoardID: wipBoard, ColumnKey: "doing"}}; !slices.Equal(repo.wipOver, want) {
		t.Fatalf("noted %v, want %v", repo.wipOver, want)
	}
	if err := svc.HandleEvent(ctx, k.put(3, wipBoard, "doing", `{}`)); err != nil {
		t.Fatal(err)
	}
	if len(repo.runOrder) != 0 {
		t.Error("the rule ran for a column that was over before it started")
	}

	preview, err := svc.DryRun(ctx, "t1", "r", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := preview.(*appautomation.WIPPreview)
	if got.Total != 4 || got.Over != 1 || got.Columns[0] != (appautomation.WIPMatch{BoardID: wipBoard, BoardName: "Team",
		ColumnKey: "doing", ColumnLabel: "Doing", Count: 3, Limit: 1, Over: true}) {
		t.Errorf("preview = %+v", got)
	}
	if len(repo.runOrder) != 0 {
		t.Error("the dry run recorded a run")
	}
}

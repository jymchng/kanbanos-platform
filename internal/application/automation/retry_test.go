package automation_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	appautomation "github.com/kanbanos/platform/internal/application/automation"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func retryDef() dautomation.Definition {
	return dautomation.Definition{
		ID:       "auto-retry",
		TenantID: "t1",
		Key:      "retry",
		Name:     "retry",
		Enabled:  true,
		Trigger:  dautomation.TriggerSpec{Type: dautomation.TriggerWorkflowTransition},
		Actions: []dautomation.Action{
			{Type: dautomation.ActionAddTag, Config: json.RawMessage(`{"tag_key":"triage"}`)},
			{Type: dautomation.ActionCreateComment, Config: json.RawMessage(`{"body":"noted"}`)},
		},
	}
}

func TestRetryRunsOnlyFailedActions(t *testing.T) {
	repo := &fakeAutoRepo{enabled: []dautomation.Definition{retryDef()}}
	exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{dautomation.ActionAddTag: "tag service down"}}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec)
	ctx := context.Background()

	if err := svc.HandleEvent(ctx, transitionEvent(`{"to_state":"done"}`)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	original := repo.runs[repo.runOrder[0]]
	if original.Status != "failed" || len(original.ActionResults) != 2 {
		t.Fatalf("original run = %+v, want a failed run with two action results", original)
	}
	if original.ActionResults[0].Index != 0 || original.ActionResults[0].Status != "failed" ||
		original.ActionResults[1].Index != 1 || original.ActionResults[1].Status != "completed" {
		t.Fatalf("action results = %+v", original.ActionResults)
	}

	exec.failOn = nil
	before := len(exec.calls)
	retried, err := svc.RetryRun(ctx, "t1", "auto-retry", original.ID)
	if err != nil {
		t.Fatalf("RetryRun: %v", err)
	}
	if retried.OriginRunID != original.ID || retried.Kind != "retry" {
		t.Errorf("retry link = %q/%q, want %q/retry", retried.OriginRunID, retried.Kind, original.ID)
	}
	if len(retried.ActionResults) != 1 || retried.ActionResults[0].Index != 0 ||
		retried.ActionResults[0].ActionType != dautomation.ActionAddTag {
		t.Errorf("retry results = %+v, want only action 0", retried.ActionResults)
	}
	if len(exec.calls) != before+1 || exec.calls[len(exec.calls)-1] != string(dautomation.ActionAddTag) {
		t.Errorf("executor calls = %v, want one more add_tag only", exec.calls[before:])
	}
}

func TestRetryRejectsCompletedRun(t *testing.T) {
	repo := &fakeAutoRepo{enabled: []dautomation.Definition{retryDef()}}
	exec := &fakeExecutor{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec)
	ctx := context.Background()

	if err := svc.HandleEvent(ctx, transitionEvent(`{"to_state":"done"}`)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	original := repo.runs[repo.runOrder[0]]
	if _, err := svc.RetryRun(ctx, "t1", "auto-retry", original.ID); err == nil {
		t.Fatal("RetryRun on a completed run must fail")
	}
}

func TestReplayDryRunFirstThenAllActions(t *testing.T) {
	repo := &fakeAutoRepo{enabled: []dautomation.Definition{retryDef()}}
	exec := &fakeExecutor{}
	svc := appautomation.NewService(repo, policytest.AllowAll{}, exec)
	ctx := context.Background()

	if err := svc.HandleEvent(ctx, transitionEvent(`{"to_state":"done"}`)); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	original := repo.runs[repo.runOrder[0]]
	before := len(exec.calls)

	preview, err := svc.ReplayRun(ctx, "t1", "auto-retry", original.ID, true)
	if err != nil {
		t.Fatalf("ReplayRun dry: %v", err)
	}
	if !preview.DryRun || preview.Kind != "replay" || preview.OriginRunID != original.ID || len(preview.ActionResults) != 2 {
		t.Errorf("preview = %+v, want a linked dry replay of both actions", preview)
	}
	for _, result := range preview.ActionResults {
		if result.Status != "skipped" {
			t.Errorf("preview action %d status = %q, want skipped", result.Index, result.Status)
		}
	}
	if len(exec.calls) != before {
		t.Errorf("dry replay executed %d actions", len(exec.calls)-before)
	}

	actual, err := svc.ReplayRun(ctx, "t1", "auto-retry", original.ID, false)
	if err != nil {
		t.Fatalf("ReplayRun: %v", err)
	}
	if actual.DryRun || actual.Kind != "replay" || actual.OriginRunID != original.ID {
		t.Errorf("actual replay = %+v", actual)
	}
	if len(actual.ActionResults) != 2 || len(exec.calls) != before+2 {
		t.Errorf("replay actions = %d, executor calls = %d, want 2 and %d", len(actual.ActionResults), len(exec.calls), before+2)
	}
}

func TestRetryRefusesWhenTheRuleHasAnotherActionThere(t *testing.T) {
	for name, tc := range map[string]struct {
		actions []dautomation.Action
		want    string
	}{
		"other type": {[]dautomation.Action{{Type: dautomation.ActionRemoveTag}, {Type: dautomation.ActionCreateComment}}, "action 1 was add_tag and is now remove_tag"},
		"removed":    {nil, "action 1 (add_tag) no longer exists"},
	} {
		t.Run(name, func(t *testing.T) {
			repo := &fakeAutoRepo{enabled: []dautomation.Definition{retryDef()}}
			exec := &fakeExecutor{failOn: map[dautomation.ActionType]string{dautomation.ActionAddTag: "tag service down"}}
			svc := appautomation.NewService(repo, policytest.AllowAll{}, exec)
			if err := svc.HandleEvent(context.Background(), transitionEvent(`{"to_state":"done"}`)); err != nil {
				t.Fatal(err)
			}
			repo.enabled[0].Actions = tc.actions
			before := len(exec.calls)
			_, err := svc.RetryRun(context.Background(), "t1", "auto-retry", repo.runOrder[0])
			if !apperrors.Is(err, apperrors.CodeValidation) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want a validation error saying %q", err, tc.want)
			}
			if len(exec.calls) != before || len(repo.runOrder) != 1 {
				t.Errorf("a refused retry ran %d actions and recorded %d runs", len(exec.calls)-before, len(repo.runOrder)-1)
			}
		})
	}
}

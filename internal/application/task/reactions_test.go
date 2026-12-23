package task_test

import (
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

func engagementService(repo *fakeTaskRepo) *apptask.Service {
	return apptask.NewService(repo, &fakeWorkflows{}, &fakeTaskTypes{},
		&allowEnforcer{}, &fakeEvents{}, &passthroughTx{}, nil)
}

func TestToggleReactionTaskAndComment(t *testing.T) {
	task := &dtask.Task{ID: "task-1", TenantID: "t1", WorkspaceID: "w1", Title: "React"}
	repo := &fakeTaskRepo{
		created:  []*dtask.Task{task},
		comments: []dtask.Comment{{ID: "comment-1", TenantID: "t1", TaskID: "task-1", Body: "hi"}},
	}
	svc := engagementService(repo)

	got, err := svc.ToggleReaction(identityCtx(), "t1", "task-1",
		apptask.ReactionInput{TargetType: "task", TargetID: "task-1", Emoji: "👍"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Emoji != "👍" {
		t.Fatalf("reactions = %+v", got)
	}
	got, err = svc.ToggleReaction(identityCtx(), "t1", "task-1",
		apptask.ReactionInput{TargetType: "task", TargetID: "task-1", Emoji: "👍"})
	if err != nil || len(got) != 0 {
		t.Fatalf("toggle off = %+v, %v", got, err)
	}
	got, err = svc.ToggleReaction(identityCtx(), "t1", "task-1",
		apptask.ReactionInput{TargetType: "comment", TargetID: "comment-1", Emoji: "🎉"})
	if err != nil || len(got) != 1 || got[0].TargetType != "comment" {
		t.Fatalf("comment reaction = %+v, %v", got, err)
	}
}

func TestToggleReactionValidation(t *testing.T) {
	task := &dtask.Task{ID: "task-1", TenantID: "t1", WorkspaceID: "w1", Title: "React"}
	repo := &fakeTaskRepo{created: []*dtask.Task{task}}
	svc := engagementService(repo)
	cases := []apptask.ReactionInput{
		{TargetType: "board", TargetID: "task-1", Emoji: "👍"},
		{TargetType: "task", TargetID: "other", Emoji: "👍"},
		{TargetType: "task", TargetID: "task-1", Emoji: ""},
		{TargetType: "comment", TargetID: "missing", Emoji: "👍"},
	}
	for _, in := range cases {
		if _, err := svc.ToggleReaction(identityCtx(), "t1", "task-1", in); err == nil {
			t.Errorf("input %+v was accepted", in)
		}
	}
}

func TestTimelineValidatesKindsAndPages(t *testing.T) {
	task := &dtask.Task{ID: "task-1", TenantID: "t1", WorkspaceID: "w1", Title: "Timeline"}
	repo := &fakeTaskRepo{
		created:     []*dtask.Task{task},
		timeline:    []dtask.TimelineEntry{{ID: "e1", Kind: dtask.TimelineState, Title: "backlog → done"}},
		timelineTot: 5,
	}
	svc := engagementService(repo)
	page, err := svc.Timeline(identityCtx(), "t1", "task-1",
		dtask.TimelineFilter{Kinds: []string{dtask.TimelineState}}, pagination.PageRequest{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Total != 5 {
		t.Fatalf("page = %+v", page)
	}
	_, err = svc.Timeline(identityCtx(), "t1", "task-1",
		dtask.TimelineFilter{Kinds: []string{"nonsense"}}, pagination.PageRequest{})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("unknown kind err = %v", err)
	}
}

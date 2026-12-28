package http

import (
	"context"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	appactivity "github.com/kanbanos/platform/internal/application/activity"
	appboard "github.com/kanbanos/platform/internal/application/board"
	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	dactivity "github.com/kanbanos/platform/internal/domain/activity"
	dboard "github.com/kanbanos/platform/internal/domain/board"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/authx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

type feedBoards struct{ appboard.Repository }

func (feedBoards) GetDefinition(_ context.Context, _, boardID string) (*dboard.BoardDefinition, error) {
	if boardID != "board-1" && boardID != "board-2" {
		return nil, apperrors.NotFound("board not found")
	}
	node := "node-of-" + boardID
	return &dboard.BoardDefinition{ID: boardID, WorkspaceID: "w1", OwnerNodeID: &node}, nil
}

type feedPolicies struct{ apppolicy.Repository }

func (feedPolicies) MembershipsForIdentity(_ context.Context, _, identityID string) ([]apppolicy.MembershipRow, error) {
	viewer := []string{"viewer"}
	return map[string][]apppolicy.MembershipRow{
		"tenant-viewer":  {{ResourceType: "tenant", RoleKeys: viewer}},
		"tenant-no-role": {{ResourceType: "tenant"}},
		"board-1-viewer": {{ResourceType: "board", ResourceID: "board-1", WorkspaceID: "w1", RoleKeys: viewer}},
		"board-2-viewer": {{ResourceType: "board", ResourceID: "board-2", WorkspaceID: "w1", RoleKeys: viewer}},
		"node-1-viewer":  {{ResourceType: "hierarchy_node", ResourceID: "node-of-board-1", WorkspaceID: "w1", RoleKeys: viewer}},
	}[identityID], nil
}

func (feedPolicies) ListRules(context.Context, string) ([]dpolicy.Rule, error) { return nil, nil }

func (feedPolicies) RolesByKeys(_ context.Context, _ string, keys []string) ([]dpolicy.Role, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	return []dpolicy.Role{{Key: "viewer", Permissions: []string{dpolicy.ActionView}}}, nil
}

func (feedPolicies) Placement(_ context.Context, _ string, ref apppolicy.PlaceRef) (apppolicy.Placement, error) {
	node := "node-of-" + ref.BoardID
	return apppolicy.Placement{NodePath: []string{ref.NodeID}, BoardID: ref.BoardID, BoardNodePath: []string{node}, WorkspaceID: "w1"}, nil
}

type countingFeed struct {
	queries  int
	lastSkip bool
}

func (f *countingFeed) BoardFeed(_ context.Context, _, _ string, _ dpolicy.ReadScope, _ pagination.PageRequest, skipCount bool) ([]dactivity.Entry, int64, error) {
	f.queries++
	f.lastSkip = skipCount
	return nil, 0, nil
}

func TestBoardActivityRequiresAccessToTheBoard(t *testing.T) {
	for _, tc := range []struct {
		caller, board, query string
		want                 int
		wantSkip             bool
	}{
		{"tenant-viewer", "board-1", "", http.StatusOK, true},
		{"tenant-viewer", "board-1", "?count=exact", http.StatusOK, false},
		{"board-1-viewer", "board-1", "", http.StatusOK, true},
		{"node-1-viewer", "board-1", "", http.StatusOK, true},
		{"board-2-viewer", "board-1", "", http.StatusForbidden, false},
		{"node-1-viewer", "board-2", "", http.StatusForbidden, false},
		{"tenant-no-role", "board-1", "", http.StatusForbidden, false},
		{"stranger", "board-1", "", http.StatusForbidden, false},
		{"tenant-viewer", "missing", "", http.StatusNotFound, false},
	} {
		t.Run(tc.caller+" reads "+tc.board+tc.query, func(t *testing.T) {
			feed := &countingFeed{}
			h := NewServer(Config{AuthSecret: "test"}, ServerDeps{
				Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
				Boards:   appboard.NewService(feedBoards{}, nil, nil, apppolicy.NewService(feedPolicies{})),
				Activity: appactivity.NewService(feed, policytest.AllowAll{}),
			}).Handler()
			token, err := authx.IssueToken([]byte("test"), map[string]any{
				authx.ClaimSub: tc.caller, authx.ClaimTenant: "t1", authx.ClaimType: "human",
			}, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodGet, "/api/v1/boards/"+tc.board+"/activity"+tc.query, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Errorf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body)
			}
			wantQueries := 0
			if tc.want == http.StatusOK {
				wantQueries = 1
			}
			if feed.queries != wantQueries {
				t.Errorf("feed queries = %d, want %d", feed.queries, wantQueries)
			}
			if wantQueries > 0 && feed.lastSkip != tc.wantSkip {
				t.Errorf("skipCount = %v, want %v", feed.lastSkip, tc.wantSkip)
			}
		})
	}
}

func (feedPolicies) LimitsReading(context.Context, string) (bool, error) { return false, nil }

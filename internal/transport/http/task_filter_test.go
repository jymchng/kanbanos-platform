package http

import (
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TestTaskFilterFromQueryApproximateCount locks in when a listing may skip the
// exact COUNT(*): board views by default, with count=exact as the opt-out.
// Narrowing filters still leave the final decision to the repository.
func TestTaskFilterFromQueryApproximateCount(t *testing.T) {
	cases := []struct {
		name string
		url  string
		want bool
	}{
		{"board view", "/api/v1/tasks?board_id=e0000000-0000-4000-8000-000000000001", true},
		{"board view with a narrowing filter", "/api/v1/tasks?board_id=e0000000-0000-4000-8000-000000000001&state=backlog", true},
		{"explicit exact count", "/api/v1/tasks?board_id=e0000000-0000-4000-8000-000000000001&count=exact", false},
		{"workspace listing stays exact", "/api/v1/tasks?workspace_id=b0000000-0000-4000-8000-000000000001", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := taskFilterFromQuery(httptest.NewRequest("GET", tc.url, nil))
			if err != nil {
				t.Fatalf("taskFilterFromQuery: %v", err)
			}
			if f.ApproximateTotal != tc.want {
				t.Errorf("ApproximateTotal = %v, want %v", f.ApproximateTotal, tc.want)
			}
		})
	}
}

// documentedTaskListParams reads the query parameters of GET /tasks from the
// specification.
func documentedTaskListParams(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("../../../api/openapi/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	type param struct {
		Name string
		Ref  string `yaml:"$ref"`
	}
	var spec struct {
		Paths map[string]struct {
			Get struct{ Parameters []param }
		}
		Components struct{ Parameters map[string]param }
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range spec.Paths["/api/v1/tasks"].Get.Parameters {
		if p.Ref != "" {
			p = spec.Components.Parameters[p.Ref[strings.LastIndex(p.Ref, "/")+1:]]
		}
		names = append(names, p.Name)
	}
	slices.Sort(names)
	return names
}

// TestTaskListParameters: GET /tasks knows exactly the parameters that the
// specification lists, and every filter among them reaches the task filter.
func TestTaskListParameters(t *testing.T) {
	if got := documentedTaskListParams(t); !slices.Equal(got, taskListParams) {
		t.Errorf("specification lists %v\nthe handler reads %v", got, taskListParams)
	}
	const board = "/api/v1/tasks?board_id=e0000000-0000-4000-8000-000000000001"
	plain, err := taskFilterFromQuery(httptest.NewRequest("GET", board, nil))
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{
		"blocked": "true", "cancelled": "true", "unassigned": "true", "include_cancelled_archived": "true",
		"count": "exact", "sort": "votes", "order": "asc", "min_votes": "1",
		"due_after": "2026-01-01T00:00:00Z", "due_before": "2026-01-01T00:00:00Z",
	}
	for _, name := range taskListParams {
		if slices.Contains([]string{"board_id", "cursor", "limit", "offset"}, name) {
			continue // the baseline, and paging
		}
		value := values[name]
		if value == "" {
			value = "a0000000-0000-4000-8000-000000000001"
		}
		f, err := taskFilterFromQuery(httptest.NewRequest("GET", board+"&"+name+"="+value, nil))
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if reflect.DeepEqual(f, plain) {
			t.Errorf("%s is documented but has no effect", name)
		}
	}
}

func TestTaskListRefusesMalformedIDs(t *testing.T) {
	const valid = "a0000000-0000-4000-8000-000000000001"
	for _, name := range []string{"component_id", "affects_version_id", "fix_version_id", "milestone"} {
		rec := serveTaskList(t, listServer(t, &listTaskRepo{}), "/api/v1/tasks?"+name+"="+valid+"&"+name+"=v1.2")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), name+" must be a UUID") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
		// An empty value means no filter, as for the other parameters.
		if rec := serveTaskList(t, listServer(t, &listTaskRepo{}), "/api/v1/tasks?"+name+"="); rec.Code != http.StatusOK {
			t.Errorf("empty %s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestTaskFindHasOnePage(t *testing.T) {
	for _, extra := range []string{"cursor=x", "offset=10", "sort=priority"} {
		_, err := taskFilterFromQuery(httptest.NewRequest("GET", "/api/v1/tasks?find=login&"+extra, nil))
		if err == nil || !strings.Contains(err.Error(), "find returns one page") {
			t.Errorf("find with %s: %v", extra, err)
		}
	}
}

func TestTaskListNamesUnknownParameters(t *testing.T) {
	cursor := "&cursor=" + pagination.NumberCursor{Number: 8, ID: "9f8e7d6c-0000-4000-8000-000000000008"}.Encode()
	for query, want := range map[string]any{
		"state=ready&limit=5":                       nil,
		"state=ready" + cursor:                      nil,
		"states=ready&Type=bug&states=done":         []any{"Type", "states"},
		"states=ready&component=x&limit=5" + cursor: []any{"component", "states"},
	} {
		rec := serveTaskList(t, listServer(t, &listTaskRepo{}), "/api/v1/tasks?"+query)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", query, rec.Code, rec.Body)
		}
		meta, _ := decodeEnvelope(t, rec)["meta"].(map[string]any)
		if got := meta["unknown_parameters"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: unknown_parameters = %v, want %v", query, got, want)
		}
	}
}

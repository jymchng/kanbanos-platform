package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakePool struct{}

func (fakePool) TotalConns() int32              { return 7 }
func (fakePool) IdleConns() int32               { return 3 }
func (fakePool) AcquiredConns() int32           { return 4 }
func (fakePool) MaxConns() int32                { return 20 }
func (fakePool) ConstructingConns() int32       { return 1 }
func (fakePool) AcquireCount() int64            { return 11 }
func (fakePool) EmptyAcquireCount() int64       { return 2 }
func (fakePool) AcquireTimeouts() int64         { return 5 }
func (fakePool) AcquireDuration() time.Duration { return 1500 * time.Millisecond }

func TestRouteLabel(t *testing.T) {
	cases := map[string]string{
		"/api/v1/health": "/api/v1/health",
		"/api/v1/tasks/be2ed54f-2d40-4e24-81ea-0e8f195832c6":          "/api/v1/tasks/{id}",
		"/api/v1/tasks/be2ed54f-2d40-4e24-81ea-0e8f195832c6/comments": "/api/v1/tasks/{id}/comments",
		"/api/v1/tasks/123":       "/api/v1/tasks/{id}",
		"/api/v1/tags/for-target": "/api/v1/tags/for-target",
		"/api/v1/boards/e0000000-0000-4000-8000-000000000001/activity": "/api/v1/boards/{id}/activity",
		"": "/",
	}
	for path, want := range cases {
		if got := RouteLabel(path); got != want {
			t.Errorf("RouteLabel(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestMetricsHTTPSeriesAndLabels(t *testing.T) {
	m := NewMetrics()
	m.ObserveHTTP(http.MethodGet, "/api/v1/tasks/{id}", http.StatusOK, 10*time.Millisecond)
	m.ObserveHTTP(http.MethodGet, "/api/v1/tasks/{id}", http.StatusNotFound, 30*time.Millisecond)

	out := m.Gather()
	for _, want := range []string{
		"# TYPE kanbanos_http_requests_total counter",
		`kanbanos_http_requests_total{method="GET",route="/api/v1/tasks/{id}",status="200"} 1`,
		`kanbanos_http_requests_total{method="GET",route="/api/v1/tasks/{id}",status="404"} 1`,
		`kanbanos_http_request_duration_seconds_count{method="GET",route="/api/v1/tasks/{id}"} 2`,
		`kanbanos_http_request_duration_seconds_bucket{method="GET",route="/api/v1/tasks/{id}",le="0.005"} 0`,
		`kanbanos_http_request_duration_seconds_bucket{method="GET",route="/api/v1/tasks/{id}",le="0.05"} 2`,
		`kanbanos_http_request_duration_seconds_bucket{method="GET",route="/api/v1/tasks/{id}",le="+Inf"} 2`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics output missing %q\n%s", want, out)
		}
	}
}

func TestMetricsMCPWorkerOutbox(t *testing.T) {
	m := NewMetrics()
	m.ObserveMCPTool("get_task", "ok", 5*time.Millisecond)
	m.ObserveMCPTool("get_task", "error", 7*time.Millisecond)
	m.ObserveMCPTool("update_task", "ok", time.Millisecond)
	m.ObserveMCPRateLimit("get_task", "allowed")
	m.ObserveMCPRateLimit("get_task", "limited")
	m.ObserveMCPRateLimit("get_task", "limited")
	m.ObserveOutboxBatch("ok", 3, 20*time.Millisecond)
	m.ObserveOutboxBatch("error", 0, 40*time.Millisecond)
	m.IncDueScan()
	m.SetOutboxBacklog(42)

	out := m.Gather()
	for _, want := range []string{
		`kanbanos_mcp_tool_calls_total{tool="get_task",status="ok"} 1`,
		`kanbanos_mcp_tool_calls_total{tool="get_task",status="error"} 1`,
		`kanbanos_mcp_tool_calls_total{tool="update_task",status="ok"} 1`,
		`kanbanos_mcp_tool_duration_seconds_count{tool="get_task"} 2`,
		`kanbanos_mcp_rate_limit_decisions_total{tool="get_task",status="allowed"} 1`,
		`kanbanos_mcp_rate_limit_decisions_total{tool="get_task",status="limited"} 2`,
		`kanbanos_outbox_batches_total{status="ok"} 1`,
		`kanbanos_outbox_batches_total{status="error"} 1`,
		"kanbanos_outbox_events_consumed_total 3",
		"kanbanos_worker_due_scan_runs_total 1",
		"kanbanos_outbox_unpublished_events 42",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics output missing %q\n%s", want, out)
		}
	}
}

func TestMetricsDBPoolCollector(t *testing.T) {
	m := NewMetrics()
	m.SetDBPoolCollector(func() DBPoolStats { return fakePool{} })

	out := m.Gather()
	for _, want := range []string{
		`kanbanos_db_pool_connections{state="total"} 7`,
		`kanbanos_db_pool_acquire_timeouts_total 5`,
		`kanbanos_db_pool_connections{state="idle"} 3`,
		`kanbanos_db_pool_connections{state="acquired"} 4`,
		`kanbanos_db_pool_connections{state="max"} 20`,
		`kanbanos_db_pool_connections{state="constructing"} 1`,
		"kanbanos_db_pool_acquires_total 11",
		"kanbanos_db_pool_empty_acquires_total 2",
		"kanbanos_db_pool_acquire_duration_seconds_total 1.5",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("metrics output missing %q\n%s", want, out)
		}
	}
}

func TestMetricsLabelEscaping(t *testing.T) {
	m := NewMetrics()
	route := "a\"b\\c\nd"
	m.ObserveHTTP(http.MethodGet, route, http.StatusOK, time.Millisecond)
	out := m.Gather()
	want := `route="a\"b\\c\nd"`
	if !strings.Contains(out, want) {
		t.Errorf("metrics output missing escaped label %q\n%s", want, out)
	}
}

func TestMetricsHandler(t *testing.T) {
	m := NewMetrics()
	m.ObserveHTTP(http.MethodGet, "/api/v1/health", http.StatusOK, time.Millisecond)

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /metrics = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("content type = %q, want text/plain", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "# TYPE go_goroutines gauge") {
		t.Errorf("runtime metrics missing:\n%s", body)
	}
	if !strings.Contains(body, `kanbanos_http_requests_total{method="GET",route="/api/v1/health",status="200"} 1`) {
		t.Errorf("request metric missing:\n%s", body)
	}

	rec = httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/metrics", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /metrics = %d, want 405", rec.Code)
	}
}

func TestMetricsMiddleware(t *testing.T) {
	m := NewMetrics()
	handler := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("created"))
	}))

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/be2ed54f-2d40-4e24-81ea-0e8f195832c6/comments", nil)
	handler.ServeHTTP(rec, req)

	out := m.Gather()
	want := `kanbanos_http_requests_total{method="POST",route="/api/v1/tasks/{id}/comments",status="201"} 1`
	if !strings.Contains(out, want) {
		t.Errorf("metrics output missing %q\n%s", want, out)
	}
	if !strings.Contains(out, `kanbanos_http_request_duration_seconds_count{method="POST",route="/api/v1/tasks/{id}/comments"} 1`) {
		t.Errorf("latency histogram missing:\n%s", out)
	}
}

func TestMetricsMiddlewareDefaultsToOK(t *testing.T) {
	m := NewMetrics()
	handler := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("body"))
	}))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
	if !strings.Contains(m.Gather(), `status="200"`) {
		t.Errorf("implicit 200 not recorded:\n%s", m.Gather())
	}
}

func TestMetricsNilSafety(t *testing.T) {
	var m *Metrics
	m.ObserveHTTP(http.MethodGet, "/", http.StatusOK, time.Millisecond)
	m.ObserveMCPTool("get_task", "ok", time.Millisecond)
	m.ObserveOutboxBatch("ok", 1, time.Millisecond)
	m.IncDueScan()
	m.SetOutboxBacklog(1)
	m.SetDBPoolCollector(func() DBPoolStats { return fakePool{} })
	if got := m.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})); got == nil {
		t.Fatal("nil Metrics middleware must return the wrapped handler")
	}
}

func TestMetricsServeDisabled(t *testing.T) {
	m := NewMetrics()
	for _, addr := range []string{"", "off", "disabled"} {
		if err := m.Serve(t.Context(), addr); err != nil {
			t.Errorf("Serve(%q) = %v, want nil", addr, err)
		}
	}
}

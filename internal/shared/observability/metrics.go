// Package observability provides dependency-free, process-local
// observability primitives for KanbanOS: a Prometheus-compatible metrics
// registry (text exposition format) and an OpenTelemetry-compatible tracer
// with OTLP/HTTP JSON export.
//
// Keeping the implementation in the standard library preserves the
// project's minimal dependency policy (pgx and gorilla/websocket only):
// the Prometheus text format and OTLP/HTTP JSON are small, documented wire
// formats that encoding/json and net/http emit directly.
package observability

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// latencyBuckets are Prometheus-style latency buckets in seconds.
var latencyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// DBPoolStats is the subset of database connection-pool counters exported as
// metrics. postgres.PoolStats satisfies it.
type DBPoolStats interface {
	TotalConns() int32
	IdleConns() int32
	AcquiredConns() int32
	MaxConns() int32
	ConstructingConns() int32
	AcquireCount() int64
	EmptyAcquireCount() int64
	AcquireTimeouts() int64
	AcquireDuration() time.Duration
}

// Metrics is a concurrency-safe metrics registry with the platform's
// instrument set pre-registered. The zero value is not usable; call
// NewMetrics. Every method is nil-safe so callers can leave instrumentation
// unconfigured.
type Metrics struct {
	httpRequests   *counterVec
	httpDuration   *histogramVec
	mcpToolCalls   *counterVec
	mcpToolLatency *histogramVec
	mcpRateLimits  *counterVec
	outboxBatches  *counterVec
	outboxEvents   *counter
	outboxLatency  *histogram
	dueScanRuns    *counter
	outboxBacklog  *gauge
	stepFailures   *counterVec
	stepsGivenUp   *gauge

	mu        sync.Mutex
	dbPool    func() DBPoolStats
	startTime time.Time
}

// NewMetrics builds a registry with all platform instruments registered.
func NewMetrics() *Metrics {
	return &Metrics{
		httpRequests: newCounterVec(
			"kanbanos_http_requests_total",
			"HTTP requests handled, by method, normalized route and status code.",
			"method", "route", "status"),
		httpDuration: newHistogramVec(
			"kanbanos_http_request_duration_seconds",
			"HTTP request latency in seconds, by method and normalized route.",
			[]string{"method", "route"}),
		mcpToolCalls: newCounterVec(
			"kanbanos_mcp_tool_calls_total",
			"MCP tool invocations, by tool name and status.",
			"tool", "status"),
		mcpToolLatency: newHistogramVec(
			"kanbanos_mcp_tool_duration_seconds",
			"MCP tool invocation latency in seconds, by tool name.",
			[]string{"tool"}),
		mcpRateLimits: newCounterVec(
			"kanbanos_mcp_rate_limit_decisions_total",
			"MCP rate limiter decisions, by tool name and outcome.",
			"tool", "status"),
		outboxBatches: newCounterVec(
			"kanbanos_outbox_batches_total",
			"Outbox consume batches, by result status.",
			"status"),
		outboxEvents: newCounter(
			"kanbanos_outbox_events_consumed_total",
			"Domain events consumed from the transactional outbox."),
		outboxLatency: newHistogram(
			"kanbanos_outbox_consume_duration_seconds",
			"Time spent handling an outbox batch in seconds.",
			latencyBuckets),
		dueScanRuns: newCounter(
			"kanbanos_worker_due_scan_runs_total",
			"Due-date scans run by the background worker."),
		outboxBacklog: newGauge(
			"kanbanos_outbox_unpublished_events",
			"Events waiting in the outbox at the last worker check."),
		stepFailures: newCounterVec(
			"kanbanos_event_step_failures_total",
			"Failed attempts to handle a part of an event, by step.",
			"step"),
		stepsGivenUp: newGauge(
			"kanbanos_event_steps_given_up",
			"Parts of events that the worker no longer tries, at its last check."),
		startTime: time.Now(),
	}
}

// SetDBPoolCollector registers a callback read at scrape time, so pool
// statistics are always current without a background sampler.
func (m *Metrics) SetDBPoolCollector(fn func() DBPoolStats) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.dbPool = fn
	m.mu.Unlock()
}

// ObserveHTTP records one HTTP request.
func (m *Metrics) ObserveHTTP(method, route string, status int, d time.Duration) {
	if m == nil {
		return
	}
	m.httpRequests.With(method, route, strconv.Itoa(status)).Inc()
	m.httpDuration.With(method, route).Observe(d.Seconds())
}

// ObserveMCPTool records one MCP tool invocation.
func (m *Metrics) ObserveMCPTool(tool, status string, d time.Duration) {
	if m == nil {
		return
	}
	m.mcpToolCalls.With(tool, status).Inc()
	m.mcpToolLatency.With(tool).Observe(d.Seconds())
}

// ObserveMCPRateLimit records one rate limiter decision for an MCP tool call.
func (m *Metrics) ObserveMCPRateLimit(tool, status string) {
	if m == nil {
		return
	}
	m.mcpRateLimits.With(tool, status).Inc()
}

// ObserveOutboxBatch records one outbox consume batch.
func (m *Metrics) ObserveOutboxBatch(status string, events int, d time.Duration) {
	if m == nil {
		return
	}
	m.outboxBatches.With(status).Inc()
	m.outboxEvents.Add(float64(events))
	m.outboxLatency.Observe(d.Seconds())
}

// IncDueScan records one due-date scan pass.
func (m *Metrics) IncDueScan() {
	if m == nil {
		return
	}
	m.dueScanRuns.Inc()
}

// IncEventStepFailure counts a failed attempt to handle a part of an event.
func (m *Metrics) IncEventStepFailure(step string) {
	if m == nil {
		return
	}
	m.stepFailures.With(step).Inc()
}

// SetGivenUpEventSteps records how many parts of events wait for a person.
func (m *Metrics) SetGivenUpEventSteps(n int64) {
	if m == nil {
		return
	}
	m.stepsGivenUp.Set(float64(n))
}

// SetOutboxBacklog records the current number of unpublished events.
func (m *Metrics) SetOutboxBacklog(n int64) {
	if m == nil {
		return
	}
	m.outboxBacklog.Set(float64(n))
}

// Gather renders every registered family in the Prometheus text exposition
// format (version 0.0.4).
func (m *Metrics) Gather() string {
	if m == nil {
		return ""
	}
	var b strings.Builder
	m.httpRequests.write(&b)
	m.httpDuration.write(&b)
	m.mcpToolCalls.write(&b)
	m.mcpToolLatency.write(&b)
	m.mcpRateLimits.write(&b)
	m.outboxBatches.write(&b)
	m.outboxEvents.write(&b)
	m.outboxLatency.write(&b)
	m.dueScanRuns.write(&b)
	m.outboxBacklog.write(&b)
	m.stepFailures.write(&b)
	m.stepsGivenUp.write(&b)
	m.writeDBPool(&b)
	m.writeRuntime(&b)
	return b.String()
}

func (m *Metrics) writeDBPool(b *strings.Builder) {
	if m == nil {
		return
	}
	m.mu.Lock()
	collect := m.dbPool
	m.mu.Unlock()
	if collect == nil {
		return
	}
	stats := collect()
	if stats == nil {
		return
	}
	writeHeader(b, "kanbanos_db_pool_connections", "gauge",
		"Database connection pool connections, by state.")
	writeSample(b, "kanbanos_db_pool_connections", map[string]string{"state": "total"}, float64(stats.TotalConns()))
	writeSample(b, "kanbanos_db_pool_connections", map[string]string{"state": "idle"}, float64(stats.IdleConns()))
	writeSample(b, "kanbanos_db_pool_connections", map[string]string{"state": "acquired"}, float64(stats.AcquiredConns()))
	writeSample(b, "kanbanos_db_pool_connections", map[string]string{"state": "max"}, float64(stats.MaxConns()))
	writeSample(b, "kanbanos_db_pool_connections", map[string]string{"state": "constructing"}, float64(stats.ConstructingConns()))

	writeHeader(b, "kanbanos_db_pool_acquires_total", "counter",
		"Successful connection acquisitions from the pool.")
	writeSample(b, "kanbanos_db_pool_acquires_total", nil, float64(stats.AcquireCount()))
	writeHeader(b, "kanbanos_db_pool_empty_acquires_total", "counter",
		"Connection acquisitions that found the pool empty.")
	writeSample(b, "kanbanos_db_pool_empty_acquires_total", nil, float64(stats.EmptyAcquireCount()))
	writeHeader(b, "kanbanos_db_pool_acquire_timeouts_total", "counter",
		"Callers that gave up waiting for a connection because the pool stayed exhausted.")
	writeSample(b, "kanbanos_db_pool_acquire_timeouts_total", nil, float64(stats.AcquireTimeouts()))
	writeHeader(b, "kanbanos_db_pool_acquire_duration_seconds_total", "counter",
		"Total time spent waiting for a pool connection, in seconds.")
	writeSample(b, "kanbanos_db_pool_acquire_duration_seconds_total", nil, stats.AcquireDuration().Seconds())
}

func (m *Metrics) writeRuntime(b *strings.Builder) {
	if m == nil {
		return
	}
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	writeHeader(b, "go_goroutines", "gauge", "Number of goroutines that currently exist.")
	writeSample(b, "go_goroutines", nil, float64(runtime.NumGoroutine()))
	writeHeader(b, "go_memstats_alloc_bytes", "gauge", "Bytes of allocated heap objects.")
	writeSample(b, "go_memstats_alloc_bytes", nil, float64(mem.Alloc))
	writeHeader(b, "go_memstats_heap_inuse_bytes", "gauge", "Bytes in in-use heap spans.")
	writeSample(b, "go_memstats_heap_inuse_bytes", nil, float64(mem.HeapInuse))
	writeHeader(b, "process_start_time_seconds", "gauge", "Start time of the process since unix epoch in seconds.")
	writeSample(b, "process_start_time_seconds", nil, float64(m.startTime.UnixNano())/1e9)
}

// Handler serves the gathered metrics. Only GET and HEAD are allowed.
func (m *Metrics) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = io.WriteString(w, m.Gather())
	})
}

// Serve listens on addr until ctx is cancelled. An empty address, "off" or
// "disabled" turns the endpoint off. It returns http.ErrServerClosed as nil
// after a graceful shutdown.
func (m *Metrics) Serve(ctx context.Context, addr string) error {
	if addr == "" || addr == "off" || addr == "disabled" {
		return nil
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("metrics listen %s: %w", addr, err)
	}
	server := &http.Server{Handler: m.Handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Middleware records request count, status and latency. Route labels are
// normalized (see RouteLabel) to keep series cardinality bounded.
func (m *Metrics) Middleware(next http.Handler) http.Handler {
	if m == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		m.ObserveHTTP(r.Method, RouteLabel(r.URL.Path), rec.status, time.Since(start))
	})
}

// RouteLabel normalizes a request path for use as a metric label: opaque
// identifiers (UUIDs, numeric ids, long hex ids) become "{id}", so
// /api/v1/tasks/be2ed54f-.../comments and /api/v1/tasks/123/comments share
// one series instead of creating unbounded cardinality.
func RouteLabel(path string) string {
	if path == "" {
		return "/"
	}
	segments := strings.Split(path, "/")
	for i, segment := range segments {
		if isOpaqueSegment(segment) {
			segments[i] = "{id}"
		}
	}
	return strings.Join(segments, "/")
}

func isOpaqueSegment(s string) bool {
	if s == "" {
		return false
	}
	allDigits := true
	hexID := len(s) >= 16
	for _, c := range s {
		if c < '0' || c > '9' {
			allDigits = false
		}
		isHex := (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == '-'
		if !isHex {
			hexID = false
		}
	}
	return allDigits || hexID
}

// responseRecorder captures the response status and keeps the wrapped
// writer reachable, so flushing and WebSocket upgrades still work through the
// middleware chain.
type responseRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *responseRecorder) WriteHeader(code int) {
	if r.wroteHeader {
		return
	}
	r.status = code
	r.wroteHeader = true
	r.ResponseWriter.WriteHeader(code)
}

func (r *responseRecorder) Write(p []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(p)
}

func (r *responseRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Flush forwards flushes for handlers that assert http.Flusher.
func (r *responseRecorder) Flush() {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(r.ResponseWriter).Flush()
}

// Hijack hands over the connection for WebSocket upgrades: gorilla/websocket
// asserts http.Hijacker and does not use Unwrap.
func (r *responseRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(r.ResponseWriter).Hijack()
	if err == nil {
		r.status = http.StatusSwitchingProtocols
		r.wroteHeader = true
	}
	return conn, rw, err
}

// --- metric primitives ---------------------------------------------------

type counter struct {
	name, help string
	mu         sync.Mutex
	value      float64
}

func newCounter(name, help string) *counter { return &counter{name: name, help: help} }

func (c *counter) Inc() { c.Add(1) }

func (c *counter) Add(delta float64) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.value += delta
	c.mu.Unlock()
}

func (c *counter) write(b *strings.Builder) {
	if c == nil {
		return
	}
	c.mu.Lock()
	value := c.value
	c.mu.Unlock()
	writeHeader(b, c.name, "counter", c.help)
	writeSample(b, c.name, nil, value)
}

type gauge struct {
	name, help string
	mu         sync.Mutex
	value      float64
}

func newGauge(name, help string) *gauge { return &gauge{name: name, help: help} }

func (g *gauge) Set(value float64) {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.value = value
	g.mu.Unlock()
}

func (g *gauge) write(b *strings.Builder) {
	if g == nil {
		return
	}
	g.mu.Lock()
	value := g.value
	g.mu.Unlock()
	writeHeader(b, g.name, "gauge", g.help)
	writeSample(b, g.name, nil, value)
}

type histogram struct {
	name, help string
	buckets    []float64
	mu         sync.Mutex
	counts     []uint64
	sum        float64
	count      uint64
}

func newHistogram(name, help string, buckets []float64) *histogram {
	return &histogram{name: name, help: help, buckets: buckets, counts: make([]uint64, len(buckets))}
}

func (h *histogram) Observe(value float64) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.count++
	h.sum += value
	for i, bound := range h.buckets {
		if value <= bound {
			h.counts[i]++
		}
	}
}

func (h *histogram) write(b *strings.Builder) {
	if h == nil {
		return
	}
	h.mu.Lock()
	counts := append([]uint64(nil), h.counts...)
	sum, count := h.sum, h.count
	h.mu.Unlock()

	writeHeader(b, h.name, "histogram", h.help)
	for i, bound := range h.buckets {
		writeSample(b, h.name+"_bucket", map[string]string{"le": formatFloat(bound)}, float64(counts[i]))
	}
	writeSample(b, h.name+"_bucket", map[string]string{"le": "+Inf"}, float64(count))
	writeSample(b, h.name+"_sum", nil, sum)
	writeSample(b, h.name+"_count", nil, float64(count))
}

type counterVec struct {
	name, help string
	labelNames []string
	mu         sync.Mutex
	children   map[string]*counterChild
}

type counterChild struct {
	values []string
	value  float64
}

func newCounterVec(name, help string, labelNames ...string) *counterVec {
	return &counterVec{name: name, help: help, labelNames: labelNames, children: map[string]*counterChild{}}
}

func (v *counterVec) With(values ...string) *counterHandle {
	if v == nil {
		return nil
	}
	if len(values) != len(v.labelNames) {
		panic(fmt.Sprintf("observability: counter %s expects %d labels, got %d", v.name, len(v.labelNames), len(values)))
	}
	return &counterHandle{vec: v, key: labelKey(values), values: append([]string(nil), values...)}
}

func (v *counterVec) write(b *strings.Builder) {
	if v == nil {
		return
	}
	writeHeader(b, v.name, "counter", v.help)
	v.mu.Lock()
	keys := make([]string, 0, len(v.children))
	for key := range v.children {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		child := v.children[key]
		writeLabeledSample(b, v.name, v.labelNames, child.values, child.value)
	}
	v.mu.Unlock()
}

type counterHandle struct {
	vec    *counterVec
	key    string
	values []string
}

func (h *counterHandle) Inc() { h.Add(1) }

func (h *counterHandle) Add(delta float64) {
	if h == nil || h.vec == nil {
		return
	}
	v := h.vec
	v.mu.Lock()
	defer v.mu.Unlock()
	child := v.children[h.key]
	if child == nil {
		child = &counterChild{values: h.values}
		v.children[h.key] = child
	}
	child.value += delta
}

type histogramVec struct {
	name, help string
	labelNames []string
	buckets    []float64
	mu         sync.Mutex
	children   map[string]*histogram
}

func newHistogramVec(name, help string, labelNames []string) *histogramVec {
	return &histogramVec{
		name: name, help: help, labelNames: labelNames, buckets: latencyBuckets,
		children: map[string]*histogram{},
	}
}

func (v *histogramVec) With(values ...string) *histogramHandle {
	if v == nil {
		return nil
	}
	if len(values) != len(v.labelNames) {
		panic(fmt.Sprintf("observability: histogram %s expects %d labels, got %d", v.name, len(v.labelNames), len(values)))
	}
	return &histogramHandle{vec: v, key: labelKey(values), values: append([]string(nil), values...)}
}

func (v *histogramVec) write(b *strings.Builder) {
	if v == nil {
		return
	}
	writeHeader(b, v.name, "histogram", v.help)
	v.mu.Lock()
	keys := make([]string, 0, len(v.children))
	for key := range v.children {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	children := make([]*histogram, 0, len(keys))
	values := make([][]string, 0, len(keys))
	for _, key := range keys {
		children = append(children, v.children[key])
		values = append(values, strings.Split(key, labelSeparator))
	}
	v.mu.Unlock()

	for i, h := range children {
		h.mu.Lock()
		counts := append([]uint64(nil), h.counts...)
		sum, count := h.sum, h.count
		h.mu.Unlock()
		for j, bound := range v.buckets {
			writeLabeledSample(b, v.name+"_bucket", append(append([]string(nil), v.labelNames...), "le"),
				append(append([]string(nil), values[i]...), formatFloat(bound)), float64(counts[j]))
		}
		writeLabeledSample(b, v.name+"_bucket", append(append([]string(nil), v.labelNames...), "le"),
			append(append([]string(nil), values[i]...), "+Inf"), float64(count))
		writeLabeledSample(b, v.name+"_sum", v.labelNames, values[i], sum)
		writeLabeledSample(b, v.name+"_count", v.labelNames, values[i], float64(count))
	}
}

type histogramHandle struct {
	vec    *histogramVec
	key    string
	values []string
}

func (h *histogramHandle) Observe(value float64) {
	if h == nil || h.vec == nil {
		return
	}
	v := h.vec
	v.mu.Lock()
	child := v.children[h.key]
	if child == nil {
		child = newHistogram(v.name, v.help, v.buckets)
		v.children[h.key] = child
	}
	v.mu.Unlock()
	child.Observe(value)
}

const labelSeparator = "\x1f"

func labelKey(values []string) string { return strings.Join(values, labelSeparator) }

func writeHeader(b *strings.Builder, name, typ, help string) {
	b.WriteString("# HELP ")
	b.WriteString(name)
	b.WriteString(" ")
	b.WriteString(escapeHelp(help))
	b.WriteString("\n# TYPE ")
	b.WriteString(name)
	b.WriteString(" ")
	b.WriteString(typ)
	b.WriteString("\n")
}

func writeSample(b *strings.Builder, name string, labels map[string]string, value float64) {
	b.WriteString(name)
	if len(labels) > 0 {
		keys := make([]string, 0, len(labels))
		for key := range labels {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		b.WriteString("{")
		for i, key := range keys {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(key)
			b.WriteString(`="`)
			b.WriteString(escapeLabelValue(labels[key]))
			b.WriteString(`"`)
		}
		b.WriteString("}")
	}
	b.WriteString(" ")
	b.WriteString(formatFloat(value))
	b.WriteString("\n")
}

func writeLabeledSample(b *strings.Builder, name string, labelNames, labelValues []string, value float64) {
	b.WriteString(name)
	if len(labelNames) > 0 {
		b.WriteString("{")
		for i, labelName := range labelNames {
			if i > 0 {
				b.WriteString(",")
			}
			b.WriteString(labelName)
			b.WriteString(`="`)
			if i < len(labelValues) {
				b.WriteString(escapeLabelValue(labelValues[i]))
			}
			b.WriteString(`"`)
		}
		b.WriteString("}")
	}
	b.WriteString(" ")
	b.WriteString(formatFloat(value))
	b.WriteString("\n")
}

func formatFloat(value float64) string { return strconv.FormatFloat(value, 'g', -1, 64) }

func escapeHelp(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, "\n", `\n`)
}

func escapeLabelValue(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "\n", `\n`)
	return strings.ReplaceAll(s, `"`, `\"`)
}

package observability

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type fakeExporter struct {
	mu     sync.Mutex
	spans  []SpanData
	closed bool
}

func (f *fakeExporter) ExportSpans(_ context.Context, spans []SpanData) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.spans = append(f.spans, spans...)
	return nil
}

func (f *fakeExporter) Shutdown(context.Context) error {
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func (f *fakeExporter) snapshot() []SpanData {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]SpanData(nil), f.spans...)
}

func TestTracerDisabledIsNoop(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_SDK_DISABLED", "")
	tracer := TracerFromEnv("test-service")
	if tracer.Enabled() {
		t.Fatal("tracer must be disabled without an OTLP endpoint")
	}
	ctx, span := tracer.Start(context.Background(), "noop", SpanKindInternal, String("k", "v"))
	span.SetAttribute("after", "start")
	span.SetStatus(StatusError, "ignored")
	span.RecordError(context.Canceled)
	span.End()
	span.End()
	if _, ok := SpanContextFromContext(ctx); ok {
		t.Fatal("disabled tracer must not install a span context")
	}
	if err := tracer.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown = %v", err)
	}

	var nilTracer *Tracer
	if nilTracer.Enabled() {
		t.Fatal("nil tracer must not be enabled")
	}
	if _, span := nilTracer.Start(context.Background(), "noop", SpanKindInternal); span == nil {
		t.Fatal("nil tracer must return a usable no-op span")
	}
}

func TestTracerEnvEnableAndDisable(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318")
	t.Setenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "")
	t.Setenv("OTEL_SERVICE_NAME", "env-service")
	t.Setenv("OTEL_SERVICE_VERSION", "9.8.7")
	t.Setenv("OTEL_SDK_DISABLED", "")
	tracer := TracerFromEnv("fallback")
	if !tracer.Enabled() {
		t.Fatal("tracer must be enabled when OTEL_EXPORTER_OTLP_ENDPOINT is set")
	}
	if tracer.serviceName != "env-service" || tracer.serviceVersion != "9.8.7" {
		t.Fatalf("resource = %q/%q, want env-service/9.8.7", tracer.serviceName, tracer.serviceVersion)
	}
	if err := tracer.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown = %v", err)
	}

	t.Setenv("OTEL_SDK_DISABLED", "true")
	if TracerFromEnv("fallback").Enabled() {
		t.Fatal("OTEL_SDK_DISABLED=true must force the no-op tracer")
	}
}

func TestTracerExportsSpan(t *testing.T) {
	exporter := &fakeExporter{}
	tracer := NewTracer(Config{ServiceName: "svc", ServiceVersion: "1.2.3", Exporter: exporter})
	_, span := tracer.Start(context.Background(), "unit.op", SpanKindInternal,
		String("string.attr", "value"), Int("int.attr", 3), Bool("bool.attr", true))
	span.SetAttribute("late.attr", 1.5)
	span.SetStatus(StatusError, "boom")
	span.End()
	span.End() // idempotent

	spans := exporter.snapshot()
	if len(spans) != 1 {
		t.Fatalf("exported %d spans, want 1", len(spans))
	}
	got := spans[0]
	if got.Name != "unit.op" || got.Kind != SpanKindInternal {
		t.Errorf("span = %q/%v, want unit.op/internal", got.Name, got.Kind)
	}
	if len(got.TraceID) != 32 || len(got.SpanID) != 16 || got.ParentSpanID != "" {
		t.Errorf("ids = trace %q span %q parent %q", got.TraceID, got.SpanID, got.ParentSpanID)
	}
	if got.Start.IsZero() || got.End.IsZero() || got.End.Before(got.Start) {
		t.Errorf("timestamps not set: %v -> %v", got.Start, got.End)
	}
	if got.Status.Code != StatusError || got.Status.Message != "boom" {
		t.Errorf("status = %+v, want error/boom", got.Status)
	}
	attrs := attributeMap(got.Attributes)
	if attrs["string.attr"] != "value" || attrs["int.attr"] != int64(3) || attrs["bool.attr"] != true || attrs["late.attr"] != 1.5 {
		t.Errorf("attributes = %#v", attrs)
	}
	if err := tracer.Shutdown(context.Background()); err != nil || !exporter.closed {
		t.Errorf("Shutdown = %v closed=%v", err, exporter.closed)
	}
}

func TestPropagation(t *testing.T) {
	const (
		traceID  = "4bf92f3577b34da6a3ce929d0e0e4736"
		parentID = "00f067aa0ba902b7"
	)
	exporter := &fakeExporter{}
	tracer := NewTracer(Config{Exporter: exporter})

	header := http.Header{}
	header.Set("traceparent", "00-"+traceID+"-"+parentID+"-01")
	ctx := ExtractHTTP(context.Background(), header)
	ctx, span := tracer.Start(ctx, "child", SpanKindServer)
	defer span.End()

	out := http.Header{}
	InjectHTTP(ctx, out)
	traceparent := out.Get("traceparent")
	parts := strings.Split(traceparent, "-")
	if len(parts) != 4 || parts[1] != traceID || parts[2] == parentID || parts[3] != "01" {
		t.Fatalf("injected traceparent = %q", traceparent)
	}

	span.End()
	spans := exporter.snapshot()
	if len(spans) != 1 {
		t.Fatalf("exported %d spans, want 1", len(spans))
	}
	if spans[0].TraceID != traceID || spans[0].ParentSpanID != parentID {
		t.Errorf("parent linkage = trace %q parent %q, want %q/%q",
			spans[0].TraceID, spans[0].ParentSpanID, traceID, parentID)
	}
}

func TestParseTraceparent(t *testing.T) {
	const valid = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	if sc, ok := parseTraceparent(valid); !ok || !sc.Sampled {
		t.Fatalf("valid traceparent rejected: %+v %v", sc, ok)
	}
	if _, ok := parseTraceparent("00-00000000000000000000000000000000-00f067aa0ba902b7-01"); ok {
		t.Error("all-zero trace id accepted")
	}
	if _, ok := parseTraceparent("00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01"); ok {
		t.Error("all-zero span id accepted")
	}
	for _, bad := range []string{"", "garbage", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7", "ff-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"} {
		if _, ok := parseTraceparent(bad); ok {
			t.Errorf("invalid traceparent %q accepted", bad)
		}
	}
}

func TestTracerMiddlewareSpan(t *testing.T) {
	const (
		traceID  = "4bf92f3577b34da6a3ce929d0e0e4736"
		parentID = "00f067aa0ba902b7"
	)
	exporter := &fakeExporter{}
	tracer := NewTracer(Config{Exporter: exporter})
	handler := tracer.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := SpanContextFromContext(r.Context()); !ok {
			t.Error("handler context is missing the span")
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks/be2ed54f-2d40-4e24-81ea-0e8f195832c6", nil)
	req.Header.Set("traceparent", "00-"+traceID+"-"+parentID+"-01")
	handler.ServeHTTP(httptest.NewRecorder(), req)

	spans := exporter.snapshot()
	if len(spans) != 1 {
		t.Fatalf("exported %d spans, want 1", len(spans))
	}
	got := spans[0]
	if got.Name != "GET /api/v1/tasks/{id}" {
		t.Errorf("span name = %q", got.Name)
	}
	if got.Kind != SpanKindServer || got.TraceID != traceID || got.ParentSpanID != parentID {
		t.Errorf("span = kind %v trace %q parent %q", got.Kind, got.TraceID, got.ParentSpanID)
	}
	attrs := attributeMap(got.Attributes)
	if attrs["http.route"] != "/api/v1/tasks/{id}" || attrs["http.response.status_code"] != int64(500) {
		t.Errorf("attributes = %#v", attrs)
	}
	if got.Status.Code != StatusError {
		t.Errorf("status = %+v, want error", got.Status)
	}
}

func TestTracerMiddlewareDisabledDoesNotExport(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	t.Setenv("OTEL_SDK_DISABLED", "")
	tracer := TracerFromEnv("test")
	handler := tracer.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
}

func TestTracesEndpoint(t *testing.T) {
	cases := map[string]string{
		"http://localhost:4318":               "http://localhost:4318/v1/traces",
		"http://localhost:4318/":              "http://localhost:4318/v1/traces",
		"http://localhost:4318/v1/traces":     "http://localhost:4318/v1/traces",
		"collector:4318":                      "http://collector:4318/v1/traces",
		"https://collector.example.com/otlp/": "https://collector.example.com/otlp/v1/traces",
	}
	for in, want := range cases {
		if got := tracesEndpoint(in); got != want {
			t.Errorf("tracesEndpoint(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOTLPExporterPostsJSON(t *testing.T) {
	type capture struct {
		path        string
		contentType string
		body        []byte
	}
	captured := make(chan capture, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		captured <- capture{path: r.URL.Path, contentType: r.Header.Get("Content-Type"), body: body}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tracer := NewTracer(Config{ServiceName: "kanbanos-test", ServiceVersion: "2.3.4", Endpoint: srv.URL})
	_, span := tracer.Start(context.Background(), "otlp.op", SpanKindClient,
		String("http.request.method", "GET"))
	span.End()
	if err := tracer.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown = %v", err)
	}

	got := <-captured
	if got.path != "/v1/traces" {
		t.Errorf("export path = %q, want /v1/traces", got.path)
	}
	if got.contentType != "application/json" {
		t.Errorf("content type = %q", got.contentType)
	}

	var payload struct {
		ResourceSpans []struct {
			Resource struct {
				Attributes []struct {
					Key   string `json:"key"`
					Value struct {
						StringValue string `json:"stringValue"`
					} `json:"value"`
				} `json:"attributes"`
			} `json:"resource"`
			ScopeSpans []struct {
				Spans []struct {
					Name   string `json:"name"`
					Kind   int    `json:"kind"`
					SpanID string `json:"spanId"`
				} `json:"spans"`
			} `json:"scopeSpans"`
		} `json:"resourceSpans"`
	}
	if err := json.Unmarshal(got.body, &payload); err != nil {
		t.Fatalf("payload is not JSON: %v\n%s", err, got.body)
	}
	if len(payload.ResourceSpans) != 1 || len(payload.ResourceSpans[0].ScopeSpans) != 1 || len(payload.ResourceSpans[0].ScopeSpans[0].Spans) != 1 {
		t.Fatalf("unexpected payload shape: %s", got.body)
	}
	resource := map[string]string{}
	for _, attr := range payload.ResourceSpans[0].Resource.Attributes {
		resource[attr.Key] = attr.Value.StringValue
	}
	if resource["service.name"] != "kanbanos-test" || resource["service.version"] != "2.3.4" {
		t.Errorf("resource attributes = %#v", resource)
	}
	exported := payload.ResourceSpans[0].ScopeSpans[0].Spans[0]
	if exported.Name != "otlp.op" || exported.Kind != int(SpanKindClient) || len(exported.SpanID) != 16 {
		t.Errorf("exported span = %+v", exported)
	}
}

func attributeMap(attrs []Attribute) map[string]any {
	out := make(map[string]any, len(attrs))
	for _, attr := range attrs {
		out[attr.Key] = attr.Value
	}
	return out
}

package observability

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// DefaultServiceVersion is reported as service.version when no version is
// configured.
const DefaultServiceVersion = "1.1.0"

// Kind mirrors the OpenTelemetry span kind enum (OTLP numeric values).
type Kind int

// Span kinds.
const (
	SpanKindUnspecified Kind = 0
	SpanKindInternal    Kind = 1
	SpanKindServer      Kind = 2
	SpanKindClient      Kind = 3
	SpanKindProducer    Kind = 4
	SpanKindConsumer    Kind = 5
)

// StatusCode mirrors the OpenTelemetry span status codes.
type StatusCode int

// Span status codes.
const (
	StatusUnset StatusCode = 0
	StatusOK    StatusCode = 1
	StatusError StatusCode = 2
)

// Attribute is one span attribute.
type Attribute struct {
	Key   string
	Value any
}

// String returns a string attribute.
func String(key, value string) Attribute { return Attribute{Key: key, Value: value} }

// Int returns an integer attribute.
func Int(key string, value int64) Attribute { return Attribute{Key: key, Value: value} }

// Float returns a floating-point attribute.
func Float(key string, value float64) Attribute { return Attribute{Key: key, Value: value} }

// Bool returns a boolean attribute.
func Bool(key string, value bool) Attribute { return Attribute{Key: key, Value: value} }

// Status is a span status.
type Status struct {
	Code    StatusCode
	Message string
}

// SpanData is a finished span, the unit handed to exporters.
type SpanData struct {
	TraceID      string
	SpanID       string
	ParentSpanID string
	Name         string
	Kind         Kind
	Start        time.Time
	End          time.Time
	Attributes   []Attribute
	Status       Status
}

// Exporter receives finished spans. Implementations must be safe for
// concurrent use and must not block the request path for long.
type Exporter interface {
	ExportSpans(ctx context.Context, spans []SpanData) error
	Shutdown(ctx context.Context) error
}

// SpanContext identifies an active or remote span in a trace.
type SpanContext struct {
	TraceID string
	SpanID  string
	Sampled bool
}

type spanContextKey struct{}
type remoteParentKey struct{}

// SpanContextFromContext returns the current span context, if any.
func SpanContextFromContext(ctx context.Context) (SpanContext, bool) {
	if ctx == nil {
		return SpanContext{}, false
	}
	sc, ok := ctx.Value(spanContextKey{}).(SpanContext)
	return sc, ok
}

// ContextWithSpanContext returns ctx with sc as the parent of the spans started
// from it.
func ContextWithSpanContext(ctx context.Context, sc SpanContext) context.Context {
	return context.WithValue(ctx, spanContextKey{}, sc)
}

// Config configures a Tracer.
type Config struct {
	ServiceName    string
	ServiceVersion string
	// Endpoint is the OTLP/HTTP collector base URL. Span export is disabled
	// when it is empty and no Exporter is supplied.
	Endpoint string
	// Exporter overrides the OTLP exporter (tests, custom sinks).
	Exporter Exporter
}

// Tracer creates spans and hands finished ones to an exporter. A nil or
// disabled Tracer is a no-op.
type Tracer struct {
	serviceName    string
	serviceVersion string
	exporter       Exporter
	enabled        bool
}

// NewTracer builds a tracer. Tracing is enabled only when an exporter is
// supplied or an OTLP endpoint is configured; otherwise every operation is a
// no-op. OTEL_SDK_DISABLED=true forces the no-op tracer.
func NewTracer(cfg Config) *Tracer {
	name := cfg.ServiceName
	if name == "" {
		name = "kanbanos"
	}
	version := cfg.ServiceVersion
	if version == "" {
		version = DefaultServiceVersion
	}
	t := &Tracer{serviceName: name, serviceVersion: version}
	if os.Getenv("OTEL_SDK_DISABLED") == "true" {
		return t
	}
	if cfg.Exporter != nil {
		t.exporter = cfg.Exporter
		t.enabled = true
		return t
	}
	if cfg.Endpoint != "" {
		t.exporter = NewOTLPExporter(cfg.Endpoint, name, version)
		t.enabled = true
	}
	return t
}

// TracerFromEnv builds a tracer from the standard OpenTelemetry environment
// variables: OTEL_EXPORTER_OTLP_ENDPOINT (or the traces-specific override),
// OTEL_SERVICE_NAME, OTEL_SERVICE_VERSION and OTEL_SDK_DISABLED.
func TracerFromEnv(serviceName string) *Tracer {
	name := os.Getenv("OTEL_SERVICE_NAME")
	if name == "" {
		name = serviceName
	}
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if traces := os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"); traces != "" {
		endpoint = traces
	}
	return NewTracer(Config{
		ServiceName:    name,
		ServiceVersion: os.Getenv("OTEL_SERVICE_VERSION"),
		Endpoint:       endpoint,
	})
}

// Enabled reports whether spans are recorded and exported.
func (t *Tracer) Enabled() bool { return t != nil && t.enabled }

// Shutdown flushes pending spans and stops the exporter.
func (t *Tracer) Shutdown(ctx context.Context) error {
	if !t.Enabled() {
		return nil
	}
	return t.exporter.Shutdown(ctx)
}

// Start begins a span named name. The returned context carries the span so
// nested calls become children; when tracing is disabled it is returned
// unchanged. Incoming W3C trace context (see ExtractHTTP) is used as the
// parent when no local span is active.
func (t *Tracer) Start(ctx context.Context, name string, kind Kind, attrs ...Attribute) (context.Context, *Span) {
	if ctx == nil {
		ctx = context.Background()
	}
	if !t.Enabled() {
		return ctx, noopSpan
	}
	parent, hasParent := SpanContextFromContext(ctx)
	if !hasParent {
		if remote, ok := ctx.Value(remoteParentKey{}).(SpanContext); ok {
			parent, hasParent = remote, true
		}
	}
	sampled := true
	if hasParent {
		sampled = parent.Sampled
	}
	traceID := parent.TraceID
	if traceID == "" {
		traceID = newTraceID()
	}
	parentSpanID := ""
	if hasParent {
		parentSpanID = parent.SpanID
	}
	sc := SpanContext{TraceID: traceID, SpanID: newSpanID(), Sampled: sampled}
	ctx = context.WithValue(ctx, spanContextKey{}, sc)
	if !sampled {
		return ctx, noopSpan
	}
	span := &Span{tracer: t, data: SpanData{
		TraceID:      traceID,
		SpanID:       sc.SpanID,
		ParentSpanID: parentSpanID,
		Name:         name,
		Kind:         kind,
		Start:        time.Now(),
		Attributes:   append([]Attribute(nil), attrs...),
	}}
	return ctx, span
}

// Middleware traces each HTTP request and extracts incoming W3C trace
// context. It is a no-op when tracing is disabled.
func (t *Tracer) Middleware(next http.Handler) http.Handler {
	if !t.Enabled() {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := ExtractHTTP(r.Context(), r.Header)
		route := RouteLabel(r.URL.Path)
		ctx, span := t.Start(ctx, r.Method+" "+route, SpanKindServer,
			String("http.request.method", r.Method),
			String("http.route", route),
			String("url.path", r.URL.Path),
			String("url.scheme", requestScheme(r)),
			String("server.address", r.Host),
		)
		defer span.End()
		rec := &responseRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))
		span.SetAttribute("http.response.status_code", int64(rec.status))
		if rec.status >= http.StatusInternalServerError {
			span.SetStatus(StatusError, http.StatusText(rec.status))
		}
	})
}

func requestScheme(r *http.Request) string {
	if r.TLS != nil {
		return "https"
	}
	if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
		return proto
	}
	return "http"
}

// Span is one in-flight span. The zero value and noopSpan do nothing.
type Span struct {
	tracer *Tracer
	mu     sync.Mutex
	data   SpanData
	ended  bool
}

var noopSpan = &Span{}

// SetAttribute adds or replaces an attribute. It is ignored after End.
func (s *Span) SetAttribute(key string, value any) {
	if s == nil || s.tracer == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	for i := range s.data.Attributes {
		if s.data.Attributes[i].Key == key {
			s.data.Attributes[i].Value = value
			return
		}
	}
	s.data.Attributes = append(s.data.Attributes, Attribute{Key: key, Value: value})
}

// SetStatus records the span status.
func (s *Span) SetStatus(code StatusCode, message string) {
	if s == nil || s.tracer == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ended {
		return
	}
	s.data.Status = Status{Code: code, Message: message}
}

// RecordError records an error as status and exception attributes.
func (s *Span) RecordError(err error) {
	if err == nil {
		return
	}
	s.SetAttribute("exception.message", err.Error())
	s.SetStatus(StatusError, err.Error())
}

// End finishes the span and hands it to the exporter. Exporter errors are
// ignored: observability must never fail the request it instruments.
func (s *Span) End() {
	if s == nil || s.tracer == nil {
		return
	}
	s.mu.Lock()
	if s.ended {
		s.mu.Unlock()
		return
	}
	s.ended = true
	s.data.End = time.Now()
	data := s.data
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.tracer.exporter.ExportSpans(ctx, []SpanData{data})
}

// ExtractHTTP parses the W3C traceparent header into the context as a
// remote parent.
func ExtractHTTP(ctx context.Context, header http.Header) context.Context {
	sc, ok := parseTraceparent(header.Get("traceparent"))
	if !ok {
		return ctx
	}
	return context.WithValue(ctx, remoteParentKey{}, sc)
}

// InjectHTTP writes the current span context as a W3C traceparent header,
// so downstream services continue the same trace.
func InjectHTTP(ctx context.Context, header http.Header) {
	sc, ok := SpanContextFromContext(ctx)
	if !ok {
		return
	}
	header.Set("traceparent", formatTraceparent(sc))
}

func formatTraceparent(sc SpanContext) string {
	flags := "00"
	if sc.Sampled {
		flags = "01"
	}
	return "00-" + sc.TraceID + "-" + sc.SpanID + "-" + flags
}

func parseTraceparent(value string) (SpanContext, bool) {
	parts := strings.Split(value, "-")
	if len(parts) < 4 {
		return SpanContext{}, false
	}
	if len(parts[0]) != 2 || parts[0] == "ff" {
		return SpanContext{}, false
	}
	traceID := strings.ToLower(parts[1])
	spanID := strings.ToLower(parts[2])
	if len(traceID) != 32 || !isHex(traceID) || allZero(traceID) {
		return SpanContext{}, false
	}
	if len(spanID) != 16 || !isHex(spanID) || allZero(spanID) {
		return SpanContext{}, false
	}
	flags, err := strconv.ParseUint(parts[3], 16, 8)
	if err != nil {
		return SpanContext{}, false
	}
	return SpanContext{TraceID: traceID, SpanID: spanID, Sampled: flags&1 == 1}, true
}

func isHex(s string) bool {
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func allZero(s string) bool {
	for _, c := range s {
		if c != '0' {
			return false
		}
	}
	return true
}

func newTraceID() string {
	var buf [16]byte
	randomBytes(buf[:])
	return hex.EncodeToString(buf[:])
}

func newSpanID() string {
	var buf [8]byte
	randomBytes(buf[:])
	return hex.EncodeToString(buf[:])
}

func randomBytes(buf []byte) {
	if _, err := rand.Read(buf); err != nil {
		// crypto/rand failure is not recoverable; a timestamp keeps ids
		// unique enough for a best-effort trace.
		for i := range buf {
			buf[i] = byte(time.Now().UnixNano() >> (i * 8))
		}
	}
}

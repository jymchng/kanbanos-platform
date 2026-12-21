package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// OTLP/HTTP JSON export. The OTLP JSON encoding is the protobuf JSON
// mapping (https://opentelemetry.io/docs/specs/otlp/), so a collector
// accepts these payloads without any protobuf dependency.

const (
	otlpScopeName      = "kanbanos/platform"
	otlpDefaultBatch   = 512
	otlpQueueSize      = 2048
	otlpFlushInterval  = 5 * time.Second
	otlpExportTimeout  = 10 * time.Second
	otlpEndpointTraces = "/v1/traces"
)

// OTLPExporter batches finished spans and POSTs them as OTLP/HTTP JSON to a
// collector. Export from the request path only enqueues; a background
// goroutine performs the network calls. Spans are dropped (and counted)
// when the queue is full rather than blocking the application.
type OTLPExporter struct {
	endpoint       string
	client         *http.Client
	serviceName    string
	serviceVersion string

	spans    chan SpanData
	stop     chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup
	dropped  atomic.Int64

	batchSize     int
	flushInterval time.Duration
}

// NewOTLPExporter starts an exporter for endpoint (the OTLP/HTTP base URL,
// e.g. http://localhost:4318). The traces path is appended when missing.
func NewOTLPExporter(endpoint, serviceName, serviceVersion string) *OTLPExporter {
	e := &OTLPExporter{
		endpoint:       tracesEndpoint(endpoint),
		client:         &http.Client{Timeout: otlpExportTimeout},
		serviceName:    serviceName,
		serviceVersion: serviceVersion,
		spans:          make(chan SpanData, otlpQueueSize),
		stop:           make(chan struct{}),
		batchSize:      otlpDefaultBatch,
		flushInterval:  otlpFlushInterval,
	}
	e.wg.Add(1)
	go e.run()
	return e
}

// DroppedSpans reports spans discarded because the export queue was full.
func (e *OTLPExporter) DroppedSpans() int64 { return e.dropped.Load() }

// ExportSpans enqueues spans for the background exporter.
func (e *OTLPExporter) ExportSpans(_ context.Context, spans []SpanData) error {
	for _, span := range spans {
		select {
		case <-e.stop:
			return nil
		case e.spans <- span:
		default:
			e.dropped.Add(1)
		}
	}
	return nil
}

// Shutdown flushes queued spans and stops the exporter.
func (e *OTLPExporter) Shutdown(ctx context.Context) error {
	e.stopOnce.Do(func() { close(e.stop) })
	done := make(chan struct{})
	go func() {
		e.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *OTLPExporter) run() {
	defer e.wg.Done()
	ticker := time.NewTicker(e.flushInterval)
	defer ticker.Stop()
	batch := make([]SpanData, 0, e.batchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), otlpExportTimeout)
		_ = e.export(ctx, batch)
		cancel()
		batch = batch[:0]
	}
	for {
		select {
		case span := <-e.spans:
			batch = append(batch, span)
			if len(batch) >= e.batchSize {
				flush()
			}
		case <-ticker.C:
			flush()
		case <-e.stop:
			for {
				select {
				case span := <-e.spans:
					batch = append(batch, span)
				default:
					flush()
					return
				}
			}
		}
	}
}

func (e *OTLPExporter) export(ctx context.Context, spans []SpanData) error {
	body, err := json.Marshal(e.payload(spans))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode >= 300 {
		return fmt.Errorf("otlp export: %s", resp.Status)
	}
	return nil
}

func (e *OTLPExporter) payload(spans []SpanData) otlpExportRequest {
	out := make([]otlpSpan, 0, len(spans))
	for _, span := range spans {
		attrs := make([]otlpKeyValue, 0, len(span.Attributes))
		for _, attr := range span.Attributes {
			attrs = append(attrs, otlpAttr(attr.Key, attr.Value))
		}
		otlp := otlpSpan{
			TraceID:           span.TraceID,
			SpanID:            span.SpanID,
			ParentSpanID:      span.ParentSpanID,
			Name:              span.Name,
			Kind:              int(span.Kind),
			StartTimeUnixNano: strconv.FormatInt(span.Start.UnixNano(), 10),
			EndTimeUnixNano:   strconv.FormatInt(span.End.UnixNano(), 10),
			Attributes:        attrs,
		}
		if span.Status.Code != StatusUnset {
			otlp.Status = &otlpStatus{Code: int(span.Status.Code), Message: span.Status.Message}
		}
		out = append(out, otlp)
	}
	return otlpExportRequest{ResourceSpans: []otlpResourceSpans{{
		Resource: otlpResource{Attributes: []otlpKeyValue{
			stringAttribute("service.name", e.serviceName),
			stringAttribute("service.version", e.serviceVersion),
			stringAttribute("telemetry.sdk.name", "kanbanos"),
			stringAttribute("telemetry.sdk.language", "go"),
			stringAttribute("telemetry.sdk.version", DefaultServiceVersion),
		}},
		ScopeSpans: []otlpScopeSpans{{
			Scope: otlpScope{Name: otlpScopeName, Version: DefaultServiceVersion},
			Spans: out,
		}},
	}}}
}

func tracesEndpoint(endpoint string) string {
	e := strings.TrimRight(endpoint, "/")
	if !strings.Contains(e, "://") {
		e = "http://" + e
	}
	if strings.HasSuffix(e, otlpEndpointTraces) {
		return e
	}
	return e + otlpEndpointTraces
}

// --- OTLP JSON wire types -------------------------------------------------

type otlpExportRequest struct {
	ResourceSpans []otlpResourceSpans `json:"resourceSpans"`
}

type otlpResourceSpans struct {
	Resource   otlpResource     `json:"resource"`
	ScopeSpans []otlpScopeSpans `json:"scopeSpans"`
}

type otlpResource struct {
	Attributes []otlpKeyValue `json:"attributes,omitempty"`
}

type otlpScopeSpans struct {
	Scope otlpScope  `json:"scope"`
	Spans []otlpSpan `json:"spans"`
}

type otlpScope struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

type otlpSpan struct {
	TraceID           string         `json:"traceId"`
	SpanID            string         `json:"spanId"`
	ParentSpanID      string         `json:"parentSpanId,omitempty"`
	Name              string         `json:"name"`
	Kind              int            `json:"kind"`
	StartTimeUnixNano string         `json:"startTimeUnixNano"`
	EndTimeUnixNano   string         `json:"endTimeUnixNano"`
	Attributes        []otlpKeyValue `json:"attributes,omitempty"`
	Status            *otlpStatus    `json:"status,omitempty"`
}

type otlpStatus struct {
	Code    int    `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

type otlpKeyValue struct {
	Key   string    `json:"key"`
	Value otlpValue `json:"value"`
}

type otlpValue struct {
	StringValue *string  `json:"stringValue,omitempty"`
	BoolValue   *bool    `json:"boolValue,omitempty"`
	IntValue    *string  `json:"intValue,omitempty"`
	DoubleValue *float64 `json:"doubleValue,omitempty"`
}

func stringAttribute(key, value string) otlpKeyValue {
	return otlpAttr(key, value)
}

func otlpAttr(key string, value any) otlpKeyValue {
	kv := otlpKeyValue{Key: key}
	switch v := value.(type) {
	case string:
		kv.Value.StringValue = &v
	case bool:
		kv.Value.BoolValue = &v
	case int:
		s := strconv.Itoa(v)
		kv.Value.IntValue = &s
	case int32:
		s := strconv.FormatInt(int64(v), 10)
		kv.Value.IntValue = &s
	case int64:
		s := strconv.FormatInt(v, 10)
		kv.Value.IntValue = &s
	case uint64:
		s := strconv.FormatUint(v, 10)
		kv.Value.IntValue = &s
	case float32:
		f := float64(v)
		kv.Value.DoubleValue = &f
	case float64:
		kv.Value.DoubleValue = &v
	default:
		s := fmt.Sprint(v)
		kv.Value.StringValue = &s
	}
	return kv
}

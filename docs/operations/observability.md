# Observability: metrics and tracing

KanbanOS exposes Prometheus metrics and OpenTelemetry-compatible traces
without adding a single Go dependency: the Prometheus text format and the
OTLP/HTTP JSON encoding are small wire formats implemented in
`internal/shared/observability` with `net/http` and `encoding/json` only.
This keeps the core module's dependency set at `pgx` plus
`gorilla/websocket` (see AGENTS.md, "No framework creep").

Both features are opt-in/opt-out at runtime and degrade to no-ops:

| Signal | Enabled by | Disabled by |
|--------|------------|-------------|
| Metrics | `METRICS_ADDR` (default `:9090`) | `METRICS_ADDR=off` (or empty/`disabled`) |
| Profiling | `PPROF_ADDR` (default `off`) | `PPROF_ADDR=off` (or empty) |
| Tracing | `OTEL_EXPORTER_OTLP_ENDPOINT` (or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`) | leaving the endpoint empty, or `OTEL_SDK_DISABLED=true` |

Instrumentation errors never fail a request: export is best-effort and
spans are dropped (and counted) if the exporter queue is full.

## Environment variables

| Variable | Default | Consumers | Description |
|----------|---------|-----------|-------------|
| `METRICS_ADDR` | `:9090` | server, worker | Listen address for the Prometheus `/metrics` endpoint. Each process exposes its own registry; use distinct ports when running both on one host, or `off` to disable. In Docker Compose every service has its own network namespace, so both can use `:9090`. |
| `PPROF_ADDR` | `off` | server | Listen address for the admin-only Go profiling listener (`/debug/pprof/`). `off` or empty disables it. It is a separate server, never the API port. |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | empty | server, worker, mcp-stdio | OTLP/HTTP collector base URL (for example `http://localhost:4318`). Empty disables tracing. `/v1/traces` is appended unless already present; a scheme-less value gets `http://`. |
| `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` | empty | server, worker, mcp-stdio | Traces-specific override; when set it wins over the generic endpoint. |
| `OTEL_SERVICE_NAME` | per binary | server, worker, mcp-stdio | Overrides the default resource `service.name` (`kanbanos-server`, `kanbanos-worker`, `kanbanos-mcp-stdio`). |
| `OTEL_SERVICE_VERSION` | `1.0.0` | server, worker, mcp-stdio | Resource `service.version`. |
| `OTEL_SDK_DISABLED` | unset | server, worker, mcp-stdio | `true` forces the no-op tracer even when an endpoint is configured. |

`cmd/mcp-stdio` speaks stdio only, so it instruments tool calls and exports
traces but does not serve `/metrics`.

## Metrics

`GET http://<METRICS_ADDR>/metrics` returns the Prometheus text exposition
format (version 0.0.4). `POST` and other methods return `405`.

### Metric catalogue

| Metric | Type | Labels | Source |
|--------|------|--------|--------|
| `kanbanos_http_requests_total` | counter | `method`, `route`, `status` | REST and MCP HTTP middleware (server process) |
| `kanbanos_http_request_duration_seconds` | histogram | `method`, `route` | same |
| `kanbanos_mcp_tool_calls_total` | counter | `tool`, `status` (`ok`/`error`) | MCP tool dispatch (`tools/call`) |
| `kanbanos_mcp_tool_duration_seconds` | histogram | `tool` | same |
| `kanbanos_mcp_rate_limit_decisions_total` | counter | `tool`, `status` (`allowed`/`limited`) | MCP token-bucket limiter (`MCP_RATE_LIMIT_*`) |
| `kanbanos_outbox_batches_total` | counter | `status` (`ok`/`error`) | worker outbox consumption |
| `kanbanos_outbox_events_consumed_total` | counter | -- | worker outbox consumption |
| `kanbanos_outbox_consume_duration_seconds` | histogram | -- | worker outbox consumption |
| `kanbanos_outbox_unpublished_events` | gauge | -- | outbox backlog, sampled on the worker's due-date tick |
| `kanbanos_event_step_failures_total` | counter | `step` | failed attempts to handle a part of an event |
| `kanbanos_event_steps_given_up` | gauge | -- | parts of events that are not tried any more, sampled on the worker's due-date tick |
| `kanbanos_worker_due_scan_runs_total` | counter | -- | worker due-date scan |
| `kanbanos_db_pool_connections` | gauge | `state` (`total`, `idle`, `acquired`, `max`, `constructing`) | pgx pool, read at scrape time |
| `kanbanos_db_pool_acquires_total` | counter | -- | pgx pool |
| `kanbanos_db_pool_empty_acquires_total` | counter | -- | pgx pool |
| `kanbanos_db_pool_acquire_timeouts_total` | counter | -- | callers that gave up after `DB_ACQUIRE_TIMEOUT`; any increase means the pool was exhausted |
| `kanbanos_db_pool_acquire_duration_seconds_total` | counter | -- | pgx pool |
| `go_goroutines`, `go_memstats_alloc_bytes`, `go_memstats_heap_inuse_bytes` | gauge | -- | Go runtime |
| `process_start_time_seconds` | gauge | -- | process start |

Latency histograms use the buckets `0.005, 0.01, 0.025, 0.05, 0.1, 0.25,
0.5, 1, 2.5, 5, 10` seconds.

### Route labels

Raw URL paths contain identifiers, which would create unbounded series.
`route` is therefore the path with opaque segments (UUIDs, numeric ids, long
hex ids) replaced by `{id}`:

```
/api/v1/tasks/be2ed54f-2d40-4e24-81ea-0e8f195832c6/comments
  -> /api/v1/tasks/{id}/comments
```

### Scrape configuration

```yaml
scrape_configs:
  - job_name: kanbanos-server
    static_configs:
      - targets: ["server:9090"]
  - job_name: kanbanos-worker
    static_configs:
      - targets: ["worker:9090"]
```

Quick check while developing:

```bash
curl -s localhost:9090/metrics | grep '^kanbanos_'
```

## Profiling

`PPROF_ADDR` starts a separate debug listener serving Go's
`net/http/pprof` endpoints (`/debug/pprof/`, `profile`, `trace`, `symbol`,
`cmdline`). It is off by default, is never mounted on the public API mux, and
every request needs a bearer token whose tenant-scoped role grants
`configure` (tenant administrator). Bind it to localhost or a private
interface and enable it only while investigating a problem.

## Tracing

When an OTLP endpoint is configured, the server, worker and stdio MCP
process act as OpenTelemetry producers:

- **Resource attributes**: `service.name`, `service.version`,
  `telemetry.sdk.name=kanbanos`, `telemetry.sdk.language=go`,
  `telemetry.sdk.version`.
- **Export**: OTLP/HTTP JSON (`Content-Type: application/json`) `POST
  <endpoint>/v1/traces`, batched in the background (up to 512 spans or 5
  seconds). The exporter is best-effort: no retries, and spans are dropped
  when the 2048-slot queue is full so request latency is never hostage to a
  collector.
- **Propagation**: W3C `traceparent` is extracted from incoming HTTP
  requests (REST and MCP HTTP) and used as the parent span context; the
  `observability.InjectHTTP` helper writes it for outbound calls. Version
  `00` plus future versions with the same four-field shape are accepted;
  all-zero trace or span ids are rejected.
- **Sampling**: parent-based. Roots are always sampled; if an incoming
  `traceparent` has the sampled flag clear, the span is not recorded and no
  children are exported, but the trace context still propagates.

### Span catalogue

| Span name | Kind | Where | Key attributes |
|-----------|------|-------|----------------|
| `<METHOD> <route>` (for example `GET /api/v1/tasks/{id}`) | server | REST HTTP middleware | `http.request.method`, `http.route`, `url.path`, `url.scheme`, `server.address`, `http.response.status_code` (error status for 5xx) |
| `<METHOD> <route>` | server | MCP HTTP listener | same |
| `mcp.tools/call <tool>` | server | MCP tool dispatch (HTTP and stdio) | `mcp.method.name`, `mcp.tool.name`, `mcp.tool.status` |
| `outbox.consume_batch` | consumer | worker | `outbox.batch_size` |
| `outbox.process <event type>` | consumer | worker, per event | `event.id`, `event.type`, `event.aggregate_type`, `event.aggregate_id`, `tenant.id`, `workspace.id`; automation/notification failures set the error status |
| `worker.due_date_scan` | internal | worker | -- |

Tool arguments and request bodies are intentionally **not** recorded as
attributes (they may carry credentials or personal data).

### Collector example

```yaml
receivers:
  otlp:
    protocols:
      http:
        endpoint: 0.0.0.0:4318
exporters:
  debug: {}
service:
  pipelines:
    traces:
      receivers: [otlp]
      exporters: [debug]
```

```bash
OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318 go run ./cmd/server
```

## Limitations

- One registry per process: server and worker metrics are scraped
  separately; `mcp-stdio` exposes no metrics endpoint.
- No exemplars, no span links, no log/trace correlation beyond
  `traceparent`, no metric push (pull only).
- OTLP export is JSON over HTTP without authentication headers or retry;
  put the collector on a trusted network or in front of a proxy.
- Traces are sampled parent-based; there is no ratio sampler.

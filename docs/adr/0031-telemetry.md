# 0031: Telemetry

Status: accepted. Date: 2026-12-10. Builds on [0025](0025-storage-backends.md) and
[0029](0029-two-stateful-dependencies.md).

## Context

Arto logged but exported no traces or metrics. Operators running it on Postgres, S3 and several
replicas need request latency, SQL and job behaviour, and a way to follow one request through the
database and the jobs it enqueues. Most installations (the local service, small deployments) need
none of it and should pay nothing for it.

## Decision

- **OpenTelemetry behind `internal/telemetry`.** One library per capability (ADR 0029): the
  OpenTelemetry SDK, its exporters and the Prometheus client are imported only by
  `internal/telemetry` (architecture test). It reads `[telemetry]` (both modes) and builds a
  resource (`service.name`, `service.version`), a tracer provider and a meter provider.
- **Off by default.** `enabled = false` creates no provider, exporter or listener and leaves the
  OpenTelemetry globals untouched. Enabled without an exporter is a configuration error.
- **Exporters.** Traces: OTLP/HTTP to `<otlp_endpoint>/v1/traces`, batched, parent-based ratio
  sampler (`sample_ratio`). Metrics: OTLP/HTTP (`/v1/metrics`, periodic) and/or Prometheus
  (`prometheus = true`) with Go runtime and process collectors. Export headers (API keys) expand
  `${VAR}` and are `config.Secret`. No gRPC exporter.
- **Prometheus on its own listener.** `/metrics` is served on `metrics_addr` (default
  `127.0.0.1:9464`) by a server `Telemetry` owns, never on the public app mux.
- **Instrumentation through the globals.** `Setup` installs the providers and the W3C
  trace-context propagator as OpenTelemetry globals. Instrumentation uses the API and reads them,
  so while telemetry is off every span and measurement is a no-op and nothing else is configured:
  - HTTP: `otelhttp` around the root handler (deployed and local), spans and metrics named by the
    `ServeMux` pattern (`GET /p/{id}`). Exported spans drop `url.path`, `url.query` and
    `url.full`: paths are share links and media keys, queries carry setup and set-password
    tokens. Health checks are not recorded.
  - SQL: `otelsql` (XSAM) wraps both pools of both engines in `store`, which still alone imports
    the drivers; `db.system.name` and the pool name tag every span and metric; query arguments are
    never recorded. Statement spans exist only under a traced parent (request, job,
    `backends.open`), so River's polling yields metrics but no root traces.
  - Jobs: River's `otelriver` middleware (rivercontrib v0.12.0, compatible with River v0.51.2) on
    both of `jobs`' clients: insert and `river.work/<kind>` spans and metrics; the enqueuing
    span's context rides in job metadata and the work span links to it.
  - Blobs: gocloud.dev instruments its bucket calls itself.
- **Lifecycle.** `Setup` runs before the backends open (startup migrations are traced); `Shutdown`
  runs after the job queue, blob store and database close, flushes within 5s and stops the
  metrics listener. The app owns it in both modes.

## Consequences

- One `[telemetry]` table turns on traces and metrics for every layer; off costs a wrapped
  driver and handler whose calls check the no-op globals.
- Traces need an OTLP collector; Prometheus alone gives metrics only.
- Spans keep the route, method, status, peer and user agent, but not the path or query, so a
  trace cannot recover a share link or token.
- Untraced database work (River polling, settings refresh) shows in metrics only.
- `OTEL_*` exporter environment variables still fill settings `[telemetry]` leaves open; the
  file stays the source of truth for everything it names.

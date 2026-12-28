# graph2otel collector health [slug: graph2otel-selfobs-collectors]

The tenant picker and collector-health panels ask different questions. Availability tells the
picker which logical collectors belong to each tenant, even before a poll finishes. Scrape
metrics tell whether the last run succeeded. A watermark tells whether a time window moved, even
when that window contained nothing. Do not derive one of these signals from another.

## Source

The producer contract is graph2otel at
[`a9f64b76ca7e124edbde1d5953f50022d3fdd89d`](https://github.com/rknightion/graph2otel/tree/a9f64b76ca7e124edbde1d5953f50022d3fdd89d):

- `cmd/graph2otel/availability_inventory.go` resolves the logical census and transport;
  `internal/availability/availability.go` and `internal/availability/tracker.go` derive and publish
  the current state and reason. The synthetic projection takes the enabled registry, not a copy of
  all upstream candidates.
- `internal/collector/scheduler.go`, `internal/collector/selfobs.go`,
  `internal/collector/expectedinterval.go` and `internal/collector/watermark.go` define the timing,
  instruments and attributes. The `internal/collector/testdata/signals.json` and
  `internal/availability/testdata/signals.json` fixtures pin the native shapes.
- `internal/collector/buildinfo.go` and `internal/startupevent/startupevent.go` bind build identity
  to the process, not to a collector. `internal/startupevent/testdata/signals.json` pins the event
  attributes. The consumer is `dashboards/graph2otel-teams.json` at the same revision.

## Metrics

Native OTLP points use `service.name=graph2otel` with scope `github.com/rknightion/graph2otel`, no
`service.instance.id`, and no blueprint label. Collector points carry
`io.m7kni.exporter.collector.name` (the logical registry name) and `tenant_id` for the declared
synthetic tenant. The process build gauge has
neither. Only the declaration that also enables `selfobs_exporter` publishes the build gauge;
selected-set admission allows one such process writer. Without that explicit owner the build
gauge is omitted, even for a selection with a single tenant. Tenant availability and startup do
not depend on the owner. The two counters and the duration histogram are cumulative with a stable
start and are absent until their first observation.

| Instrument | Additional point attributes | Observation |
|---|---|---|
| `graph2otel.collector.availability` | `collector.transport`, `state`, `reason` | One current value-1 gauge per enabled logical collector. Replace, rather than retain, the prior state on a transition. |
| `graph2otel.collector.expected_interval` | None | The resolved positive poll interval, in seconds, not the telemetry export cadence. |
| `graph2otel.collector.watermark_timestamp` | None | The non-zero window checkpoint cursor as epoch seconds. Omit it for snapshots, byte offsets and unseen cursors. An empty drained window can advance it. |
| `io.m7kni.exporter.collector.duration` | `error.type` (unhealthy runs only) | Cumulative explicit-bucket histogram of completed run durations in seconds. |
| `io.m7kni.exporter.collector.last_success.timestamp` | None | Unix epoch seconds of the collector's last healthy completion. Absent until the first healthy run; declined permissions do not stamp it. |
| `graph2otel.collection.success` | None | `1` for `empty` or `success`, `0` for `partial` or `failure`. The ratio suffix is a unit projection, not a pre-computed window average. |
| `graph2otel.collection.last_timestamp` | None | The most recent run's finish time as whole epoch seconds, including unhealthy runs. |
| `graph2otel.collection.staleness` | None | At the last run's finish, seconds since the last healthy finish, or loop start before the first healthy run. A handled permission refusal refreshes that clock without making the run healthy. |
| `graph2otel.collection.budget` | None | Duration divided by resolved interval, with no cap at one. |
| `io.m7kni.exporter.collector.errors` | `error.type` | Cumulative error counter for unhealthy runs, classified as `panic`, `timeout` or `error`. |
| `graph2otel.collection.outcomes` | `ingest_transport`, `result` | One increment per reconciled run. `ingest_transport` is explicit here; it is not the availability label. |
| `graph2otel.build_info` | `version`, `go.version` | Constant `1` for the simulated exporter process. |

Enable this family with `selfobs_collectors: {enabled: true}` in the graph2otel declaration.
It reads completed poll observations after the enabled producers have run. A registered
collector with no reporting producer stays at `starting` / `no_completed_run`; the picker can
still discover it, but no scrape health or cursor is claimed. Empty and successful runs move
it to `healthy_empty` / `empty` and `healthy` / `success` respectively. A partial run becomes
`degraded`, a failure becomes `failed`, and a permission-denied failure becomes `blocked` with
reason `permission_denied`. Failed and degraded reasons come from the bounded source outcome:
`permission_denied`, `source_error`, `decode_error`, `mapping_error`, `missing_event_time`,
`accounting_mismatch`, `timeout`, `panic`. A shutdown cancellation is not a run observation.

The stock Entra, Defender device, Intune and Exchange message trace collectors record
one completion per scheduled read, including a read that returns no rows. They model
one second for a logical read. Re-exporting cached values adds no completion.
Tenant health works independently of the process writer. A muted read can refresh
the latest health without incrementing visible outcome or duration totals.

For Graph event windows, `internal/logpipeline/logpipeline.go` at the pinned revision
subtracts its safety lag from the newest event time, or from the window end when empty.
This applies to Entra risk detections, security cases and Intune audit, enrolment and
Autopilot events. Exchange message trace instead uses the drained window end
(`internal/collectors/m365/messagetrace/messagetrace.go`). Blob offsets and snapshots
contribute no timestamp.

The Teams `tenant` variable does not search arbitrary metrics or arbitrary collectors. Its
`label_values` query selects `graph2otel_collector_availability`, matches an explicit Teams/M365
collector regex and returns `tenant_id` from the points. `{collector}` is an annotation unit and
adds no suffix. Using unit `1` instead would change the projected name to
`graph2otel_collector_availability_ratio` and silently empty the picker.

```yaml signals
family: graph2otel_collectors
scope: substrate
sink: otlp
metrics:
  - {root: graph2otel.collector.availability, type: gauge, unit: "{collector}", v: ok}
  - {root: graph2otel.collector.expected_interval, type: gauge, unit: s, v: ok}
  - {root: graph2otel.collector.watermark_timestamp, type: gauge, unit: s, v: ok}
  - {root: io.m7kni.exporter.collector.duration, type: histogram, unit: s, v: ok}
  - {root: io.m7kni.exporter.collector.last_success.timestamp, type: gauge, unit: s, v: ok}
  - {root: graph2otel.collection.success, type: gauge, unit: "1", v: ok}
  - {root: graph2otel.collection.last_timestamp, type: gauge, unit: s, v: ok}
  - {root: graph2otel.collection.staleness, type: gauge, unit: s, v: ok}
  - {root: graph2otel.collection.budget, type: gauge, unit: "1", v: ok}
  - {root: io.m7kni.exporter.collector.errors, type: counter, unit: "{error}", v: ok}
  - {root: graph2otel.collection.outcomes, type: counter, unit: "{run}", v: ok}
  - {root: graph2otel.build_info, type: gauge, unit: "1", v: ok}
```

## Startup event

The source emits `graph2otel.startup` in the native OTLP event name field, with INFO severity and
source time equal to process start, once per configured tenant at process startup. Its body is
`graph2otel <version> started; config fingerprint <digest>` and its build attributes match the
process gauge. The fingerprint is the first eight bytes of a domain-separated SHA-256 digest of
the canonical, credential-free configuration, rendered as 16 lowercase hex characters. Each
synthetic declaration models a separate exporter with `config.tenant_count=1`. Its simulated
start is the first lifecycle tick, before preparation and collection. The runner fingerprints
its typed synthetic declaration and resolved tenant identity, not deployment destinations,
credentials, or the other selected tenants. The gauge and event model the pinned source's
unstamped `dev` build. Their `go.version` follows that source's `go.mod` and Docker build stage,
not the runtime of the Synthkit process. The `graph2otel` event domain routes this log, an explicit
exception to `ingest_transport`: the source uses the undecorated exporter.

```yaml signals
source: graph2otel.startup
scope: substrate
sink: otlp_logs
record_attrs:
  - config.fingerprint
  - config.tenant_count
  - go.version
  - tenant_id
  - version
```

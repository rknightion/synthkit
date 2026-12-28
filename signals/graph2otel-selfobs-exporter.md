# Graph2otel exporter self-observability [slug: graph2otel-selfobs-exporter]

Enable `selfobs_exporter` on one declaration in a selected blueprint set. Its process gauges
and counters have no tenant label. They cover that declaration only. Other tenants can publish
their own [collector health](graph2otel-selfobs-collectors.md). The exporter observes the
registered collectors at their own cadences and adds no source poll of its own.

All source paths below refer to [graph2otel v3 at a9f64b76](https://github.com/rknightion/graph2otel/tree/a9f64b76ca7e124edbde1d5953f50022d3fdd89d/internal).
The [signal catalogue](https://github.com/rknightion/graph2otel/blob/a9f64b76ca7e124edbde1d5953f50022d3fdd89d/spec/signal-catalog.json)
records the native names and units.

```yaml signals
family: graph2otel_exporter
scope: substrate
sink: otlp
metrics:
  - {root: graph2otel.series.total, type: gauge, unit: '{series}', v: ok}
  - {root: graph2otel.series.active, type: gauge, unit: '{series}', v: ok}
  - {root: graph2otel.blob.endpoint_paths, type: gauge, unit: '{path}', v: ok}
  - {root: graph2otel.blob.event_age, type: gauge, unit: s, v: ok}
  - {root: graph2otel.blob.metric_emitted, type: counter, unit: '{record}', v: ok}
  - {root: graph2otel.blob.metric_gated, type: counter, unit: '{record}', v: ok}
  - {root: graph2otel.event.lag, type: histogram, unit: s, v: ok}
  - {root: graph2otel.event.over_horizon, type: counter, unit: '{record}', v: ok}
  - {root: graph2otel.ingest.source_records, type: counter, unit: '{record}', v: ok}
  - {root: graph2otel.ingest.emitted_points, type: counter, unit: '{point}', v: ok}
  - {root: graph2otel.record.outcomes, type: counter, unit: '{record}', v: ok}
  - {root: graph2otel.tenant.license_tier, type: gauge, unit: '1', v: ok}
  - {root: graph2otel.otlp.delivery.degraded, type: gauge, unit: '1', v: ok}
  - {root: graph2otel.otlp.delivery.export_attempts, type: counter, unit: '{operation}', v: ok}
  - {root: graph2otel.otlp.delivery.export_successes, type: counter, unit: '{operation}', v: ok}
  - {root: graph2otel.otlp.delivery.export_failures, type: counter, unit: '{operation}', v: ok}
  - {root: graph2otel.otlp.delivery.force_flush_failures, type: counter, unit: '{operation}', v: ok}
  - {root: graph2otel.otlp.delivery.shutdown_failures, type: counter, unit: '{operation}', v: ok}
  - {root: graph2otel.otlp.logs.dropped_records, type: counter, unit: '{record}', v: ok}
  - {root: graph2otel.http.client.request.duration, type: histogram, unit: s, v: ok}
  - {root: graph2otel.exo.http.client.request.duration, type: histogram, unit: s, v: ok}
  - {root: graph2otel.teams_admin.http.client.request.duration, type: histogram, unit: s, v: ok}
  - {root: graph2otel.hunt.http.client.request.duration, type: histogram, unit: s, v: ok}
  - {root: graph2otel.mdca.http.client.request.duration, type: histogram, unit: s, v: ok}
  - {root: graph2otel.o365activity.http.client.request.duration, type: histogram, unit: s, v: ok}
  - {root: graph2otel.report_job.throttle_exhausted, type: counter, unit: '{job}', v: ok}
  - {root: graph2otel.report_job.jobs, type: counter, unit: '{job}', v: ok}
  - {root: graph2otel.report_job.poll_count, type: gauge, unit: '{poll}', v: ok}
  - {root: graph2otel.report_job.bytes, type: gauge, unit: By, v: ok}
  - {root: graph2otel.report_job.duration, type: gauge, unit: s, v: ok}
```

## Observations

| Signal under `graph2otel.` | Observation | Source under `internal/` |
| --- | --- | --- |
| `ingest.source_records`, `record.outcomes` | Logical source rows per poll. The former adds `traffic_class`. The latter adds `outcome` and omits empty outcomes. | `collector/selfobs.go`, `outcomehelper/` |
| `ingest.emitted_points` | Tenant-stamped handoffs by `traffic_class` and `signal` (`metric` or `log`). One histogram point counts once regardless of bucket or sample count. | `telemetry/volume.go`, `telemetry/capacity.go` |
| `blob.metric_emitted`, `blob.metric_gated`, `blob.event_age` | Fresh and log-only records by tenant and collector. The gauge gives the youngest fresh event age in seconds for the current poll. | `blobpipeline/blobpipeline.go`, `blobpipeline/derive.go`, `collectors/entra/signins/blob.go` |
| `blob.endpoint_paths` | Distinct normalised paths seen by the Graph activity collector, independent of request method and status class. The path cap excludes the overflow bucket. | `collectors/entra/graphactivity/endpoints.go` |
| `event.lag` | Seconds from source event time to offer. Undated inventory and the startup marker produce no samples. | `telemetry/eventlag.go` |
| `event.over_horizon` | Dated records withheld because their source time is more than 165 hours before collection. | `telemetry/horizon.go` |
| `series.active`, `series.total` | Distinct attribute sets per `metric.name` in this export and their total. Both exclude `graph2otel.series.*`. | `telemetry/cardinality.go`, `telemetry/limit.go` |
| `otlp.delivery.degraded`, `otlp.delivery.export_attempts`, `otlp.delivery.export_successes` | Process state per `signal` (`logs`, `metrics`). Attempts and successes start at zero. Each successful writer callback counts once on the next export, even when the batch contains several log domains. | `telemetry/delivery.go` |
| `otlp.delivery.export_failures`, `otlp.delivery.force_flush_failures`, `otlp.delivery.shutdown_failures` | Healthy reports include zero for each signal, including before the first callback. | `telemetry/delivery.go` |
| `otlp.logs.dropped_records` | The provider requests a zero baseline on every healthy report. The process counter has no attributes. | `telemetry/provider.go`, `telemetry/delivery.go` |
| `report_job.bytes` | Archive length in bytes for the last completed, fully modelled report by `tenant_id` and `report_name`. | `exportjob/exportjob.go`, `exportjob/rows.go` |
| `report_job.throttle_exhausted` | A report job starts this counter at zero for its tenant and `report_name`. Only the jobs counter carries `result`. | `exportjob/exportjob.go` |
| `tenant.license_tier` | The directory's enabled `AAD_PREMIUM` subscription supplies `tier=entra_p1`. | `license/emit.go`, `license/license.go` |
| `http.client.request.duration`, `exo.http.client.request.duration`, `teams_admin.http.client.request.duration`, `hunt.http.client.request.duration`, `mdca.http.client.request.duration`, `o365activity.http.client.request.duration` | Successful synthetic requests by method, response status and server address. Client-specific keys are `exo.cmdlet`, `teams_admin.resource`, `hunt.query`, `mdca.operation` and `o365.operation`. Activity requires the `o365_activity` feed. | `{graph,exo,teamsadmin,hunt,mdca,o365activity}client/transport.go`, `adminhttp/adminhttp.go` |
| `report_job.jobs`, `report_job.poll_count`, `report_job.duration` | Intune exports by `report_name`. Each small report completes on its first status check. The jobs counter adds `result=completed`. | `exportjob/exportjob.go`, `collectors/intune/` |

Every Graph tenant applies the [165-hour event horizon](https://github.com/rknightion/graph2otel/blob/a9f64b76ca7e124edbde1d5953f50022d3fdd89d/internal/telemetry/horizon.go).
It leaves three hours for delivery inside a seven-day receiver window. Events exactly at the
cutoff keep their original time. Undated inventory keeps its absent event time. Older events
still count towards source rows, outcomes and lag. They add to `event.over_horizon` and never
reach the log writer or its `ingest.emitted_points` log count. As with lag, only a declaration
with `selfobs_exporter` enabled reports this counter.

Volume, outcomes, lag and the age counter share `tenant_id`, `io.m7kni.exporter.collector.name` and
`ingest_transport`. The first window poll uses `cold_start_backfill`. Later windows and
snapshots use `steady_state` (`internal/collector/scheduler.go`). A completed poll while
muted still consumes that window. It adds no visible requests, rows or handoffs. A first
visible read after that poll is therefore steady state. An empty poll can report zero
fetched rows. Reading a cached gauge
between polls adds no source rows or handoffs. A fresh point or log offered on resume counts
as a handoff. If a scheduled poll runs on the same tick, only rows read from its source
window count towards that poll. Source records, HTTP requests and report jobs advance only
for completed polls.

HTTP latency and report timings are fixture assumptions. The model counts logical
operations on successful, single-page responses. It omits retries, pagination, caching
across clients and redirects to separate download hosts. These counts describe the
synthetic source walks. They cannot establish actual network volume.
The simulated healthy delivery boundary ends at the batch writer. Backend persistence and
network traffic remain unobserved.

For [Teams calls](graph2otel-teams-call-metrics.md) and [phone reports](graph2otel-teams-pstn.md),
the reader exports cumulative counters and histograms even on an empty poll. Only label sets
with a new observation add to handoff volume. A phone report with a measured duration offers
one minutes total even when the duration is zero. The rolling client version snapshot can
refresh on an empty poll. Direct Routing contributes a fresh ratio for each trunk summarised
on this tick.

Exchange message trace offers both the message and byte counters for each status seen in
the poll, even if the size is missing or zero. Defender for Cloud Apps refreshes its three
health gauges after the first successful parse, but only a terminal verdict adds a task
counter handoff. Intune counts elevation counters by observed type and result, and includes
only Endpoint Analytics histogram series sampled in the current report. The reader still
exports the retained values of the other cumulative series.

The [Entra blob readers](graph2otel-entra-signin.md) derive metrics from sign-ins and Graph
activity at ages from zero through 20 minutes inclusive. Older sign-ins still appear in logs.
The gate counters first appear on a positive observation. Fresh records produce the age gauge
and fresh Graph activity also reports the lifetime path count. These collector points carry
`tenant_id` and `io.m7kni.exporter.collector.name`. They enter handoff volume only on a fresh
offer (`internal/telemetry/volume.go`). The reader continues to export cumulative Graph
activity counters and histograms after an empty poll. Only series updated on this tick
contribute new handoffs. The path gauge retains distinct normalised paths across polls,
excluding the overflow bucket (`internal/collectors/entra/graphactivity/endpoints.go`).

## Request and row accounting

The request model follows the collector packages under `internal/collectors/` at the
pinned revision. A list, report or filtered count is one logical read. The exporter
counts additional requests when the selected inventory needs detail reads. A read
can supply several records, and an empty list still requires a request.

| Source | Operations and attribution |
| --- | --- |
| `m365/teams`, `m365/teamsusage` | The team census reads the list and each team's summary, apps and channels. Teams, installations and channels supply separate rows. Usage reads three reports. A census offered between polls adds no requests or source rows. |
| `m365/storage`, `m365/collaborationactivity` | Storage reads two summary and two detail reports. Each populated summary supplies its latest All row. Collaboration reads one report per workload. |
| `teams/sipdevices` | The device list and one health read per SIP endpoint count separately. A phone inventory refresh on resume performs a real walk in the model. |
| `defender/mdorules`, `defender/allowblocklist` | The rule collector reads its own policy set. It filters referenced policies and owns the unreferenced rows and gauge. The allow/block collector reads four list types plus spoof entries. |
| `defender/{exposuregraph,oauthapps,secureconfig,softwareinventory,vulnerabilities}` | The summary queries run on every read. Nonempty cohorts supply the corresponding node, edge, privilege, configuration, support-status and severity queries. The stock cohorts fit below the row caps. |
| `intune/{hardwareinventory,endpointanalytics,malware,scripts}` | A batch POST holds up to 20 device queries. Successful protection lookups and script summaries depend on the selected devices and scripts. |
| `entra/{accessreviews,privilegedgroups,syncerrors}`, `purview/ediscoveryhealth` | Reviews add instance and decision reads. Group membership, hybrid directory errors, case detail and hold sources depend on the selected inventory. |

## Report archive measurements

At each refresh the collector writes its selected synthetic rows into one compressed
`export.csv` entry in memory. The entry name and LF line endings follow
`internal/exportjob/exportjob_test.go`. The gauge measures the complete ZIP after close.
The exporter retains only its length between polls. An empty table or an incomplete
device join produces no measurement. Each update policy contributes one source row
even when its state columns produce three or four gauge points.

| Measured reports | Column selections under `internal/collectors/intune/` |
| --- | --- |
| `AppInstallStatusAggregate` | `appinstallreport/` |
| `AutopilotV2DeploymentStatus`, `AutopilotV2DeploymentStatusDetailedAppInfo`, `AutopilotV2DeploymentStatusDetailedScriptInfo` | `autopilotdeployment/`, `autopilotdeploymentapps/`, `autopilotdeploymentscripts/` |
| `FeatureUpdateDeviceState`, `FeatureUpdatePolicyStatusSummary`, `QualityUpdatePolicyStatusSummary` | `featureupdatedevices/`, `featureupdatesummary/`, `qualityupdatesummary/` |
| `EpmAggregationReportByApplication`, `EpmAggregationReportByPublisher`, `EpmAggregationReportByUser` | `epmelevations/`, `epmelevationsbypublisher/`, `epmelevationsbyuser/` |
| `AllDeviceCertificates` | `certinventoryreport/` |

The pinned `configassignments`, `configprofiledevicestatus`, `configsettingstatus`,
`deviceswithoutcompliancepolicy`, `noncompliantsettings` and `firewallstatus` collectors
use the service's default column set. Their projected fields cannot establish the
complete CSV. Other projections lack selected source fields. These include driver
review and pause counts (`driverupdatesummary`), boot and enrolment details
(`bootsecurity`, `deviceattestation`), full device state across healthy rows
(`defenderreport`), file product details (`epmdenied`) and rule identifiers
(`epmelevationevents`). These reports omit the byte gauge.

## Pending instruments

The following names omit the common `graph2otel.` prefix.

| Signals | Why absent | Source under `internal/` |
| --- | --- | --- |
| `annotation.degraded`, `annotation.dropped`, `annotation.published` | No annotation publisher. | `annotations/publisher.go` |
| `api.unexpected`, `payload.type_mismatches`, `checkpoint.persist.errors` | No unexpected wire shapes, type failures or failed checkpoint writes. | `wirecheck/`, `collector/selfobs.go` |
| `event.attrs_truncated` | The fixture applies no attribute clipping budget. | `telemetry/attrbudget.go` |
| `blob_category` (log), `blob.categories`, `blob.records_dropped`, `blob.self_excluded` | No category discovery, missing event clocks or excluded self-traffic. | `collectors/selfobs/blobcategories/`, `collectors/entra/graphactivity/`, `blobpipeline/` |
| `eventhub.records_dropped`, `eventhub.self_excluded`, `eventhub.unrouted`, `logpipeline.self_excluded` | No Event Hub consumer, rejected routes or self-traffic. | `eventhubpipeline/`, `blobpipeline/`, `logpipeline/` |
| `graphclient.http_4xx`, `graphclient.http_5xx`, `throttle.count`, `throttle.effective_rate_per_minute`, `throttle.limit_percentage` | No failed requests, adaptive limiter or throttle headers. | `graphclient/transport.go`, `graphclient/ratelimit_transport.go` |
| `exo.http_4xx`, `exo.http_5xx`, `exo.throttle.count`, `teams_admin.http_4xx`, `teams_admin.http_5xx`, `teams_admin.throttle.count`, `hunt.http_4xx`, `hunt.http_5xx`, `hunt.throttle.count` | No admin client errors or throttling. | `adminhttp/adminhttp.go`, `{exo,teamsadmin,hunt}client/transport.go` |
| `mdca.http_4xx`, `mdca.http_5xx`, `mdca.throttle.count`, `o365activity.http_4xx`, `o365activity.http_5xx`, `o365activity.throttle.count` | No failed or throttled requests. | `mdcaclient/transport.go`, `o365activityclient/transport.go` |
| `ingest.cost.projected`, `otlp.transmitted_payload.bytes`, `otlp.retry_attempts` | No configured price schedule or exporter transport recording accepted compressed payloads and retries. | `telemetry/capacity.go`, `telemetry/otlptransport.go` |
| `series.limit`, `series.clipped` | No positive per-metric limit or clipped series. | `telemetry/cardinality.go`, `telemetry/limit.go` |

## Shared wire contract

All enabled families share one tenant and exporter process per declaration. Native OTLP resources
carry `service.name=graph2otel` and use scope `github.com/rknightion/graph2otel`; neither `blueprint`
nor `service.instance.id` is a resource attribute. Metric sums and histograms are cumulative.
`tenant_id` is on tenant-scoped data points and log records, not resource labels. Process-only
metrics omit it. Collector logs carry the sourced `ingest_transport` value on the record.
The startup event is not a collector and does not have that attribute. Source event names use
OTLP `event_name`; their first known segment determines `graph2otel.event_domain`, with one
log resource per domain in the batch. Event time is not overwritten with collection time.
See pinned [provider.go](https://github.com/rknightion/graph2otel/blob/a9f64b76ca7e124edbde1d5953f50022d3fdd89d/internal/telemetry/provider.go),
[eventdomain.go](https://github.com/rknightion/graph2otel/blob/a9f64b76ca7e124edbde1d5953f50022d3fdd89d/internal/telemetry/eventdomain.go), and
[transport.go](https://github.com/rknightion/graph2otel/blob/a9f64b76ca7e124edbde1d5953f50022d3fdd89d/internal/telemetry/transport.go).

# graph2otel Defender for Cloud Apps [slug: graph2otel-mdca]

Enable `mdca: {enabled: true}` in a `graph2otel` declaration to model Cloud Discovery inventory
and parse health for the shared tenant. One fictional gateway stream derives traffic from the
tenant's users and their site hours. Its `id` joins to `stream_id` on discovered apps and
`input_stream_id` on parse records. Category counts reconcile with the app twins, and risk bands
count the twins that have a score. The model assumes one aggregate file per hour and roughly one
format failure per week for a managed gateway feed.

Logs use the `mdca` event domain, native event names, and the `tenant_id` and `ingest_transport`
record attributes. The snapshots use the poll observation time and leave source event time unset.
Parse records use the queue or verdict timestamp. Snapshot flags are strings. Parse records carry
a native boolean `is_success` on completed tasks, and the task counter uses its string spelling.

| Collector | Transport | Poll interval | Log events | Source at `752c2ae` |
|---|---|---|---|---|
| `mdca.cloud_discovery` | `graph` | 1 hour | `mdca.discovery_stream`, `mdca.discovered_app` | [Cloud Discovery mapper][discovery] |
| `mdca.discovery_parse` | `mdca` | 10 minutes | `mdca.discovery_parse` | [Governance task mapper][parse] |

Native OTLP metrics carry `tenant_id` in addition to the dimensions below.

| Metric | Unit | Kind | Dimensions | Source at `752c2ae` |
|---|---|---|---|---|
| `mdca.cloud_discovery.apps` | `{app}` | gauge | `category` | [Cloud Discovery mapper][discovery] |
| `mdca.cloud_discovery.apps.by_risk` | `{app}` | gauge | `risk_band` | [Cloud Discovery mapper][discovery] |
| `mdca.cloud_discovery.streams` | `{stream}` | gauge | `is_snapshot_report` | [Cloud Discovery mapper][discovery] |
| `mdca.cloud_discovery.log_files.total` | `{file}` | gauge | none | [Cloud Discovery mapper][discovery] |
| `mdca.cloud_discovery.apps_truncated` | `{stream}` | gauge | none | [Cloud Discovery mapper][discovery] |
| `mdca.discovery.parse.last_success.age` | `s` | gauge | `input_stream_id` | [Governance task mapper][parse] |
| `mdca.discovery.parse.transactions` | `1` | gauge | `input_stream_id` | [Governance task mapper][parse] |
| `mdca.discovery.parse.cloud_services` | `1` | gauge | `input_stream_id` | [Governance task mapper][parse] |
| `mdca.discovery.parse.tasks` | `1` | cumulative sum | `input_stream_id`, `is_success`, `template` | [Governance task mapper][parse] |

The hourly snapshot repeats the current state for the trailing 30 days. The small app inventory
stays below the source's 500-app cap, so `apps_truncated` measures zero. The distinct limit of 50
domains per app bounds the log attribute while `domain_count` retains the original count.
The five discovery gauges retain the last hourly values between polls and use the current
metrics export time. The associated inventory logs repeat on polls.

Parse observations use a five-minute lag, start with four hours of history and catch up at most
one day. Queued and completed versions share a task ID. A failed task leaves the last successful
counts intact. The three parse gauges refresh on the ten-minute poll, including on empty polls.
Age is measured at that poll and exported with its latest value between polls. The cumulative
task counter advances on completed task verdicts. When [collector health](graph2otel-selfobs-collectors.md) is enabled, each due collection
reports one completion. A simulated parse window with no new task versions completes empty. Its
watermark tracks the latest task creation time and stays there through empty windows. The Graph
snapshot supplies no watermark.

[discovery]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/mdca/clouddiscovery/clouddiscovery.go
[parse]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/mdca/discoveryparse/discoveryparse.go

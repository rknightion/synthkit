# Graph2otel Entra signin [slug: graph2otel-entra-signin]

The stock Graph2otel blueprints select `entra_signin`. Custom blueprints select it explicitly.
The transport labels describe synthetic source routes. The projection makes no requests to a
live tenant or storage account. The
[collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md)
provides the collector names and intervals.

Each scheduled source scan reports one [collector completion](graph2otel-selfobs-collectors.md)
at the observation tick. A scan with no rows reports `empty`. A switch-on sample alone never
counts as a scan. Synthkit models one second per source read.

Graph window collectors report a time watermark. The
[pinned log pipeline](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/logpipeline/logpipeline.go)
subtracts its 15-minute safety lag from the newest event in that collector or, for an empty scan, from the
scheduled window end. This lag applies after the scheduler's publication lag. Blob collectors
use byte offsets and omit the timestamp.

## Event streams

Each row uses source event time. The collector records the observation tick separately.
These paths are relative to [the pinned Entra collectors](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra).

| Event | Transport | Poll interval | Publication lag | Mapper |
| --- | --- | --- | --- | --- |
| `entra.signin` (interactive) | Graph | 5 min | 15 min | `signins/signins.go` |
| `entra.signin` (other sign-ins) | Blob | 5 min | 10 min | `signins/blob.go` |
| `entra.graph_activity` | Blob | 5 min | 5 min | `graphactivity/graphactivity.go` |
| `entra.graph_notifications` | Blob | 5 min | 5 min | `graphnotifications/graphnotifications.go` |
| `entra.directory_audit` | Graph | 5 min | 15 min | `directoryaudits/directoryaudits.go` |
| `entra.network_access_traffic` | Graph | 5 min | 15 min | `networkaccesstraffic/networkaccesstraffic.go` |
| `entra.provisioning` | Graph | 15 min | 15 min | `provisioning/provisioning.go` |

The Blob lags and delayed sign-in cohort are simulation choices. See
[source times on switch-on](../docs/control-plane.md#source-times-on-switch-on) for the demo exception.

The directory audit collector registers as `entra.directory_audits`. Device updates name the
same fictional devices that supply Entra registration IDs for Global Secure Access traffic.
A weekly maintenance window on Monday at 10:00 UTC models separate role and app assignments.
Only the former carries `role_name` and only the latter carries `granted_scope`. Traffic
records retain the mapper's double values for ports, response codes and byte counts.
Blocked connections carry zero bytes and WARN severity. Provisioning uses the tenant user as
the source identity and a distinct downstream identity. The sync principal also receives Graph
notifications for the same directory population.

The pinned [log encoder](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/emitter.go)
joins `sign_in_event_types`, `roles`, `scopes` and `wids` with commas in OTLP string values, not
arrays. Absent lists stay absent. Sibling integers and booleans retain their native types.

## Cumulative metrics

| Metric | Kind | Unit | Source under the pinned Entra collectors |
| --- | --- | --- | --- |
| `entra.signin.count` | Counter | `{signin}` | `signins/blob.go` |
| `entra.graph_activity.requests` | Counter | `{request}` | `graphactivity/graphactivity.go` |
| `entra.graph_activity.endpoint_requests` | Counter | `{request}` | `graphactivity/endpoints.go` |
| `entra.graph_activity.request.duration` | Exponential histogram | `ms` | `graphactivity/graphactivity.go` |
| `entra.graph_activity.response.size` | Exponential histogram | `By` | `graphactivity/graphactivity.go` |

Only Blob sign-ins and Graph activity within 20 minutes of observation contribute to these totals.
The [metric provider](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/provider.go)
uses native cumulative exponential histograms for Graph request duration (`ms`) and response size
(`By`). They do not prove classic Prometheus bucket series or dashboard coverage.

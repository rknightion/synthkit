# Graph2otel Entra signin [slug: graph2otel-entra-signin]

The stock Graph2otel blueprints select `entra_signin`. Custom blueprints select it explicitly.
This passive fictional projection models interactive sign-ins via Graph, sign-ins via Blob,
and Graph activity via Blob. The transport
labels describe synthetic source routes, not requests to a live tenant or storage account. The
[collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md)
provides the collector names and intervals.

Each scheduled source scan reports one [collector completion](graph2otel-selfobs-collectors.md)
at the observation tick. A scan with no rows reports `empty`. A switch-on sample alone never
counts as a scan. Synthkit models one second per source read.

Only interactive Graph sign-ins report a time watermark. The
[pinned log pipeline](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/logpipeline/logpipeline.go)
subtracts its 15-minute safety lag from the newest sign-in or, for an empty scan, from the
scheduled window end. This lag applies after the scheduler's publication lag. Blob collectors
use byte offsets and omit the timestamp.

The pinned [Graph sign-in mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/signins/signins.go),
[Blob sign-in mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/signins/blob.go), and
[Graph activity mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/graphactivity/graphactivity.go)
use source event time. Synthkit keeps it separate from the observation tick. Ordinary interactive
Graph sign-ins retain the 15-minute safety lag; the ordinary Blob lags and delayed sign-in cohort
are simulation choices, not service freshness guarantees. See
[source times on switch-on](../docs/control-plane.md#source-times-on-switch-on) for the demo exception.

The pinned [log encoder](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/emitter.go)
joins `sign_in_event_types`, `roles`, `scopes` and `wids` with commas in OTLP string values, not
arrays. Absent lists stay absent; sibling integers and booleans retain their native types.
The [metric provider](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/provider.go)
uses native cumulative exponential histograms for Graph request duration (`ms`) and response size
(`By`). They do not prove classic Prometheus bucket series or dashboard coverage.

Directory audit, Graph notifications, provisioning and network access traffic are not modelled by
this family. The other Entra families remain interval stubs in the registered path.

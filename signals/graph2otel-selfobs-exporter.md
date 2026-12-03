# Graph2otel Selfobs exporter [slug: graph2otel-selfobs-exporter]

The foundation emits a process-scoped `graph2otel.series.total` gauge. This counts distinct
metric names and attribute sets observed in the current export interval, excluding its own
`graph2otel.series.*` instruments. It does not measure accepted delivery or simulate an exporter
series limit. The selected blueprint set may enable `selfobs_exporter` on only one declaration:
independent exporters would otherwise send the same process series with competing values. Other
tenants can emit their collector telemetry alongside it; their series do not enter its count.
Source: pinned [limit.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/limit.go).

```yaml signals
family: graph2otel_exporter
scope: substrate
sink: otlp
metrics:
  - {root: graph2otel.series.total, type: gauge, unit: '{series}', v: ok}
```

The foundation does not report build identity, delivery outcomes or limiter actions. These need
an explicit process model. The pinned [signal catalogue](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/spec/signal-catalog.json)
and [startup marker](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/startupevent/startupevent.go) own those shapes.

All enabled families share one tenant and exporter process per declaration. Native OTLP resources
carry `service.name=graph2otel` and use scope `github.com/rknightion/graph2otel`; neither `blueprint`
nor `service.instance.id` is a resource attribute. Metric sums and histograms are cumulative.
`tenant_id` is on tenant-scoped data points and log records, not resource labels. Process-only
metrics omit it. Collector logs carry the sourced `ingest_transport` value on the record.
The startup event is not a collector and does not have that attribute. Source event names use
OTLP `event_name`; their first known segment determines `graph2otel.event_domain`, with one
log resource per domain in the batch. Event time is not overwritten with collection time.
See pinned [provider.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/provider.go),
[eventdomain.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/eventdomain.go), and
[transport.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/transport.go).

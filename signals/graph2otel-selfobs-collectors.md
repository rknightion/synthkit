# Graph2otel Selfobs collectors [slug: graph2otel-selfobs-collectors]

The foundation exports only the configured interval for enabled logical collectors. It does
not infer poll success, watermarks, staleness, or availability from the catalogue.
`graph2otel.collector.expected_interval` is a native OTLP gauge in `s` with datapoint attributes
`collector` and `tenant_id`; it has no series per transport. Source: pinned
[expectedinterval.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collector/expectedinterval.go).

```yaml signals
family: graph2otel_collectors
scope: substrate
sink: otlp
labels:
  collector: logical collector name
  tenant_id: synthetic tenant GUID
metrics:
  - {root: graph2otel.collector.expected_interval, type: gauge, unit: s, v: ok}
```

The [shared wire contract](graph2otel-selfobs-exporter.md) describes resource and scope identity.

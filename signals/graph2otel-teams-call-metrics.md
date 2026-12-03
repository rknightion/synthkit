# Graph2otel Teams call metrics [slug: graph2otel-teams-call-metrics]

The foundation stub registers `teams.call_records` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md).
It is off by default. When enabled, it exposes only the collector's
[expected interval](graph2otel-selfobs-collectors.md), not a successful poll or any call metrics.

## Offline projection contract

The following inventory is for typed batch fixtures. The catalogue does not invoke this projection.
Source: the graph2otel [metric mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords/metrics.go),
[dimensions](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords/metric_dimensions.go),
[client window](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords/client_versions.go)
and [signal fixture](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords/testdata/signals.json).
This is pinned source provenance, not live capture verification.

Each projector keeps separate state for one tenant. The first accepted complete call version contributes
observations; later accepted versions can only change health. Points use collection time, not call or
stream start. Call-start changes and index capacity are checked before end-time completeness.
Only dated streams contribute stream metrics. The sender follows the observed direction; an unknown
direction has no sender evidence. Absent or invalid measurements add no sample, while measured zero
counts. Feedback needs an explicit endpoint rating, not stream health, text or `notRated`.

| Native OTLP instrument | Kind | Unit | Projection attributes |
|---|---|---|---|
| `teams.calls` | Cumulative counter | `{call}` | `type`, `call_health`, `has_video`, `has_sharing`, `has_pstn` |
| `teams.streams` | Cumulative counter | `{stream}` | `media`, `direction`, `site`, `connection_type`, `stream_health`, `stream_health_cause`, `transport`, `platform` |
| `teams.stream.rtt` | Cumulative histogram | `s` | `media`, `direction`, `site`, `connection_type` |
| `teams.stream.jitter` | Cumulative histogram | `s` | `media`, `direction`, `site`, `connection_type` |
| `teams.stream.packet_loss` | Cumulative histogram | `1` | `media`, `direction`, `site`, `connection_type` |
| `teams.stream.transport` | Cumulative counter | `{stream}` | `site`, `transport` |
| `teams.stream.feedback` | Cumulative counter | `{rating}` | `media`, `rating` |
| `teams.call.failures` | Cumulative counter | `{call}` | `failure_stage`, `reason_bucket` |
| `teams.call.health_transitions` | Cumulative counter | `{transition}` | `from_health`, `to_health` |
| `teams.call.metrics_skipped` | Cumulative counter | `{call}` | `reason_bucket` |
| `teams.client_versions` | Gauge | `{call}` | `platform`, `product_family`, `version_bucket` |

The inventory describes the projection output before shared tenant stamping. It does not establish
runtime emission, scheduler input coverage or dashboard coverage.

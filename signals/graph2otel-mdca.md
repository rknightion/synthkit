# Graph2otel Mdca [slug: graph2otel-mdca]

The foundation stub registers `mdca.cloud_discovery` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md).
It exposes only this collector's [expected interval](graph2otel-selfobs-collectors.md), not a successful
poll, an availability claim, or any of the product signal coverage for this family.

The reachable selector still selects only that stub.

## Passive projection

The prepared `NewPassiveProjection` path is not wired to the catalogue. It is bound to one tenant ID
and rejects a tick with another tenant or no world. Boolean log attributes are strings, except the
parse task's `is_success`, which the pinned mapper sends as a native boolean. It describes one fictional
batch upload feed with a small invented application catalogue, and it calls neither source.
The names follow the pinned [clouddiscovery.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/mdca/clouddiscovery/clouddiscovery.go) and
[discoveryparse.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/mdca/discoveryparse/discoveryparse.go) collectors.

| Collector | Transport | Interval | Log events |
|---|---|---|---|
| `mdca.cloud_discovery` | `graph` | 1 hour | `mdca.discovery_stream`, `mdca.discovered_app` |
| `mdca.discovery_parse` | `mdca` | 10 minutes | `mdca.discovery_parse` |

| Metric | Unit | Kind | Dimensions |
|---|---|---|---|
| `mdca.cloud_discovery.apps` | `{app}` | gauge | `category` |
| `mdca.cloud_discovery.apps.by_risk` | `{app}` | gauge | `risk_band` |
| `mdca.cloud_discovery.streams` | `{stream}` | gauge | `is_snapshot_report` |
| `mdca.cloud_discovery.log_files.total` | `{file}` | gauge | none |
| `mdca.cloud_discovery.apps_truncated` | `{stream}` | gauge | none |
| `mdca.discovery.parse.last_success.age` | `s` | gauge | `input_stream_id` |
| `mdca.discovery.parse.transactions` | `1` | gauge | `input_stream_id` |
| `mdca.discovery.parse.cloud_services` | `1` | gauge | `input_stream_id` |
| `mdca.discovery.parse.tasks` | `1` | cumulative sum | `input_stream_id`, `is_success`, `template` |

One aggregate file arrives each hour, and about one a week fails to parse; this is an operator
assumption for a managed gateway feed, not a measurement. Parse observations wait five minutes,
start with four hours of history and catch up at most one day. App usage, uptake and byte volumes
are fictional.

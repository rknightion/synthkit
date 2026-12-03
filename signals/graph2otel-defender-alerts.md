# Graph2otel Defender alerts [slug: graph2otel-defender-alerts]

The foundation stub registers `defender.alert_info` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md). [Blob defaults](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/blobpipeline/blobpipeline.go) supply the effective log-only interval.
It exposes only this collector's [expected interval](graph2otel-selfobs-collectors.md), not a successful
poll, an availability claim, or any of the product signal coverage for this family.

The reachable selector still selects only that stub.

## Passive observation model

The prepared `BuildProjection` path is not wired to the catalogue. It is bound to one tenant ID and
rejects a tick with another tenant or no world. It reads the tenant's fictional
users and sites and models the eight tables below. Each is a log-only collector on the `blob`
transport at the 15-minute interval. It adds no product metric, and it connects to nothing.

| Event | Pinned mapper |
|---|---|
| `defender.alert_info` | [alertinfo.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/alertinfo/alertinfo.go) |
| `defender.alert_evidence` | [alertevidence.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/alertevidence/alertevidence.go) |
| `defender.behavior` | [behaviorinfo.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/behaviorinfo/behaviorinfo.go) |
| `defender.behavior_entity` | [behaviorentities.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/behaviorentities/behaviorentities.go) |
| `defender.identity_info` | [identityinfo.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/identityinfo/identityinfo.go) |
| `defender.identity_logon` | [identitylogon.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/identitylogon/identitylogon.go) |
| `defender.cloud_app_event` | [cloudapp.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/cloudapp/cloudapp.go) |
| `defender.url_click_event` | [urlclickevents.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/urlclickevents/urlclickevents.go) |

Only the latest due window is observed, without backfill. Identity snapshots cover every user each
poll. Activity volumes follow the site's working hours; the per-user daily rates are operator
assumptions for an office estate, not measurements. Alerts and behaviours are rare. High-cardinality
identifiers stay on logs.

The URL observation carries no destination, URL chain or verdict, so those attributes are absent and
the body keeps the mapper's empty slots. It carries `network_message_id` only when a caller supplies
a known synthetic mail episode whose tenant, recipient and address all match; the model's own polls
supply none.

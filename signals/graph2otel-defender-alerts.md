# Graph2otel Defender alerts [slug: graph2otel-defender-alerts]

Enable `integrations.graph2otel.defender_alerts.enabled` to emit eight Defender XDR tables
from the shared fictional tenant. Each event name below is also the collector name. All eight
collectors use the `blob` transport and the pinned
[15-minute listing interval](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/blobpipeline/blobpipeline.go).
They emit OTLP logs in the `defender` domain. [Collector health](graph2otel-selfobs-collectors.md)
reports the interval and, when enabled, a successful or empty result per completed listing.
The tables have no product metrics.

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

Only the latest due window is observed, without backfill. Activity volumes follow the site's working
hours; the per-user daily rates are operator assumptions for an office estate, not measurements.
Alerts and behaviours are rare. High-cardinality identifiers stay on logs.

Each alert has user and IP evidence with its `alert_id`. Each behaviour has user and application
entities with its `behavior_id`. The tenant's `account_object_id` or `account_upn` identifies the
account across tables. Each `report_id` identifies one row.

The scheduled URL clicks model independent fictional email deliveries to tenant users.
They follow the [pinned Email example](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/urlclickevents/urlclickevents_test.go)
with `ClickAllowed`, a string URL chain and matching `network_message_id` and `source_id`.
A mailbox match alone does not link a click to a separate mail event.
The passive `WriteURLObservation` helper still omits unknown destinations and verdicts.
It accepts a mail reference only for a known episode with the matching tenant, recipient and address.

## IdentityInfo snapshots

The [IdentityInfo projection](../internal/construct/graph2otel/defender-alerts/projection.go)
starts with a full census on the first poll and repeats it every 14 days. This models
[Microsoft Sentinel UEBA](https://learn.microsoft.com/en-us/azure/sentinel/ueba-reference#identityinfo-table)
by analogy. Sentinel describes a 14-day resync and re-ingestion within 15 to 30 minutes of
profile, group or role changes. The [Defender XDR table reference](https://learn.microsoft.com/en-us/defender-xdr/advanced-hunting-identityinfo-table)
gives no such refresh guarantee. The previous assumption of one census per blob listing
would have produced 96 copies of every account per day.

The synthetic investigation queue rotates one flagged account per thousand users halfway
through each model day. Only the newly flagged and cleared accounts get change rows.
This is a modelling assumption independent of activity volume. A tenant with 1,000 users
produces 1,002 identity rows in the first 24 hours and two on the following day.
A small tenant can have no flagged accounts or changes. The log timestamp represents
the source snapshot window end, two minutes before its scheduled listing.

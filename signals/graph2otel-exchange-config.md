# Graph2otel Exchange config [slug: graph2otel-exchange-config]

The stock Graph2otel blueprints select `graph2otel.exchange_config.enabled`. Custom blueprints
select it explicitly for Exchange Online configuration snapshots from their admitted fictional tenant.
Each hourly snapshot reports a [collector completion](graph2otel-selfobs-collectors.md) at the
observation tick, with one second modelled per inventory read. An empty directory produces
an `empty` mailbox result even though the fixed setting gauges remain present. The other
snapshots have standing configuration rows. Snapshots have no window watermark. Showing
current inventory on switch-on adds no extra poll.

## Inventory projection

The [child projector](../internal/construct/graph2otel/exchange-config) models accepted domains,
DKIM configuration, audit settings, connector inventory,
organisation settings and the Exchange Online mailbox census. Its
[descriptor fixture](../internal/construct/graph2otel/exchange-config/testdata/pinned-inventory-schema.json)
comes from the corresponding [pinned collector mappers and signal fixtures](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365).
It groups gauges by bounded attributes and puts mailbox identities only in records, using the same
synthetic directory roster. Inventory records have no source event timestamp. The enclosing exporter
sets observation time; a mailbox creation date is an attribute, not the record clock.

The six log types follow the hourly configuration snapshots. The gauges instead follow the
[pinned exporter's default 60-second metric reader](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/provider.go),
which observes the last published gauge set even between polls. Synthkit observes its standing
fictional values at the first tick and at most once per reader window thereafter, using the
current tick as the point time. Missed windows are not replayed. An intermediate observation
neither polls Exchange nor emits log twins or claims a poll result.

One tenant-bound [fictional configuration history](../internal/construct/graph2otel/exchange-config/history.go)
supplies matching Exchange source rows independently of the sampling clock. Missing properties stay absent:
current posture does not prove a past opt-in, validation, key check or creation date. Connector
certificate names belong to inbound rows; validation recipients and timestamps belong to outbound
rows. Quotas and dates are kept as source strings, and validation recipients are comma-joined.
These details do not change gauge values, create rows or imply audit activity.

A known empty roster has no census buckets or mailbox records. The pinned mailbox mapper still
reports zero for its fixed setting buckets. Quotas are standing configuration, not inferred usage.
The roster alone does not establish usage report rows, quota values or item counts. Policy snapshots, audit-bypass associations, inbox rules and delegation are outside
this projection. The projection does not send mail, apply settings, or observe their effects.

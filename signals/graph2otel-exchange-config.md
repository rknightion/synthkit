# Graph2otel Exchange config [slug: graph2otel-exchange-config]

The existing `graph2otel.exchange_config.enabled` switch selects Exchange Online configuration
snapshots from the admitted fictional tenant. Stock blueprints leave it off. The family reports
[expected collector intervals](graph2otel-selfobs-collectors.md), not actual poll success or availability.

## Inventory projection

The [child projector](../internal/construct/graph2otel/exchange-config) models accepted domains,
DKIM configuration, audit settings, connector inventory,
organisation settings and the Exchange Online mailbox census. Its
[descriptor fixture](../internal/construct/graph2otel/exchange-config/testdata/pinned-inventory-schema.json)
comes from the corresponding [pinned collector mappers and signal fixtures](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365).
It groups gauges by bounded attributes and puts mailbox identities only in records, using the same
synthetic directory roster. Inventory records have no source event timestamp. The enclosing exporter
sets observation time; a mailbox creation date is an attribute, not the record clock.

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

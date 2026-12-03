# Graph2otel Exchange config [slug: graph2otel-exchange-config]

The foundation stub registers `m365.exchange_dkim` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md).
It exposes only this collector's [expected interval](graph2otel-selfobs-collectors.md), not a successful
poll, an availability claim, or any of the product signal coverage for this family.

## Passive inventory projection

The [child projector](../internal/construct/graph2otel/exchange-config) is not called by the
runtime. It models accepted domains, DKIM configuration, audit settings, connector inventory,
organisation settings and the Exchange Online mailbox census. Its
[descriptor fixture](../internal/construct/graph2otel/exchange-config/testdata/pinned-inventory-schema.json)
comes from the corresponding [pinned collector mappers and signal fixtures](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365).
It groups gauges by bounded attributes and puts mailbox identities only in records, using the same
synthetic directory roster. Inventory records have no source event timestamp. The enclosing exporter
sets observation time; a mailbox creation date is an attribute, not the record clock.

A known empty roster has no census buckets or mailbox records. The pinned mailbox mapper still
reports zero for its fixed setting buckets. No usage report rows, quota or item counts are inferred
from the roster. Policy snapshots, audit-bypass associations, inbox rules and delegation are outside
this projection. The projection does not send mail, apply settings, or observe their effects.

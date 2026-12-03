# Graph2otel M365 audit [slug: graph2otel-m365-audit]

The foundation stub registers `m365.unified_audit` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md).
It exposes only this collector's [expected interval](graph2otel-selfobs-collectors.md), not a successful
poll, an availability claim, or any of the product signal coverage for this family.

For explicit offline composition, [`NewProjection`](../internal/construct/graph2otel/m365-audit/projection.go)
owns the expected interval for the selected collector: `m365.unified_audit` for Audit Query or
`m365.activity` for the Management Activity API. The gauge reports the polling interval, not the
source publication lag. It is present between windows and when a due window produces no events.
It does not establish poll completion or enable the audit projection in the catalogue.

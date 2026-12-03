# Graph2otel Entra directory [slug: graph2otel-entra-directory]

The foundation stub registers `entra.organization` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md).
It exposes only this collector's [expected interval](graph2otel-selfobs-collectors.md), not a successful
poll, an availability claim, or any of the product signal coverage for this family.

For explicit offline composition, [`BuildWithApplications`](../internal/construct/graph2otel/entra-directory/family.go)
owns the expected intervals for its own directory collectors. Each accepted tick offers the
full declared set, even when no snapshot is due or a collector produces no records. This is
configuration evidence, not poll completion. The catalogue still uses the interval-only stub.

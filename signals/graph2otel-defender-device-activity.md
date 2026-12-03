# Graph2otel Defender device activity [slug: graph2otel-defender-device-activity]

The foundation stub registers `defender.device_process` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md). [Blob defaults](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/blobpipeline/blobpipeline.go) supply the effective log-only interval.
It exposes only this collector's [expected interval](graph2otel-selfobs-collectors.md), not a successful
poll, an availability claim, or any of the product signal coverage for this family.

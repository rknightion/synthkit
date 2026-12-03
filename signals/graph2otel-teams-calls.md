# Graph2otel Teams calls [slug: graph2otel-teams-calls]

The foundation stub registers `teams.call_records` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md).
It exposes only this collector's [expected interval](graph2otel-selfobs-collectors.md), not a successful
poll, an availability claim, or any of the product signal coverage for this family.

The [passive projection](../internal/construct/graph2otel/teams-calls/) accepts assessed call
versions. It is not wired to the catalogue, even when `teams_calls` is enabled. The pinned
[call-record mapper](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords)
is the source for its `teams.call`, `teams.call_stream` and `teams.call_participant` records.

Call and roster rows use the call start as event time. Stream rows use their own start or
fall back to the segment start. A missing measurement is omitted, not replaced with zero.
Measured `audio_fec_used` is a string, unlike the native boolean `shared_reflexive_ip` flag.
The flag requires the same reported reflexive address from distinct endpoints in one assessed
version. The projection does not infer `average_audio_degradation` from concealment or grade.
`text_fields_truncated` counts fields clipped in that row and is absent when none are clipped.

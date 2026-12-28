# Graph2otel Teams calls [slug: graph2otel-teams-calls]

Source: graph2otel commit `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`, [collector and mapper](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords), [site classification](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/teams/sites) and [CQD limits](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/teams/quality/thresholds.go). The pinned catalogue is a lower bound; the mapper controls optional fields, bodies and types.

`teams.call_records` uses the `graph` transport. An accepted version emits `teams.call`, the dated `teams.call_stream` rows, then the `teams.call_participant` roster. Later versions keep the call and roster keys and reissue the full set. The roster digest in the body keeps distinct rows from collapsing at the same time. Call, session, segment, stream and participant IDs are structured metadata, not stream labels.

The log timestamp is source time: call and roster rows use the call start, and a stream uses its own start or falls back to the segment start. For ordinary calls, the model starts publishing 17 to 35 minutes after a call ends, at the next five-minute poll. See [source times on switch-on](../docs/control-plane.md#source-times-on-switch-on) for the demo exception. Observation time is the actual collection tick, not an alternative event time. If collection misses polls, the scheduler releases at most one version of a call at the next actual tick and holds subsequent versions for later polls. `start_time` and `end_time` are UTC RFC 3339 strings; duration, counts and numeric measurements retain native numeric types. Missing measurements are omitted, unlike a measured zero. The pinned exporter writes `audio_fec_used` as the string `"true"` or `"false"` when measured, unlike its native boolean flags.

Log `call_type` and `direction` retain Graph spellings such as `groupCall` and `callerToCallee`; `modalities` is a JSON array string. `media` is bounded, while `media_label` keeps the raw label. A measured zero in the first applicable video field prevents fallback; audio considers all present measures, with the first breach explaining the verdict. A good stream omits the cause in logs. The [call metrics family](graph2otel-teams-call-metrics.md) consumes the same assessed version and owns normalised metric labels and the 16-name site budget. Site lookup tries the whole subnet first, then endpoint IP, then public reflexive IP. A generated reflexive address must come from a declared documentation prefix that matches its own site. A browser without that evidence has no site match. Misses retain `unmapped` without coordinates. No external GeoIP database is modelled.

The model scales H264S VBSS `video_frame_rate` above 1 fps using the sender's connection type, transport, platform and site baseline. Healthy streams stay above 1 fps. Site incidents can reduce the measured rate below the pinned CQD limit.

The `shared_reflexive_ip` flag requires the same reported reflexive address from distinct endpoints in one assessed version. The projection does not infer `average_audio_degradation` from concealment or grade. `text_fields_truncated` counts clipped fields in a row and is absent when none are clipped.

The parent supplies the `teams` resource domain, graph2otel scope, `tenant_id`, `ingest_transport` and observation time. Independent log, metric, phone-report and voice-app projections use the same tenant call cohort. Phone-report and voice-app keys remain distinct where the source does not establish equality to Graph call IDs. An unsuccessful Direct Routing attempt can be reported by the phone collector without inventing connected media, a call-record version or a voice-app leg.

## Small tenant calibration

The [small tenant aggregates and 24 December decision](https://github.com/rknightion/synthkit/issues/894) supply the calibration targets. The six published bands cover roster size, audio RTT p99, low packet use, SATIN, Opus and dominant UDP. The [offline check](../internal/integration/graph2otel_calibration_test.go) gives the other nine explicit tolerances. These include model assumptions for PCMU prevalence and the combined share of the three leading codecs, since the source describes their prominence without exact percentages.

Run the check from the repository root.

```sh
go test ./internal/integration -run '^TestGraph2otelSmallTenantCalibration$' -count=1 -v
```

The runner loads the [shipped blueprint](../blueprints/graph2otel-small-tenant.yaml) and captures native OTLP logs offline. The cohort covers calls starting from Tuesday 08:00 until Wednesday 15:00 London time in January. A one-hour warm-up excludes switch-on samples. Every five-minute poll includes the intervening source minutes. A two-hour drain covers the maximum one-hour call, up to 40 minutes to first release and three further five-minute revisions.

Each accepted version counts once in the call log distribution. Audio streams count by direction and version, including later segments of calls that started in the window. Percentiles use nearest ranks. Low packet use requires the pinned `low_packet_utilisation` cause on an unclassified stream. Missing packet evidence has a different cause.

The model assumes half of internal groups draw four to six people where staffing permits. Phone calls retain two participants. It assumes a 15% chance of TCP fallback per reported endpoint before the tunnel adjustment. Audio has a 2% long-path component adding 250 to 410 ms, and an assumed 60% active share of segment time for packet counts. Phone and service senders use PCMU, browser senders use Opus and other clients draw from all three codecs. These splits fit aggregate observations and do not establish measured per-direction behaviour.

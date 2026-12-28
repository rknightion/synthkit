# Graph2otel Teams call metrics [slug: graph2otel-teams-call-metrics]

Source: graph2otel at `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`, specifically the
[collector](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords/collector.go),
[metric mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords/metrics.go),
[dimensions](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords/metric_dimensions.go),
[client window](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords/client_versions.go)
and [signal fixture](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callrecords/testdata/signals.json).
This is pinned source provenance, not live capture verification.

The `teams.call_records` Graph collector shares the five-minute publication schedule with the
call-record logs. The metrics select the first **complete** version from the same accepted records.
Points use collection time, not call or stream start. Later accepted versions can change the
recorded health but cannot contribute another call, stream, histogram sample, rating, failure or
client observation. A call with a changed source start or no room in the active call index can
still have logs without contributing those metrics. Starts outside the admission window do not
count. Changed start and capacity checks precede the end-time check; incompleteness alone is not
a skip reason. The active call index admits 250,000 IDs over the 30-day source-start retention
horizon. Synthkit keeps this projection state per tenant for the process lifetime; it does not
model checkpoint writes or direct notification ingress.

All instruments use native OTLP under resource `service.name=graph2otel`, without
`service.instance.id`. Each point carries `tenant_id` in addition to the attributes below.
Counters are monotonic cumulative sums, and histograms are cumulative explicit-bucket distributions.
The client snapshot is a gauge, not a cumulative count.

| Instrument | Kind | Unit | Point attributes beyond `tenant_id` |
|---|---|---|---|
| `teams.calls` | Counter | `{call}` | `type`, `call_health`, `has_video`, `has_sharing`, `has_pstn` |
| `teams.streams` | Counter | `{stream}` | `media`, `direction`, `site`, `connection_type`, `stream_health`, `stream_health_cause`, `transport`, `platform` |
| `teams.stream.rtt` | Histogram | `s` | `media`, `direction`, `site`, `connection_type` |
| `teams.stream.jitter` | Histogram | `s` | `media`, `direction`, `site`, `connection_type` |
| `teams.stream.packet_loss` | Histogram | `1` | `media`, `direction`, `site`, `connection_type` |
| `teams.stream.transport` | Counter | `{stream}` | `site`, `transport` |
| `teams.stream.feedback` | Counter | `{rating}` | `media`, `rating` |
| `teams.call.failures` | Counter | `{call}` | `failure_stage`, `reason_bucket` |
| `teams.call.health_transitions` | Counter | `{transition}` | `from_health`, `to_health` |
| `teams.call.metrics_skipped` | Counter | `{call}` | `reason_bucket` |
| `teams.client_versions` | Gauge | `{call}` | `platform`, `product_family`, `version_bucket` |

- Source logs keep spellings such as `groupCall` and `callerToCallee`. Metric labels use
  `group_call`, `peer_to_peer`, `caller_to_callee` and `callee_to_caller`. Unknown values use the
  bounded `unknown` label. `has_*` label values are strings: `true`, `false` or `unknown`.
- Only dated streams contribute stream metrics. The sender is the caller for `callerToCallee`
  and the callee for `calleeToCaller`; an unknown direction has no sender evidence. A good stream
  omits its cause in logs and has `stream_health_cause=none` on metrics. Only audio with observed
  sender `tcp` or `udp` contributes a transport count.
- A valid site is 1 to 48 ASCII bytes, begins with a letter, and then allows letters, digits,
  spaces, underscores or hyphens. The first 16 distinct valid names keep their slots; invalid
  names, reserved `other` and `overflow`, and names beyond the cap map to `overflow`. Absent site
  mapping stays `unmapped` and takes no slot. Site folding never changes a source log.
- RTT and jitter use the average measurement in seconds. Their inclusive bounds are `0.001`,
  `0.003`, `0.01`, `0.02`, `0.03`, `0.05`, `0.1`, `0.2`, `0.5`, `1`, `2`, `5`. Loss uses the
  average fraction in `[0,1]`; only video with an absent average may fall back to video packet
  loss. Its bounds are `0`, `0.001`, `0.005`, `0.01`, `0.02`, `0.05`, `0.1`, `0.2`, `0.5`, `1`.
  An absent or invalid measurement contributes nothing; a measured zero contributes to the first
  bucket and to the count.
- Feedback counts a rated endpoint at most once per session side and media (`notRated` does not
  count). Failures count each distinct stage and reason bucket once per call. The stages are
  `callsetup`, `midcall` and `unknown`. Non-empty reason text becomes `other`; an absent reason
  becomes `unspecified`. The skip reasons are `source_time_changed` and `capacity`.
- Client versions count a call once per platform, product family and version bucket in the
  latest 60 call-end minutes of the collector snapshot. Session and segment client or failure
  evidence may exist even when no dated stream exists. Version labels keep only a one-digit major
  (`0` through `9`) or a numeric `20xxx` through `29xxx` train. Absent versions are `unknown`;
  malformed or out-of-domain versions are `other`. Expired buckets disappear rather than emit zero.

## Scheduled ratings and revisions

[Microsoft's CQD guide](https://learn.microsoft.com/en-us/microsoftteams/quality-of-experience-review-guide)
describes a Rate My Call prompt after one in ten calls. Thumbs down and up correspond to
one and five stars. The scheduler uses the [Graph feedback values](https://learn.microsoft.com/en-us/graph/api/resources/callrecords-userfeedback?view=graph-rest-1.0)
`bad` and `excellent`. It assumes that 20% of prompted client endpoints respond and that
10% of responses are negative. Service and PSTN endpoints supply no feedback.

The model assumes that one in ten revised calls receives its audio packet counts in the
second version. The first version can still report latency, jitter and loss. Where no
other media determines health, enough packets can move the call from `unclassified`
to `good` or `poor`. Only the transition adds to the first version's counts.

The healthy voice fixture keeps each call's start time stable and stays below the active
index limit. That explains the absence of `teams.call.metrics_skipped` in the catalogue
and the empty inputs to main panel 398 and Teams panel 133. The
[projector tests](../internal/construct/graph2otel/teams-call-metrics/project_test.go)
exercise both skip reasons directly.

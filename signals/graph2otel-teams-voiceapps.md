# Graph2otel Teams voice apps [slug: graph2otel-teams-voiceapps]

The Teams voice-app family projects the voice analytics and configuration of one tenant. The
[pinned voice analytics mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/voiceapps/voiceapps.go),
[its metric mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/voiceapps/metrics.go),
[auto attendant mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/autoattendants/autoattendants.go)
and [call queue mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/callqueues/callqueues.go)
are the source of the wire contract. These are offline source and model observations, not a live
Teams capture or readback from Grafana.

## Voice analytics

`teams.voice_apps` ordinarily reads both report streams over `vaac` on a five-minute collection grid
with a 15-minute safety lag. See [source times on switch-on](../docs/control-plane.md#source-times-on-switch-on)
for the demo exception. `teams.auto_attendant_call` and `teams.call_queue_call` use their individual
leg ends, not the Graph call start, the Graph call-record publication time, or the poll time.
`teams.call_queue_batch` instead uses the processing time. VAAC `conference_id` and `dialog_id`
are source-specific keys, not aliases for Graph `call_id`. A queue leg without a dedupe key may
appear as evidence in logs, but must not contribute a histogram observation or a rate denominator.

Each due VAAC poll reports one completion for both streams. A window can be empty even while
newer legs wait for the safety lag. Rows in the drained window make it populated even if dedupe
suppresses their export. The in-memory watermark marks the lagged end drained by both streams,
not the latest report row or export time. An empty drained window can advance it; a gap beyond
the scanned overlap cannot. This is not a durable checkpoint or delivery receipt.

The synthetic queue consumes prepared inbound PSTN calls. A report leg must match the
shared assignment's site, ingress number, phone route, resource account and selected config
IDs. One ingress can offer several queues; the source chooses one option and the projector does
not redial, reselect or read Graph record revisions as new arrivals. Menu entry and agent answer
fit inside the source call's time budget. Each queue uses its own roster of tenant users. An
opted-in user cannot answer another leg while occupied, even if listed in more than one queue.
Switch-on calls publish immediately but share the same agents as ordinary calls. A caller
can use a gap between existing reservations if the talk ends by the next reservation.
An agent becomes free at the previous leg's end, even if that leg has yet to publish.
As arrivals rise, a call can wait for that user's release, disconnect, time out, or hit a
configured queue limit. The wait is not the talk time. Logs retain participant details, not
metric dimensions or stream labels.

| Native OTLP instrument | Kind | Unit | Reading |
| --- | --- | --- | --- |
| `teams.auto_attendant.calls` | Monotonic sum | `1` | Cumulative legs by `auto_attendant` and bounded `voice_outcome`. |
| `teams.call_queue.wait_time` | Explicit histogram | `s` | Cumulative measured waits by `queue`; bounds 1, 5, 10, 20, 30, 60, 120, 300 and 600. |
| `teams.call_queue.answer_rate` | Gauge | `1` | Answered legs divided by newly admitted legs with known results, by `queue`. |
| `teams.call_queue.abandon_rate` | Gauge | `1` | On the same denominator, only `disconnected` with no target or `Disconnect` counts as abandonment. |
| `teams.call_queue.count` | Gauge | `{call_queue}` | Configuration inventory by `routing_method`, including `unknown` for an unmapped route method. |

A known timeout or overflow contributes to the denominator but neither numerator. Missing waits
are not zero waits. A queue with no known results has no shares in the batch log and no rate
points in that publication. The batch log keeps numerator, denominator and shares together;
use it to count actual batches, not repeated gauge points. The native exporter adds `tenant_id`;
leg IDs are not metric dimensions.

The pinned VAAC collector publishes those ratios after saving progress. The
[pinned observable gauge callback](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/emitter.go)
reads the latest published set for each tenant. In synthkit the registered exporter re-observes
it at the effective metrics cadence: 60 seconds by default, or the explicit, cost-bearing
[`high_dpm.metric_interval`](../docs/blueprints.md#identity-and-shape) override. A read without a
publication repeats the last ratios at the current point time. A new publication replaces the
whole set, so an empty or unknown-only publication clears it; before the first publication
there are no ratio points. Re-observation does not replay batch or leg logs or complete another
poll. These ratios describe the last VAAC batch, not a rolling rate or the hourly Admin inventory
count below.

## Admin snapshots and limits

`teams.auto_attendants` and `teams.call_queues` use `teams_admin` every hour. The
`teams.auto_attendant` and `teams.call_queue` snapshots repeat without changing object IDs or
configuration hashes. Each app in the shared inventory has one snapshot, even if its resource
account has no external number. Each due inventory poll reports its own completion based on its
object count, without a window watermark. Diagnostics alone do not make an empty queue inventory
populated. Snapshots have no source times; order them by collection time.
On each advancing tick, the registered exporter re-observes the last Admin queue count with the
current point time. This follows the exporter's effective cadence: 60 seconds by default, or the
explicit, cost-bearing [`high_dpm.metric_interval`](../docs/blueprints.md#identity-and-shape) override.
Only the hourly Admin source poll replaces the count; a completed empty inventory replaces the
method buckets with no points. Exporter observations do not replay Admin logs or completions and
are independent of the VAAC call report windows.
The mapped Teams Admin configuration flags are `"true"` or `"false"` strings on the wire and in
`config_sha256` input. This does not change VAAC's native boolean `first_is_caller` when present.
List attributes are comma-separated strings on the wire; the lists are hashed as ordered arrays
before that conversion. A list clipped to 100 entries keeps its original integer `_count` and
carries the string `"true"` in `_truncated`; an unclipped list has no truncation flag.
Each attendant menu follows the declared queue order. Transfer targets
are queue resource-account IDs (`ApplicationEndpoint`), not the config GUIDs used by VAAC to
join report legs to snapshots. Action and target-type lists remain positional; the target ID list
excludes the disconnect option. An omitted queue policy does not assert a routing method or set
a timeout or overflow threshold. An explicit positive timeout used for queue routing is reported
in `call_queue_timeout_threshold_seconds` as an integer for whole seconds or a double for fractional
seconds, matching the pinned call queue mapper. `teams.call_queue_diagnostic` is envelope evidence,
not queue-specific. It groups duplicate `(level, message)` entries within a poll and carries no
configuration hash. A clean response does not invent a warning.

The pinned mapper describes more optional fields than a default modeled route substantiates.
In particular, local PSTN route labels are not copied into VAAC call type or connectivity columns;
VAAC menu-flow and final-action domains are not inferred from test placeholders. No malformed
unkeyed rows are injected into healthy scheduler output to populate the diagnostic dashboard panel.
These polls finish at the simulation tick, with no separately modelled source latency. The next
export can repeat the observer's last state but cannot complete a new poll before its due slot.
Registration alone does not run a poll. The shared-inventory adapter does not itself register the
family or schedule the source calls.

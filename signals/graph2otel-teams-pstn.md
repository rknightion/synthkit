# graph2otel Teams phone reports [slug: graph2otel-teams-pstn]

The `teams_pstn` runtime projection consumes the shared Teams call scheduler to emit two Graph phone reports. Calling Plan and Operator Connect calls enter `teams.pstn_calls`; only Direct Routing attempts enter `teams.direct_routing_calls`. A Direct Routing attempt is not an extra PSTN usage row. The family adds no call volume of its own.

The reports have separate row identities and windows. `teams.pstn_call.call_id` joins the synthetic call record. Direct Routing retains its own row `id` and `correlation_id`; neither implies a Graph call record or voice-app join. Both mappers admit the optional `user_id`, `user_display_name` and `user_principal_name` log attributes. In the synthetic reports these are the subscriber's own fields or the addressed service number's assigned resource-account fields, including on a failed Direct Routing setup where the account is known. An account is not an answering agent or a voice-app configuration ID. Missing fields stay absent. Both numbers, the selected trunk and its result come from that same call. The trunk FQDN is shared with gateway inventory. IDs and phone numbers stay in record attributes, never in metric dimensions or Loki stream labels.

Ordinary polls run on a five-minute grid with a 15-minute safety lag and a 24-hour overlap. See [source times on switch-on](../docs/control-plane.md#source-times-on-switch-on) for the demo exception. A row cannot be collected before its call or attempt finishes. A late completed row inside the overlap is released once on a subsequent poll. With [collector self-observability](graph2otel-selfobs-collectors.md) enabled, each completed source window reports `success` if it accepted new rows or `empty` if it accepted none. It reports the actual drained window end, not the newest row's timestamp. Between polls, an export may repeat the latest metric values but does not count as another run or advance the cursor. A failed call is a report row, not a failed scrape. The drain is atomic in simulation time; the model does not measure request latency, Graph delivery delay, durable checkpoints or sink acceptance. Connection and source event times are separate from metric collection time. The shared exporter supplies `tenant_id`, `ingest_transport="graph"`, `graph2otel.event_domain="teams"`, the native event name and the `github.com/rknightion/graph2otel` scope.

When bounded catch-up skips source minutes, or a prepared batch never reaches the reports, the poll still drains available rows. It reports `partial` with accepted rows or `failure` without them, and clears the completed watermark. Each report keeps its own poll clock. It publishes a new watermark only when its full scan, including overlap, is past the missing input and its end is covered. This starts a new complete window; it does not repair or certify the skipped minutes. A tick cancelled before preparation does not lose source input if the next catch-up covers it.

| INFO event | Body | Source time and key facts |
| --- | --- | --- |
| `teams.pstn_call` | `Teams PSTN call` | Call start. Includes source row and call IDs, caller/callee, user attributes where known, start/end, connected seconds, connectivity and call/inventory type. Subscriber calls use `user_in` or `user_out`; service numbers use `ucap_in` or `ucap_out`. |
| `teams.direct_routing_call` | `Teams Direct Routing call` | Connected start, otherwise invite, then failure. Types include `ByotOut`, `ByotIn` and `ByotInUcap`. The latter identifies an inbound service target even if the attempt failed before reaching an app. Failed setups have elapsed attempt time but zero connected seconds, no connected start or end, and no invented call-record ID. The source success flag and SIP code remain separate evidence on the same row. |
| `teams.direct_routing_poll` | `Teams Direct Routing poll effectiveness (<sha256 of normalised trunk>)` | Poll collection time. Per trunk with new rows, integer `poll_attempts`, `effective_attempts` and `source_success_sip_4xx` describe the same rows used by the effectiveness gauge. The digest distinguishes bodies at the same time without indexing the trunk. |

Optional fields with no source fact are omitted, including PSTN `license_capability` and unsupported billing, conference, sub-reason, bypass and location fields. A calling-plan route does not establish a licence. The pinned mapper also accepts other PSTN call types, but the model emits only the populations it has typed source facts for.

Counters accumulate from accepted rows. PSTN connected minutes add the same seconds shown on the accepted rows, divided by 60. Direct Routing labels normalise the trunk (invalid becomes `unknown`) and classify an integral SIP code 100 to 699 by class (`1xx` to `6xx`, otherwise `unknown`). Source success takes priority over SIP. Otherwise 486 and 600 are `busy`; an explicit false flag or remaining 4xx, 5xx or 6xx code is `failed`; absent evidence is `unknown`. Effectiveness is `(answered + busy) / all new attempts` among the rows accepted by the latest poll, even when source coverage is partial. Polls with no accepted rows remove the gauge snapshot rather than emitting zero. A `trunk_sip_failure` incident changes the selected trunk's source result when the attempt starts; the report consumes that same result and never draws a second failure at collection time.

```yaml signals
family: graph2otel-teams-pstn-calls
scope: substrate
sink: otlp
labels:
  tenant_id: shared tenant
  call_type: PSTN call type
  connectivity_type: [calling_plan, operator_connect, unknown]
metrics:
  - {root: teams.pstn.calls, type: counter, unit: "{call}", v: ok}
```

```yaml signals
family: graph2otel-teams-pstn-minutes
scope: substrate
sink: otlp
labels:
  tenant_id: shared tenant
metrics:
  - {root: teams.pstn.minutes, type: counter, unit: min, v: ok}
```

```yaml signals
family: graph2otel-teams-direct-routing-calls
scope: substrate
sink: otlp
labels:
  tenant_id: shared tenant
  trunk_fqdn: normalised shared trunk DNS name
  outcome: [answered, busy, failed, unknown]
  sip_class: [1xx, 2xx, 3xx, 4xx, 5xx, 6xx, unknown]
metrics:
  - {root: teams.direct_routing.calls, type: counter, unit: "{call}", v: ok}
```

```yaml signals
family: graph2otel-teams-direct-routing-effectiveness
scope: substrate
sink: otlp
labels:
  tenant_id: shared tenant
  trunk_fqdn: normalised shared trunk DNS name
metrics:
  - {root: teams.direct_routing.network_effectiveness_ratio, type: gauge, unit: "1", v: ok}
```

Source at graph2otel commit `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`: [PSTN mapper and instruments](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/pstncalls), [Direct Routing mapper, instruments and failure fixtures](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/directroutingcalls) and [phone report poll defaults](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/phonewindow/window.go).

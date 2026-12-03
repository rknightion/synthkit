# Graph2otel Teams Phone snapshots [slug: graph2otel-teams-phone]

These snapshots describe the current tenant estate, not the history of a number assignment or a device connection. The three logical collectors (`teams.phone_numbers`, `teams.user_configuration` and `teams.sip_devices`) use Graph with a one-hour default poll interval. Inventory twins have no source event timestamp. Source change dates, when reported, stay on the record as attributes. The collection timestamp is the observation time.

## Collector health

All three are registered snapshots at the source pin, not window collectors. Each due snapshot reports its own completion to [collector health](graph2otel-selfobs-collectors.md) when enabled. A completed walk with no modelled rows reports `empty`, even if it emits a completion marker or a zero-valued gauge. A nonempty walk reports `success`. Finish stays on the simulation clock. Elapsed time models one logical Graph list operation per poll, even for an empty list, plus one sequential health read per modelled SIP device. This fixture estimate does not model HTTP pagination or retries and is not a measurement of Graph latency, local projection or export time. Between polls, an export can repeat the previous scrape metrics but does not count a new run. None of these snapshots sets a watermark or supplies an event timestamp to the twins.

## Numbers and user configuration

`m365.teams.phone_number` and `m365.teams.user_configuration` are INFO twins. A number's `assignment_target_id` joins to the `id` of its user or resource account, not to a voice application's configuration ID. The user twin's optional `telephone_numbers` and `effective_policy_assignments` are JSON strings. `enterprise_voice_enabled` is a string when present, including `false`; an unreported value is omitted from the twin.

The phone adapter consumes the same tenant voice inventory as the other voice families. Each reserved number has its own stable row ID. An assigned number supplies the telephone value for its one owning subscriber or resource account. An unassigned number has no target and creates no user telephone entry. A resource account can be present without a number. Route type is omitted when the reservation has no declared route. Assignment category, enterprise voice state, feature flags, policies and other optional source fields are not inferred from having a number. The catalogue must supply the shared inventory before the adapter can emit these observations.

The numbers and user configuration collectors each stamp their twins with their own `snapshot_id`. The INFO `m365.teams.phone_inventory_snapshot` completion marker carries that ID, the logical `collector`, and `entity_count` as decimal text, including `0` for a complete empty inventory. Completion describes the source walk, not delivery to Loki.

| Native OTLP gauge | Unit | Point attributes in addition to `tenant_id` |
| --- | --- | --- |
| `m365.teams.phone_numbers.total` | `{number_capability}` | `number_type`, `assignment_status`, `activation_state`, `capability` |
| `m365.teams.phone_numbers.unassigned` | `{number}` | None |
| `m365.teams.user_configuration.users` | `{user}` | `account_type`, `enterprise_voice_enabled` |
| `m365.teams.user_configuration.effective_policy_assignments` | `{policy}` | `policy_type` |

On each advancing tick, the registered exporter re-observes the last numbers and user-configuration gauge sets with the current point time. This follows the exporter's effective cadence: 60 seconds by default, or the explicit, cost-bearing [`high_dpm.metric_interval`](../docs/blueprints.md#identity-and-shape) override. The hourly source polls alone replace those sets and emit the inventory twins. Exporter observations do not replay twins or advance collector health, and there is no gauge set before its first snapshot.

The `total` gauge counts a number once in each distinct capability bucket, so summing over capabilities can overcount the inventory. It is not a counter. The unassigned gauge counts rows, not capabilities. Unrecognised metric dimensions fall into `unknown` without rewriting the underlying twin. Policy buckets count only populated assignments and always include `TeamsCallingPolicy`, `OnlineVoiceRoutingPolicy` and `unknown`, even when zero.

Pinned graph2otel provenance: [`numbers/collector.go`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/teamsphone/numbers/collector.go), [`users/collector.go`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/teamsphone/users/collector.go), and [`inventory/inventory.go`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/teamsphone/internal/inventory/inventory.go).

## SIP devices

`m365.teams.sip_device` is an INFO observation of a SIP device and its matching Graph health object. Device and connection health are separate optional fields. `software_update_readout` is `reported` or `not_reported` based on the presence of status objects. Neither value implies software compliance. The shared inventory supplies identity only, so the adapter reports `not_reported` and does not add device or connection health. The source supplies no user assignment, inventory completion marker or SIP device gauge.

Pinned graph2otel provenance: [`sipdevices/collector.go`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/sipdevices/collector.go) and the source [attribute encoder](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/emitter.go) for the comma-joined list representation.

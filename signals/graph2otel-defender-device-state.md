# Graph2otel Defender device state [slug: graph2otel-defender-device-state]

Enable `integrations.graph2otel.defender_device_state.enabled` to project the shared synthetic
roster through `BuildWithRoster`. By default the runner selects one workstation per tenant user.
An explicit `device_count` selects the first users in census order. Only the Windows cohort
contributes rows. A zero count keeps all five collector registrations and emits no device logs.
Standalone `Build()` has no roster and exposes only the `defender.device_network` interval.

Each event name below is also its collector name. These log-only collectors use the
[15-minute blob interval](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/blobpipeline/blobpipeline.go).
The [expected interval gauge](graph2otel-selfobs-collectors.md) reports 900 seconds per
`tenant_id` and `io.m7kni.exporter.collector.name`. There are no product metrics.
The exporter writes native OTLP `INFO` logs under `service.name=graph2otel`,
`graph2otel.event_domain=defender` and scope `github.com/rknightion/graph2otel`.
Every row includes string attributes `tenant_id`, `ingest_transport=blob`, `device_id`,
`device_name` and `machine_group`.

| Event | Pinned mapper | Observation |
|---|---|---|
| `defender.device_network` | [DeviceNetworkEvents](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/devicenetwork/devicenetwork.go) | A representative connection from the device's declared site address to a documentation endpoint |
| `defender.device_logon` | [DeviceLogonEvents](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/devicelogon/devicelogon.go) | An observed local console logon |
| `defender.device_event` | [DeviceEvents](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/deviceevent/deviceevent.go) | `ScriptContent` containing a fictional comment only |
| `defender.device_info` | [DeviceInfo](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/deviceinfo/deviceinfo.go) | A workstation snapshot |
| `defender.device_network_info` | [DeviceNetworkInfo](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/devicenetworkinfo/devicenetworkinfo.go) | A network adapter snapshot |

Join on `tenant_id` and the roster's Defender `device_id`. Device names and groups are
descriptive. Only DeviceInfo carries the separate, optional `aad_device_id`. An absent registration
is omitted. The reference establishes neither enrolment nor join state. No observation starts a
connection, runs code, logs on, queries an endpoint or changes the OS or device.

## Time and volume per Windows workstation

The [shared mapper](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/defender.go)
uses `properties.Timestamp` as log time. Only the latest 15-minute window is emitted.
Both snapshots use its end, two minutes before the poll. Each repeats 96 times per full day.
Events precede the snapshots by 1 to 45 seconds and follow the site's local working week.

The model retains one representative service connection per working hour between 08:00 and
18:00, one local console logon on arrival and one weekly inventory observation. With uninterrupted
polls and an available address, a full working week contributes 50 `ConnectionRequest` rows,
five `LogonSuccess` rows with `logon_type=Local` and one `ScriptContent` row in total.
The connection's `local_ip` matches its adapter. If the site address pool runs out, the adapter
omits `ip_addresses` and the connection is absent. The other rows remain eligible.

Stream `report_id`, ports, numeric process IDs and file sizes in bytes are doubles.
Flags, unique IDs, UTC process times and JSON columns such as `logged_on_users` are strings.
The snapshots omit action, process and report fields.

## Windows catalogue omissions

The [DeviceInfo mapper](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/deviceinfo/deviceinfo.go)
reads `OnboardingStatus` separately from sensor health. The shared roster supplies no onboarding
fact, so DeviceInfo omits `onboarding_status` even when the sensor is active. The separate
exposure graph sample describes its own source. An Entra registration alone supplies neither
`join_type` nor `is_azure_ad_joined`. The [macOS sample](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/deviceinfo/deviceinfo_test.go)
supplies no Windows values for `client_version`, `os_distribution` or `registry_device_tag`.

The [network adapter sample](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/devicenetworkinfo/devicenetworkinfo_test.go)
describes a tunnel. It supplies no Windows pair for `network_adapter_name` and
`network_adapter_type`. The mapper keeps empty parentheses in the body without the adapter name.
The [logon](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/devicelogon/devicelogon_test.go)
and [connection](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/devicenetwork/devicenetwork_test.go)
samples carry POSIX user data in `additional_fields`. Both Windows streams omit that column.

# Graph2otel Defender device state [slug: graph2otel-defender-device-state]

The foundation stub registers `defender.device_network` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md). [Blob defaults](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/blobpipeline/blobpipeline.go) supply the effective log-only interval.
It exposes only this collector's [expected interval](graph2otel-selfobs-collectors.md), not a successful
poll, an availability claim, or any of the product signal coverage for this family.
The existing blueprint selector still selects only that stub.

## Passive roster projection

The prepared `BuildWithRoster` path is not wired to the catalogue. It takes an explicit cohort from the same fictional tenant; an empty cohort emits no device records. The five log-only observations use `blob` transport and the [shared OTLP envelope](graph2otel-selfobs-exporter.md).

| Event | Pinned mapper | Observation |
|---|---|---|
| `defender.device_network` | [DeviceNetworkEvents](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/devicenetwork/devicenetwork.go) | A representative connection from the device's declared site address to a documentation endpoint |
| `defender.device_logon` | [DeviceLogonEvents](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/devicelogon/devicelogon.go) | An observed local console logon |
| `defender.device_event` | [DeviceEvents](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/deviceevent/deviceevent.go) | `ScriptContent` containing a fictional comment only |
| `defender.device_info` | [DeviceInfo](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/deviceinfo/deviceinfo.go) | A workstation snapshot |
| `defender.device_network_info` | [DeviceNetworkInfo](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/devicenetworkinfo/devicenetworkinfo.go) | A network adapter snapshot |

Use `tenant_id` and the roster's Defender `device_id` to join these tables. Device names and groups are descriptive, not join keys. Only DeviceInfo carries the separate, optional `aad_device_id`. An absent registration is omitted, not replaced by an Intune key, hardware UUID, or Entra directory object ID. The reference establishes neither enrolment nor join state. No observation starts a connection, runs code, logs on, queries an endpoint, or changes the OS or device.

The source time precedes collection by a modelled delay; only the newest poll window is observed. The connection's local IP matches the adapter snapshot. When the declared site runs out of addresses, the snapshot omits its address list and the connection observation is absent. Following the pinned mappers, stream report IDs and numeric process fields are doubles, known boolean flags are strings, and JSON-valued columns stay strings. The two snapshots omit action, process and report fields.

DeviceInfo leaves `os_distribution` unasserted: the pinned mapper reads it independently of
`os_platform`, and the [macOS sample](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/deviceinfo/deviceinfo_test.go)
does not establish a Windows value. DeviceNetworkInfo omits `network_adapter_name` and
`network_adapter_type`: the [tunnel sample](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/devicenetworkinfo/devicenetworkinfo_test.go)
does not establish a pair for this Windows adapter. The mapper's body keeps empty parentheses
when the adapter name is absent. Reported adapter status and addresses are unchanged.

The endpoint models Windows only. The shared roster declares no operating system, so the projection
follows the Intune families' census rule: one cohort in five is macOS and is not modelled here, and
every remaining device is the same Windows 11 endpoint that Intune, device activity and the
vulnerability inventory describe. Mac sensor columns, POSIX `additional_fields`,
`client_version` and `registry_device_tag` are not emitted.

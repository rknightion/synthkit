# Graph2otel Defender device activity [slug: graph2otel-defender-device-activity]

Enable `integrations.graph2otel.defender_device_activity.enabled` to project the shared synthetic
roster through `BuildWithRoster`. By default the runner selects one workstation per tenant user.
An explicit `device_count` selects the first users in census order. Only the Windows cohort
contributes rows. A zero count keeps all five collector registrations and emits no device logs.
Standalone `Build()` has no roster and exposes only the `defender.device_process` interval.

Each event name below is also its collector name. These log-only collectors use the
[15-minute blob interval](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/blobpipeline/blobpipeline.go).
The [expected interval gauge](graph2otel-selfobs-collectors.md) reports 900 seconds per
`tenant_id` and `io.m7kni.exporter.collector.name`. There are no product metrics.
The exporter writes native OTLP `INFO` logs under `service.name=graph2otel`,
`graph2otel.event_domain=defender` and scope `github.com/rknightion/graph2otel`.
Every row includes string attributes `tenant_id`, `ingest_transport=blob`, `device_id`,
`device_name` and `machine_group`.

| Event | Source table | Mapper at graph2otel `752c2ae` |
|---|---|---|
| `defender.device_process` | `DeviceProcessEvents` | [deviceprocess.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/deviceprocess/deviceprocess.go) |
| `defender.device_file` | `DeviceFileEvents` | [devicefile.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/devicefile/devicefile.go) |
| `defender.device_file_certificate` | `DeviceFileCertificateInfo` | [devicefilecert.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/devicefilecert/devicefilecert.go) |
| `defender.device_image_load` | `DeviceImageLoadEvents` | [deviceimageload.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/deviceimageload/deviceimageload.go) |
| `defender.device_registry` | `DeviceRegistryEvents` | [deviceregistry.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/deviceregistry/deviceregistry.go) |

The [shared Defender mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/defender.go)
uses `properties.Timestamp` as log time. The model places source observations in the latest
15-minute window ending three minutes before the poll. It skips missed windows.
`report_id`, numeric process and session IDs and file sizes in bytes are OTLP doubles.
Process unique IDs, digests and UTC creation times are strings. Defender flags use the strings
`true` and `false`. The mapper omits unknown fields. Certificate snapshots have no action or
initiating process.

Join on `tenant_id` and the roster's Defender `device_id`. Entra and Intune device IDs are
separate and do not appear here. The user account comes from the same census entry as the
workstation. Within each machine, use `process_unique_id` and `initiating_process_unique_id`
to follow the parent and child, and `sha1` to link the file, image and certificate.
The certificate row describes a fresh observation of installed signing metadata at each poll.

All filenames, digest inputs, paths and status values are fictional. Command-line columns
contain only the corresponding fictional image name, without arguments. The family does
not run processes, write files or registry keys, or perform any security operation.

## Volume per Windows workstation

A managed desktop checks its installed plugin at each poll and refreshes the workspace every
four hours, staggered by census position. This models one background maintenance task.
Over 24 uninterrupted hours the model emits 96 certificate snapshots and six refresh groups.
Each group contributes two `ProcessCreated` rows, one `FileCreated`, one `ImageLoaded` and one
`RegistryValueSet`. The four activity streams therefore add 30 rows per workstation per day.

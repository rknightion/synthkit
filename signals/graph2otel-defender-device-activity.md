# Graph2otel Defender device activity [slug: graph2otel-defender-device-activity]

The reachable `integrations.graph2otel.defender_device_activity.enabled` path still registers only
`defender.device_process`, as named by the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md).
Its [expected interval](graph2otel-selfobs-collectors.md) describes configuration, not successful
polling or availability. It emits no device observations.

The child package's explicit `BuildWithRoster` path prepares the five log-only collectors below.
It is not called by the runner. An empty selection on this path reports expected intervals only;
a nonempty selection must come from the bound fictional tenant's shared roster. Every collector
uses the `blob` transport and the 15-minute [blob poll default](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/blobpipeline/blobpipeline.go).
No Azure connection is made, and no product metrics or dashboard coverage are claimed.

| Native OTLP event and collector | Source table | Mapper at graph2otel `752c2ae` |
|---|---|---|
| `defender.device_process` | `DeviceProcessEvents` | [deviceprocess.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/deviceprocess/deviceprocess.go) |
| `defender.device_file` | `DeviceFileEvents` | [devicefile.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/devicefile/devicefile.go) |
| `defender.device_file_certificate` | `DeviceFileCertificateInfo` | [devicefilecert.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/devicefilecert/devicefilecert.go) |
| `defender.device_image_load` | `DeviceImageLoadEvents` | [deviceimageload.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/deviceimageload/deviceimageload.go) |
| `defender.device_registry` | `DeviceRegistryEvents` | [deviceregistry.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/deviceregistry/deviceregistry.go) |

The [shared Defender mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/defender.go)
binds log time to `properties.Timestamp`, not the envelope or collection time. The model uses a short
publication delay and emits the latest poll window once, without replay or missed-window backfill.
All five events are `INFO` in the `defender` domain. Numeric columns such as `report_id`, process IDs
and file sizes are OTLP doubles; Defender flags are the strings `true` and `false`. Unknown or
inapplicable fields are omitted. Certificate rows have no action or initiating process.

The model observes only the selected fictional workstations. All five tables carry the shared
roster's Defender machine ID and fictional name as `device_id` and `device_name`. Entra and Intune
device IDs are separate and do not appear here. Scope joins to the tenant and use `device_id`,
not the name, as the machine key. A shared fictional name or person is not evidence of a join to
another product. A routine workspace refresh links process creation, file creation, image load and
a status value observation. Use the process unique IDs within that machine to follow parent and
child processes, and `sha1` within that machine to link the file, image and certificate. A fresh
observation of the installed signing metadata repeats at each poll, even when no refresh happened.
This is not a replay of the same source row, and does not
represent a certificate file. All filenames, digest inputs, paths and status values are fictional;
command-line columns contain only the corresponding fictional image name, without arguments.
The family does not run processes, write files or registry keys, or perform any security operation.

Only the roster's Windows endpoints are projected. The shared roster declares no operating system;
the Intune families' census rule makes one cohort in five macOS, and those devices are omitted.

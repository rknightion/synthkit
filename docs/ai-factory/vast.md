---
kind: reference
reader: user
---

# VAST storage telemetry

The `vast` integration models selected Prometheus families from the external VAST
4.2 to 4.4 exporter. It runs offline and sends substrate metrics through Remote
Write. The VMS exporter bundled with 4.5 and later is outside this profile.

## Select storage

Start with the [two-cluster fixture](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/vast.yaml).
Under `gpu_compute.storage_clusters`, attach each cluster to a frontend fabric.
Give each selected cluster at least one `cnode` and one `dnode`. Other device
kinds, including a generic `storage_endpoint`, fail validation. Declare a node
NIC on that fabric to include its state.

| Setting | Required value |
| --- | --- |
| `integrations.vast.gpu_storage_clusters` | One or more distinct storage names. Omit other GPU selectors and environment fan-out. |
| `integrations.vast.version` | One of `"4.2"`, `"4.3"`, `"4.4"`. |
| `integrations.vast.view_path` | Exactly `/tenant-01/view-01`. This reserved example supplies both view and quota labels. |

Use fictional cluster, device and NIC names because these appear on metrics.
The exporter uses a fixed fictional user. You cannot supply dataset paths or
user names. The [reference estate](../ai-factory.md) selects the 4.4 profile for
`storage-a`.

## Observe failures

Target a selected storage key such as `storage:storage-a` on the `gpu_storage`
axis. The fixture declares a scenario called `storage-pressure`.

| Mode | Effect at full intensity |
| --- | --- |
| `vast_dnode_failure` | The first DNode in canonical key order switches from active to failed at any positive intensity. |
| `gpu_storage_latency` | Mean read, write and view metadata latency rises tenfold. Other compatible consumers can observe the shared slowdown. |
| `vast_capacity_near_full` | Physical and logical space in use rise from 60% to 98%. |
| `vast_quota_limit` | The view grows from half its hard quota to the limit and the quota OK gauge falls to zero. |

Capacity, quota use and latency vary linearly with intensity. When the incident
ends, gauges and the mean for new observations recover. Compare successive
increments of the latency sum and count to see this change. The
[signal contract](https://github.com/rknightion/synthkit/blob/main/signals/vast.md)
describes the synthetic units and the limits of the exporter evidence.

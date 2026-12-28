# Run:ai v2.17 scheduler metrics

The [archived v2.17 Published Run:ai Metrics table](https://web.archive.org/web/20250123011514/https://docs.run.ai/v2.17/developer/metrics/metrics/#published-runai-metrics)
is the source for every row below. The 23 January 2025 snapshot lists metric name,
labels, measurement and description. Its label glossary identifies `gpu` as the
GPU index and `node` as the node name. The metric rows use `workload_id` even
though the glossary lists `workload_uuid`. Use the row spelling.

| Published metric | Complete labels | Measurement and model |
| --- | --- | --- |
| `runai_allocated_gpu_count_per_gpu` | `gpu, clusterId, node` | 1 when hosting a pod, 0 otherwise |
| `runai_allocated_gpu_count_per_pod` | `clusterId, pod_name, pod_uuid, pod_namespace, node` | GPUs held by this pod |
| `runai_gpu_utilization_per_pod_per_gpu` | `clusterId, pod_name, pod_uuid, pod_namespace, node, gpu` | Per-device utilisation in percent, 0 to 100 |
| `runai_requested_gpus_per_workload` | `clusterId, workload_type, workload_id, workload_name, project` | Whole GPUs requested |
| `runai_wait_time_seconds_per_workload` | `clusterId, workload_id, workload_name` | Total wait in seconds for this execution |
| `runai_allocated_gpu_count_per_project` | `clusterId, project` | Whole GPUs held |
| `runai_project_guaranteed_gpus` | `clusterId, project` | Whole GPUs guaranteed |
| `runai_queue_info` | `memory_quota, cpu_quota, gpu_guaranteed_quota, clusterId, nodepool, queue_name, department` | Information row, modelled value 1 |

These are substrate-scoped Prometheus remote-write snapshots once a minute.
Gauge encoding and the information value are modelling choices. The reference
does not publish TYPE lines or specify the numeric information value. The CPU
and memory quota strings come from the blueprint without unit conversion.
The queue takes its name from the project and its node pool from the scheduler.
The Kubernetes cluster name supplies `clusterId`. These are synthetic choices
of values for documented labels.

The [GPU fixture](../docs/ai-factory/fixture.md) supplies admission, the effective
project quota, worker placements, cycle execution IDs and physical utilisation.
The shared Kubernetes UID identifies each pod. GPU minor numbers match the
[DCGM profile](dcgm.md). Only held pods produce pod rows. Loss of one GPU can
release the entire gang. A missing device has no DCGM reading and a Run:ai
ownership flag of zero. Wait includes elapsed scheduled pending time plus 60
seconds per observed blocked, preempted or retry minute. The extra wait resets
on restart or execution change. Demand and wait end at the completion boundary.

See the [query and cardinality limits](../docs/ai-factory/runai.md).
[SK-136 (Run:ai event and exporter evidence)](../cantfind.md) tracks omitted
signals and unverified encoding details.

## Inventory [slug: runai]

All rows share the cluster label. See the table above for each remaining label set.

```yaml signals
family: runai
scope: substrate
sink: promrw
labels:
  clusterId: <kubernetes-cluster>
metrics:
  - {root: runai_allocated_gpu_count_per_gpu, type: gauge, unit: count, v: assumed}
  - {root: runai_allocated_gpu_count_per_pod, type: gauge, unit: count, v: assumed}
  - {root: runai_gpu_utilization_per_pod_per_gpu, type: gauge, unit: percent, v: assumed}
  - {root: runai_requested_gpus_per_workload, type: gauge, unit: count, v: assumed}
  - {root: runai_wait_time_seconds_per_workload, type: gauge, unit: seconds, v: assumed}
  - {root: runai_allocated_gpu_count_per_project, type: gauge, unit: count, v: assumed}
  - {root: runai_project_guaranteed_gpus, type: gauge, unit: count, v: assumed}
  - {root: runai_queue_info, type: gauge, unit: info, v: assumed}
```

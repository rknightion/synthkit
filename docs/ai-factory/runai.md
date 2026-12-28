---
kind: reference
reader: user
---

# Run:ai

Use `integrations.runai` to see which Kubernetes workloads hold GPUs and which
projects have demand above their quota. The
[complete fixture](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/runai-hgx.yaml)
pairs Run:ai v2.17 with [DCGM](dcgm.md) in Kubernetes mode on the same H100 HGX pool.

## Select a scheduler

Declare one `kind: runai` scheduler under `gpu_compute.schedulers` with one
Kubernetes pool. Each node needs eight H100 SXM GPUs, HGX module IDs and the
[validated driver and temperature envelope](gpu-constraints.md). Use driver
`595.91.07`. Give each project a department and whole-GPU quota. Workloads
can use the `training` or `inference` roles. Use fictional names because the
exporter exposes project, department, workload and pod names as labels.

```yaml
integrations:
  runai:
    gpu_schedulers: [scheduler-a]
    queues:
      - {project: research, cpu_quota: "128", memory_quota: "1024Gi"}
```

| Setting | Meaning |
| --- | --- |
| `gpu_schedulers` | Select exactly one scheduler. It owns the entire pool. |
| `queues[].project` | Give each selected project exactly one queue with the same name. |
| `queues[].cpu_quota` | Supply the displayed CPU limit as a string. |
| `queues[].memory_quota` | Supply the displayed memory limit as a string. |

GPU quota controls admission. CPU and memory limits supply labels only.
Each declared template contributes at most one active execution and two workload
series per tick. A new cycle creates a fresh execution ID. With the example
six-hour cycle, each template creates four IDs per day. Each held worker adds
one allocation series and one utilisation series per GPU. Queue labels change
when the effective quota changes.

## Find a workload's GPUs

For a known failure, set the query time to the last minute the workload ran.
Find its request and execution ID.

```promql
runai_requested_gpus_per_workload{clusterId="compute-cluster",workload_name="training-a"}
```

The fixture names pods after the scheduler, workload and worker followed by two
generated suffixes. Match the workload prefix in its namespace. This example
selects the exact worker and returns its node, pod UID and GPU count.

```promql
runai_allocated_gpu_count_per_pod{clusterId="compute-cluster",pod_namespace="research",pod_name=~"scheduler-a-training-a-worker-a-[0-9a-f]{10}-[0-9a-f]{5}"}
```

Use the same pod to list the individual GPU indices and their utilisation
percentages. Match `node`, `gpu`, `pod_namespace` and `pod_name` to DCGM's
`hostname`, `gpu`, `namespace` and `pod` to read each device UUID.

```promql
runai_gpu_utilization_per_pod_per_gpu{clusterId="compute-cluster",pod_namespace="research",pod_name=~"scheduler-a-training-a-worker-a-[0-9a-f]{10}-[0-9a-f]{5}"}
```

```promql
DCGM_FI_DEV_GPU_UTIL{namespace="research",pod=~"scheduler-a-training-a-worker-a-[0-9a-f]{10}-[0-9a-f]{5}"}
```

These queries rely on the fixture's naming convention. Run:ai publishes no
common workload and pod ID in these rows. Inspect samples at the same timestamp
to avoid matching an older allocation after release.

## Diagnose a queue

Compare requested GPUs with actual allocations. A positive difference includes
normal pending work and retries. Check the guarantee and wait time before
attributing it to quota.

```promql
sum by (clusterId, project) (runai_requested_gpus_per_workload)
  - on (clusterId, project) runai_allocated_gpu_count_per_project
```

At full intensity, `gpu_quota_exhaustion` on `project:scheduler-a/research`
drops `runai_project_guaranteed_gpus` to zero while demand persists and
`runai_wait_time_seconds_per_workload` rises. A `gpu_preemption_storm` on
`gpuworkload:scheduler-a/training-a` releases the allocation with the quota
unchanged. With `gpu_fallen_off_bus` on `gpu:hgx-node-0000/0`, the whole job
releases its GPUs, the affected device disappears from DCGM and the other
seven lose their pod labels. Recovery allows readmission during the run window.

The [signal contract](https://github.com/rknightion/synthkit/blob/main/signals/runai.md)
explains the wait calculation and restart limits. These metrics alone cannot
prove a failure reason. The integration emits no workload state metric,
scheduler logs or Kubernetes event reasons.

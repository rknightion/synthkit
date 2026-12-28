# Slurm controller signals

The `slurm` integration models the SchedMD Slurm 25.11.0 controller with
`MetricsType=metrics/openmetrics`. The native plugin exposes queue and node
state from the same controller that logs completions. The
[versioned guide](https://github.com/SchedMD/slurm/blob/slurm-25-11-0-1/doc/html/metrics.shtml)
defines the endpoints. The plugin's emitted names take precedence over examples.

## Remote Write gauges [slug: slurm]

Each row gives the complete family set for one endpoint in this profile. All
values are snapshot counts. Use the gauge directly, including for completed jobs.

| Endpoint and pinned plugin source | Families | Additional label |
| --- | --- | --- |
| [Nodes](https://github.com/SchedMD/slurm/blob/slurm-25-11-0-1/src/plugins/metrics/openmetrics/openmetrics.c#L404-L443) | `slurm_nodes`, `slurm_nodes_idle`, `slurm_nodes_alloc`, `slurm_nodes_mixed`, `slurm_nodes_drain` | None |
| [Jobs](https://github.com/SchedMD/slurm/blob/slurm-25-11-0-1/src/plugins/metrics/openmetrics/openmetrics.c#L444-L478) | `slurm_jobs`, `slurm_jobs_running`, `slurm_jobs_pending`, `slurm_jobs_failed`, `slurm_jobs_preempted`, `slurm_jobs_completed` | None |
| [Scheduler](https://github.com/SchedMD/slurm/blob/slurm-25-11-0-1/src/plugins/metrics/openmetrics/openmetrics.c#L661-L676) | `slurm_schedule_queue_len`, `slurm_sdiag_jobs_pending`, `slurm_sdiag_jobs_running` | None |
| [Partitions](https://github.com/SchedMD/slurm/blob/slurm-25-11-0-1/src/plugins/metrics/openmetrics/openmetrics.c#L480-L567) | `slurm_partitions` | None |
| [Partition jobs](https://github.com/SchedMD/slurm/blob/slurm-25-11-0-1/src/plugins/metrics/openmetrics/openmetrics.c#L480-L511) | `slurm_partition_jobs`, `slurm_partition_jobs_running`, `slurm_partition_jobs_pending` | `partition` |

[Prometheus target labels](https://github.com/prometheus/prometheus/blob/v3.5.0/docs/configuration/configuration.md#L2656-L2661)
are `job="slurmctld"` and `instance` set to the selected scheduler name by
synthetic relabelling. The integration has substrate scope. Each distinct project
partition adds three series, even without jobs. Projects with the same partition
share counts. No user, account, job ID, execution ID or blueprint label is emitted.

The model counts one job per workload in the shared allocation snapshot.
Every pending job is in the scheduling queue. A node with all GPUs held is
allocated and a partly held node is mixed. An unavailable GPU sets the node's
drain flag, which may overlap mixed. An idle node has no held or unavailable
GPUs. These are synthetic placement assumptions. CPU placement is outside the
model.

## Loki completions

The stream uses the same target identity through a static
[`job` label](https://github.com/grafana/loki/blob/v3.5.0/clients/cmd/promtail/promtail-local-config.yaml#L13-L18)
and a relabelled [`instance`](https://github.com/grafana/loki/blob/v3.5.0/docs/sources/send-data/promtail/configuration.md#L1515-L1526).
There is no structured metadata. Each observed completed workload produces
one message per completion minute, including at sub-minute scrape intervals.

```log
_job_complete: JobId=12345 done
```

The message comes from
[`_job_complete`](https://github.com/SchedMD/slurm/blob/slurm-25-11-0-1/src/slurmctld/job_mgr.c#L6050-L6279).
The [ordinary job formatter](https://github.com/SchedMD/slurm/blob/slurm-25-11-0-1/src/common/log.c#L759-L789)
prints a decimal ID. Synthkit maps the shared execution identity deterministically
into the [default local ID range](https://github.com/SchedMD/slurm/blob/slurm-25-11-0-1/doc/man/man5/slurm.conf.5#L2607-L2617).
The synthetic IDs can repeat and do not model a persistent controller sequence.
Job IDs appear only in the body. There is no DCGM HPC job mapping.

## Offline inventory

The [Slurm fixture](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/slurm.yaml)
selects `scheduler-a`. Expect 18 metric names and 21 series, with the partition
triplet for both `batch` and `debug`. A single observation can miss a completion.
The public runner test observes two separate cycles.

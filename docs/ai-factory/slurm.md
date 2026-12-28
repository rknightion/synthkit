---
kind: reference
reader: user
---

# Slurm scheduler telemetry

Use the `slurm` integration to see how a GPU scheduler handles queued work,
preemption and node drains. It emits Slurm 25.11 controller gauges and
completion logs without connecting to a cluster.

## Select a controller

Choose one [GPU fixture](fixture.md) scheduler with `kind: slurm`. Give each
project a nonblank `partition`. Projects can share a partition. The scheduler
already owns its pools, so leave other selectors out of the integration.

```yaml
integrations:
  slurm:
    gpu_schedulers: [scheduler-a]
```

The [complete example](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/slurm.yaml)
includes the scheduler, workers and node placements. Declaring a scheduler alone
leaves Slurm telemetry off.

## Read the queue

A quota reduction can move work from running to pending. A node drain can
fail the running job and release its GPUs. Once the fault clears, work still
in its running window can resume. Read the queue as a gauge.

```promql
slurm_schedule_queue_len{instance="scheduler-a"}
```

Search completion messages by controller. The `job` label identifies the
controller service. Job IDs stay in the message body, so a new execution
does not create a metric series or log stream.

```logql
{job="slurmctld", instance="scheduler-a"} |= "JobId="
```

The [signal contract](https://github.com/rknightion/synthkit/blob/main/signals/slurm.md)
defines the state counts and log format. The integration omits per-user and
per-account metrics and DCGM job mapping.

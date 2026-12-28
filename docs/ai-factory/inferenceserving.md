---
description: Join vLLM queue and throughput metrics to the GPUs serving each pod.
kind: guide
reader: operator
---

# Monitor vLLM inference pods

Use the [two-replica example](https://github.com/rknightion/synthkit/blob/main/e2e/fixtures/vllm-hgx.yaml)
to compare vLLM v0.30.0 queue times with [DCGM](dcgm.md) utilisation.
Both integrations read the same [GPU allocation](fixture.md) each minute.

## Bind the model to scheduled pods

Select a Kubernetes pool of eight-GPU H100 SXM HGX nodes with the captured
595.91.07 driver profile, usable framebuffer, correlated NVLink topology and
operating constraints. Declare one scheduler workload per replica with
`role: inference`, one worker, a namespace and container, and a positive
`demand.requests_per_second_at_full_utilization` per GPU.

```yaml
integrations:
  inference_serving:
    gpu_pools: [hgx-pool-a]
    served_model_name: sample-chat
  dcgm:
    gpu_pools: [hgx-pool-a]
    mode: kubernetes
    memory_temperature_offset_c: 7
```

Every selected inference pod serves the same model alias. In this example,
the 7 °C memory offset is a synthetic DCGM input. Each pod holds one GPU
at 75% utilisation. At four requests per second per fully utilised GPU,
expect three completed requests per second per pod.

## Check throughput and pressure

Compare `rate(vllm:request_success_total[5m])` and
`rate(vllm:generation_tokens_total[5m])` with `DCGM_FI_DEV_GPU_UTIL`.
Match on `namespace`, `pod` and `container`. Aggregate the GPU values per pod
first if a worker holds multiple GPUs.

Activate the example's `cache-full` scenario. The first replica reaches
`vllm:kv_cache_usage_perc = 1` and more requests wait. Watch mean queue
time in seconds per pod with this query.

```promql
rate(vllm:request_queue_time_seconds_sum[5m])
  / rate(vllm:request_queue_time_seconds_count[5m])
```

Clear the scenario and activate `replica-loss`. The first GPU falls off
the bus and the scheduler releases that replica. Its samples disappear
while the second replica continues. Clear the fault to resume sampling
when the scheduler holds the GPU again. Counters retain their previous
totals and exclude missed minutes. These are synthetic scenarios.
See the [signal contract](https://github.com/rknightion/synthkit/blob/main/signals/inferenceserving.md)
for metric sources and timing assumptions.

# vLLM serving on H100 HGX [slug: vllm-hgx]

The `inference_serving` construct models a Prometheus scrape of vLLM v0.30.0.
It covers the serving engine. [GenAI](genai.md) covers application and gateway
observations. The two emitters share no metric families.

## Source contract

The [logger](https://github.com/vllm-project/vllm/blob/v0.30.0/vllm/v1/metrics/loggers.py#L434-L527)
sets `model_name` from the served alias and `engine` from the engine index.
It defines the running and waiting request gauges and the KV cache fraction
(1 means full). This profile has one engine per replica. The
[PodMonitor relabelling rules](https://github.com/prometheus-operator/prometheus-operator/blob/v0.84.0/pkg/prometheus/promcfg.go#L1335-L1349)
supply the target labels `namespace`, `pod` and `container`. They join to
[DCGM](dcgm.md) in Kubernetes mode. Engine series omit GPU identities.

The [token and success counters](https://github.com/vllm-project/vllm/blob/v0.30.0/vllm/v1/metrics/loggers.py#L651-L670)
count generated tokens and completed requests. Only success carries
`finished_reason`. The fixture models [stop completions](https://github.com/vllm-project/vllm/blob/v0.30.0/vllm/v1/engine/__init__.py#L31-L63).
The [latency histograms](https://github.com/vllm-project/vllm/blob/v0.30.0/vllm/v1/metrics/loggers.py#L744-L788)
use [request latency bounds for queue time and first token bounds for TTFT](https://github.com/vllm-project/vllm/blob/v0.30.0/vllm/v1/metrics/buckets.py#L26-L75).
The [Python Prometheus client](https://github.com/prometheus/client_python/blob/v0.22.1/prometheus_client/metrics.py)
supplies `_total` for counters and `_bucket` (with `le`), `_sum` and
`_count` for classic histograms.

```yaml signals
family: vllm_hgx
scope: substrate
sink: promrw
labels:
  model_name: <served-model-name>
  engine: "0"
  namespace: <scheduled-namespace>
  pod: <scheduled-pod>
  container: <scheduled-container>
  finished_reason: <stop on request_success_total only>
metrics:
  - {root: "vllm:kv_cache_usage_perc", type: gauge, unit: ratio, v: ok}
  - {root: "vllm:num_requests_running", type: gauge, unit: requests, v: ok}
  - {root: "vllm:num_requests_waiting", type: gauge, unit: requests, v: ok}
  - {root: "vllm:request_success_total", type: counter, unit: requests, v: ok}
  - {root: "vllm:generation_tokens_total", type: counter, unit: tokens, v: ok}
  - {root: "vllm:request_queue_time_seconds", type: histogram, unit: seconds, v: ok}
  - {root: "vllm:time_to_first_token_seconds", type: histogram, unit: seconds, v: ok}
```

## Synthetic assumptions

One held minute contributes the workload's effective requests per second
times 60. Fractional requests carry forward. Each completion generates 64 tokens
and occupies a running slot for two seconds. Queue time starts at 10 ms plus
40 ms times demand utilisation. First token time includes another 50 ms of
prefill. Waiting requests approximate throughput times queue time.

The cache starts at 90% times demand utilisation. Cache pressure fills a
fraction of the remaining space and adds up to two seconds of queue time.
This represents contention within reserved memory. Losing a GPU releases
the workload through the shared scheduler. The missing scrape represents
replica loss. No vendor failure event is asserted.

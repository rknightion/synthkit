# OTel-native metric-form verdicts — per catalog kind

**Read this before adding an OTLP metrics lane to any construct or workload.** It records, for
every kind in the catalog, whether the thing being modelled has a real OTel-native metric form in
the world, or whether it only ever exists as a Prometheus scrape target that Alloy or a cloud
scraper converts.

This file asserts no emitted family and contains no `yaml signals` block. It is a gate on
`signals/otlp-metrics.md`, which is where an OTel-native family's contract is recorded once a lane
is actually built.

The admission study was performed on 2026-08-27 for SKT-0007.01 (source native OTLP metric forms).
Its **historical baseline** had 45 catalog packages, with only `web_service` declaring native OTLP
metrics. Those counts and implementation observations are not a current capability inventory.
Native lanes subsequently landed for `app`, `ai_agent` and several constructs. Use
[the native metric contract](otlp-metrics.md), current registrations and the generated blueprint
schema for implemented profiles; the dated vendor evidence below determines admission, not whether
a lane has shipped.

---

## The decision rule

A kind has a **real OTel-native metric form** only when some real producer emits its telemetry as
OTLP metrics under names and shapes that are **not** the Prometheus exposition names. That producer
is either an instrumented process (an OTel SDK, an eBPF agent with an OTLP exporter, a proxy with an
OpenTelemetry stats sink) or a collector receiver that talks to the upstream API directly and builds
OTel metrics from it (`k8sclusterreceiver`, `hostmetricsreceiver`, `awscloudwatchreceiver`).

A kind is **Prometheus-scrape-only** when the sole route to OTLP is
`prometheusreceiver` / `otelcol.receiver.prometheus` wrapping a `/metrics` scrape. That path
preserves the Prometheus names exactly: it is a transport change, not an OTel-native form. Building
an OTLP lane for such a kind would emit a shape no real deployment produces, which
[`AGENTS.md`](../AGENTS.md) forbids outright.

**Never decide this from the construct's name.** Decide it from the producer the construct models —
which is recorded in each kind's `Registration()` `Doc` string and its `signals/<area>.md` family.

> A "has a real OTel-native form" verdict is **not** permission to re-emit the construct's existing
> promrw families over OTLP. For the CloudWatch, Azure, GCP, Kubernetes and host groups the
> OTel-native form is a **different metric namespace**, so an OTLP lane means sourcing a second name
> catalogue with its own provenance — not switching the transport under the names already in
> `signals/`.

---

## Verdicts

Legend: **OTEL-NATIVE** = has a real OTel-native metric form · **SCRAPE-ONLY** = Prometheus scrape
target only, must NOT gain an OTLP metrics lane · **UNRESOLVED** = evidence not obtained, see the
`cantfind.md` SK row.

| Kind | Package | Verdict | Evidence | Date |
|---|---|---|---|---|
| `bcm` | `construct/bcm` | SCRAPE-ONLY | The [Mission Control 2.3.1 configuration](https://docs.nvidia.com/mission-control/docs/2.3.1/nmc-software-installation-guide/nmc-observability-stack-configuration.md) defines a Prometheus scrape of CMDaemon on `/exporter`. The [selected series](bcm.md) retain the exporter's names. | 2026-12-28 |
| `runai` | `construct/runai` | **UNRESOLVED** | The [v2.17 inventory](runai.md) establishes published names and dimensions. It leaves native OTLP support unverified. Keep this scheduler profile on remote write pending SK-136. | 2026-12-28 |
| `spectrumx` | `construct/spectrumx` | OTEL-NATIVE | [Cumulus Linux 5.16](https://docs.nvidia.com/networking-ethernet-software/cumulus-linux-516/Monitoring-and-Troubleshooting/Open-Telemetry-Export/) publishes native OTLP gauge payloads. The [fabric contract](fabric.md) defines the NetQ projection. | 2026-12-28 |
| `slurm` | `construct/slurm` | SCRAPE-ONLY | The selected [Slurm 25.11 OpenMetrics plugin](https://github.com/SchedMD/slurm/blob/slurm-25-11-0-1/src/plugins/metrics/openmetrics/openmetrics.c) exposes controller gauges for scraping. [Completion events](slurm.md) use a separate log path. | 2026-12-28 |
| `dcgm` | `construct/dcgm` | SCRAPE-ONLY | The modeled producer is NVIDIA dcgm-exporter 4.8.4, whose [pinned project contract](https://github.com/NVIDIA/dcgm-exporter/blob/fafd151148052628061a80450b4ee037a5fa0c3c/AGENTS.md) specifies Prometheus text output and whose selected CSV fields are verified by the H100 capture. Scrape-to-OTLP conversion is transport, not a native form for this exporter profile. This verdict makes no claim about other GPU metric producers. | 2026-10-15 |
| `redfish` | `construct/redfish` | SCRAPE-ONLY | The [SAPCC collector](https://github.com/sapcc/redfish-exporter/blob/cec3d798521034113c5305b26d8cbf177555f33b/collector.py) supplies Prometheus metric families. Separate iDRAC syslog events provide no native metric form. | 2026-12-28 |
| `vast` | `construct/vast` | SCRAPE-ONLY | The [external VAST 4.2 to 4.4 exporter](https://github.com/vast-data/vast-exporter/blob/ee0f604a425fbd37d1062909ce804f826717ea43/vast_exporter.py) creates Prometheus families. No native OTLP contract is admitted. | 2026-12-28 |
| `graph2otel` | `construct/graph2otel` | OTEL-NATIVE | The pinned [graph2otel provider](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/provider.go) sends native OTLP metrics and the [signal catalogue](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/spec/signal-catalog.json) distinguishes native names from their Prometheus projections. | 2026-12-03 |
| `datadog_receiver` | `construct/datadogreceiver` | OTEL-NATIVE | The committed 2026-09-08 Datadog Agent to Alloy native egress capture establishes receiver OTLP envelopes. The selectable Kubernetes subset and boundaries are in `signals/otlp-metrics.md`. | 2026-09-08 |
| `k8s_cluster` | `construct/k8scluster` | OTEL-NATIVE | `k8sclusterreceiver/metadata.yaml` defines `k8s.pod.phase`, `k8s.deployment.available`, `k8s.container.cpu_limit`, `k8s.statefulset.ready_pods` … as OTel instruments built from the API server, not from KSM text; `kubeletstatsreceiver` supplies the container/pod/node CPU + memory groups (`k8s.container.cpu.node.utilization`, `k8s.pod.memory.node.utilization`, node/pod/container metric groups). Vendor docs via ctx7 `/open-telemetry/opentelemetry-collector-contrib`. | 2026-08-27 |
| `host` | `construct/host` | OTEL-NATIVE | `hostmetricsreceiver` scrapers emit `system.cpu.time` (8 Linux `state` values), `system.memory.usage`, `system.filesystem.usage`, `system.network.io`/`.packets`/`.errors`/`.dropped`/`.connections` — OTel names, not `node_exporter` names. Vendor docs via ctx7 `/open-telemetry/opentelemetry-collector-contrib`. | 2026-08-27 |
| `web_service` | `workload/webservice` | OTEL-NATIVE — **built** | `signals/otlp-metrics.md`, live-validated 2026-06-18: `http.server.request.duration`, `http.server.active_requests`. This was the only implemented native lane at the original study baseline; it is no longer the only one. | 2026-06-18 |
| `app` | `workload/app` | OTEL-NATIVE | The modelled producer is an instrumented service graph. `signals/genai.md` records the `app` LangGraph backend as an **app-emitted OTel** producer captured live 2026-06-16; its custom DSL instruments are SDK instruments, so their OTLP form is the same names the blueprint declares. | 2026-06-16 |
| `ai_agent` | `workload/aiagent` | OTEL-NATIVE | `signals/genai.md` states outright that the `gen_ai_client_*` promrw families are the **OTLP→Prom translation** of gen_ai semconv instruments (`.`→`_`, unit `s`→`_seconds`, annotation units dropped), validated 2026-06-15 against `open-telemetry/semantic-conventions` and live-captured. The OTel-native names are therefore already known. | 2026-06-15 |
| `beyla_agent` | `construct/beylaagent` | OTEL-NATIVE | `grafana/beyla` `configure/internal-metrics-reporter.md`: the internal metrics reporter's `exporter` setting takes `disabled` \| `prometheus` \| `otel`; `otel` ships Beyla's own internal metrics over OTLP via `otel_metrics_export`. At the original study baseline the construct modeled only the `prometheus` branch (`/internal/metrics`); its native lane has since landed. Vendor docs via ctx7 `/grafana/beyla`. | 2026-08-27 |
| `envoy_gateway` | `construct/envoygateway` | OTEL-NATIVE | `gateway.envoyproxy.io/docs/tasks/observability/proxy-metric` and `…/gateway-observability`: both the `EnvoyProxy` data plane and the `EnvoyGateway` control plane accept `telemetry.metrics.sinks: [{type: OpenTelemetry, openTelemetry: {host, port, protocol: grpc}}]`, and `telemetry.metrics.prometheus.disable: true` turns the scrape endpoint off entirely — so an OTLP-only deployment is a supported, documented configuration. Vendor docs via ctx7 `/websites/gateway_envoyproxy_io`. | 2026-08-27 |
| `cw_infra` | `construct/cwinfra` | OTEL-NATIVE (different namespace) | `awscloudwatchreceiver/README.md`: "All metrics collected by the receiver follow the CloudWatch Metric Streams OpenTelemetry 1.0.0 format. The metric name is structured as `amazonaws.com/{Namespace}/{MetricName}`", resource attrs `cloud.provider=aws`, `cloud.region`, datapoint attrs `Namespace`/`MetricName`/`Dimensions`. Vendor docs via ctx7 `/open-telemetry/opentelemetry-collector-contrib`. | 2026-08-27 |
| `ec2` | `construct/ec2` | OTEL-NATIVE (different namespace) | As `cw_infra` — CloudWatch-sourced, `amazonaws.com/AWS/EC2/{MetricName}`. | 2026-08-27 |
| `rds` | `construct/rds` | OTEL-NATIVE (different namespace) | As `cw_infra` — CloudWatch-sourced. | 2026-08-27 |
| `docdb` | `construct/docdb` | OTEL-NATIVE (different namespace) | As `cw_infra` — CloudWatch-sourced. | 2026-08-27 |
| `neptune` | `construct/neptune` | OTEL-NATIVE (different namespace) | As `cw_infra` — CloudWatch-sourced. | 2026-08-27 |
| `elasticache` | `construct/elasticache` | OTEL-NATIVE (different namespace) | As `cw_infra` — CloudWatch-sourced. | 2026-08-27 |
| `aoss` | `construct/aoss` | OTEL-NATIVE (different namespace) | As `cw_infra` — CloudWatch-sourced. | 2026-08-27 |
| `mwaa` | `construct/mwaa` | OTEL-NATIVE (different namespace) | As `cw_infra` — CloudWatch-sourced. | 2026-08-27 |
| `glue` | `construct/glue` | OTEL-NATIVE (different namespace) | As `cw_infra` — CloudWatch-sourced (namespace `Glue`, no `AWS/` prefix). | 2026-08-27 |
| `bedrock` | `construct/bedrock` | OTEL-NATIVE (different namespace) | As `cw_infra` — CloudWatch-sourced. | 2026-08-27 |
| `agentcore` | `construct/agentcore` | OTEL-NATIVE (different namespace) | As `cw_infra` — CloudWatch-sourced. | 2026-08-27 |
| `lambda` | `construct/lambda` | OTEL-NATIVE source form; **consumer RW-only** | As `cw_infra`, AWS Metric Streams has a distinct native form. Initial FunctionName consumer rejects OTLP. Historical profile-only units and withheld ESM fields do not establish complete native admission; see `cw.md` emitted/source separation. | 2026-10-23 |
| `sqs` | `construct/sqs` | OTEL-NATIVE source form; **consumer RW-only** | CloudWatch Metric Streams source form and documented units/dimensions do not install native export. Initial ordinary-queue consumer rejects OTLP; no aliases or fair/info projection. | 2026-10-23 |
| `dynamodb` | `construct/dynamodb` | OTEL-NATIVE source form; **consumer RW-only** | CloudWatch Metric Streams source form and documented alternative dimensions/units do not install native export. Initial provisioned-table consumer rejects OTLP. | 2026-10-23 |
| `redshift` | `construct/redshift` | OTEL-NATIVE source form; **consumer RW-only** | CloudWatch Metric Streams uses a distinct native namespace. Selected cluster/QueueName snapshots and I/O latency implement remote-write only; Build rejects OTLP. Source-positive alternatives and units install no aliases or native-runtime admission. | 2026-10-23 |
| `cloudwatch_logs` | `construct/cloudwatchlogs` | OTEL-NATIVE source form; **consumer RW-only** | CloudWatch Metric Streams source form is distinct from the Prometheus form. The selected LogGroupName intake consumer rejects OTLP. None/Bytes source units and P36 evidence do not establish native envelopes or delivery admission. | 2026-10-23 |
| `scheduler` | `construct/scheduler` | OTEL-NATIVE source form; **consumer RW-only** | As `cw_infra`, CloudWatch Metric Streams has a distinct native form for `AWS/Scheduler`. The fixed-rate schedule consumer rejects OTLP; its account/ScheduleGroup profiles were captured in remote-write terms only. | 2026-10-24 |
| `csp_azure` | `construct/cspazure` | OTEL-NATIVE (different namespace) | `azuremonitorreceiver/README.md` states that all scraped metric names are prefixed with exact string `azure_`; `documentation.md` lists resource attributes `azuremonitor.subscription`, `azuremonitor.subscription_id`, `azuremonitor.tenant_id`. The source-backed lane records 119 resource-family entries and 103 unique receiver names, with Azure metric-definition units and dimensions carried on the native points. Vendor docs via ctx7 `/open-telemetry/opentelemetry-collector-contrib`; full family contract is in `signals/cspazure.md [slug: cspazure-otlp-receiver]`. | 2026-09-06 |
| `csp_gcp` | `construct/cspgcp` | OTEL-NATIVE (different namespace) | `googlecloudmonitoringreceiver` source at collector-contrib `v0.160.0`: the OTLP metric name is the Cloud Monitoring metric type verbatim (`compute.googleapis.com/instance/cpu/utilization`), unit and description pass through, datapoint attributes are the metric labels unprefixed, resource carries `gcp.resource_type` plus bare MonitoredResource/user/system labels, scope is empty; GAUGE→Gauge, CUMULATIVE→monotonic cumulative Sum, DELTA→delta non-monotonic Sum, DELTA DISTRIBUTION→delta explicit-bounds Histogram, other DISTRIBUTION kinds dropped. Distinct from the `stackdriver_*` scrape form. Full contract with `file:line` in `cantfind.md` SK-88 and `signals/cspgcp.md [slug: cspgcp-otlp-receiver]`. | 2026-09-06 |
| `alloy_health` | `construct/alloyhealth` | SCRAPE-ONLY | `grafana/alloy` `reference/http/_index.md` + `collect/metamonitoring.md`: Alloy exposes its internal metrics **only** in Prometheus exposition format on `/metrics`; the documented meta-monitoring route is `prometheus.exporter.self` → `prometheus.scrape` → optionally `otelcol.receiver.prometheus` for OTLP conversion. The `otelcol_*` families are therefore Prometheus-named at the source. Vendor docs via ctx7 `/grafana/alloy`. | 2026-08-27 |
| `fleet_management` | `construct/fleetmgmt` | SCRAPE-ONLY | Models an Alloy collector roster's self-metrics; same producer and same Prometheus-only exposition as `alloy_health`. `signals/fm.md` families `fm_fleet`/`fm_alloy_health`/`fm_content_sentinel`. | 2026-08-27 |
| `argocd` | `construct/argocd` | SCRAPE-ONLY | Argo CD controllers expose `controller_runtime_*`/`workqueue_*`/`rest_client_*` families. `sigs.k8s.io/controller-runtime` `pkg/metrics/server` serves one thing: a `/metrics` HTTP endpoint (`defaultMetricsEndpoint = "/metrics"`, `DefaultBindAddress = ":8080"`) backed by a Prometheus registry. There is no OTLP metric export in controller-runtime. Vendor docs via ctx7 `/kubernetes-sigs/controller-runtime`. | 2026-08-27 |
| `cert_manager` | `construct/certmanager` | SCRAPE-ONLY | controller-runtime `/metrics` only — as `argocd`. `signals/k8s-addons.md` family `certmanager`. | 2026-08-27 |
| `gpu_operator` | `construct/gpuoperator` | SCRAPE-ONLY | The [NVIDIA v26.7.3 controller registry](https://github.com/NVIDIA/gpu-operator/blob/v26.7.3/controllers/operator_metrics.go) registers both modelled gauges with the controller runtime Prometheus registry. The Kubernetes operand and resource series belong to the KSM scrape. | 2026-12-28 |
| `inference_serving` | `construct/inferenceserving` | SCRAPE-ONLY | The [vLLM v0.30.0 logger](https://github.com/vllm-project/vllm/blob/v0.30.0/vllm/v1/metrics/loggers.py#L434-L788) registers these series with the Prometheus client. | 2026-12-28 |
| `cluster_autoscaler` | `construct/clusterautoscaler` | SCRAPE-ONLY | client_golang `/metrics` only — as `argocd`. `signals/k8s-addons.md` family `cluster_autoscaler`. | 2026-08-27 |
| `karpenter` | `construct/karpenter` | SCRAPE-ONLY | `karpenter_*` + `controller_runtime_*` + `go_*`/`process_*` — controller-runtime `/metrics` only, as `argocd`. `signals/k8s-addons.md` family `karpenter`. | 2026-08-27 |
| `load_balancer_controller` | `construct/lbc` | SCRAPE-ONLY | `awslbc_*`/`aws_api_*`/`controller_runtime_*`/`workqueue_*`/`rest_client_*` — controller-runtime `/metrics` only. `signals/k8s-addons.md` family `aws_load_balancer_controller`. | 2026-08-27 |
| `external_dns` | `construct/extdns` | SCRAPE-ONLY | `external_dns_controller_*`/`registry_*`/`source_*`/`build_info` — client_golang `/metrics` only. `signals/k8s-addons.md` family `external_dns`. | 2026-08-27 |
| `ebs_csi` | `construct/ebscsi` | SCRAPE-ONLY | `aws_ebs_csi_*` — client_golang `/metrics` only. `signals/k8s-addons.md` family `aws_ebs_csi`. | 2026-08-27 |
| `vpc_cni` | `construct/vpccni` | SCRAPE-ONLY | `awscni_*` — client_golang `/metrics` only. `signals/k8s-addons.md` family `awscni`. | 2026-08-27 |
| `core_dns` | `construct/coredns` | SCRAPE-ONLY | CoreDNS emits metrics only through its `prometheus` plugin's scrape endpoint; its OpenTelemetry surface is the `trace` plugin (traces), not metrics. `signals/k8s-addons.md` family `coredns`. | 2026-08-27 |
| `etcd` | `construct/etcd` | SCRAPE-ONLY | etcd exposes `/metrics` in Prometheus exposition format; its OpenTelemetry integration is gRPC tracing, not metrics. `signals/k8s-addons.md` family `etcd`. | 2026-08-27 |
| `ksm_ingress` | `construct/ksmingress` | SCRAPE-ONLY | `kube_ingress_*` comes from kube-state-metrics' Prometheus endpoint. `k8sclusterreceiver/metadata.yaml` — the OTel-native equivalent for cluster objects — defines **no** ingress metric at all (its `k8s.service.*` entries cover Services, not Ingresses), so there is no OTel-native form to emit. Vendor docs via ctx7 `/open-telemetry/opentelemetry-collector-contrib`. | 2026-08-27 |
| `dbo11y_mysql` | `construct/dbo11ymysql` | SCRAPE-ONLY | The modelled producer is Grafana's Database Observability Alloy component. Its families (`database_observability_*`, `mysql_global_status_*`, `mysql_perf_schema_*`) are product- and `mysqld_exporter`-coined Prometheus names with no OTel semconv counterpart. `signals/dbo11y.md` family `dbo11y_mysql`, `sink: promrw`. Note: `mysqlreceiver` produces `mysql.*` OTel names — that is a **different product surface** and would be a new construct, not an OTLP lane here. | 2026-08-27 |
| `dbo11y_postgres` | `construct/dbo11ypg` | SCRAPE-ONLY | As `dbo11y_mysql`: `database_observability_*`/`pg_*`/`pg_stat_statements_*` are product- and `postgres_exporter`-coined Prometheus names. `signals/dbo11y.md` family `dbo11y_postgres`. `postgresqlreceiver`'s `postgresql.*` is a different surface. | 2026-08-27 |
| `synthetic_monitoring` | `construct/sm` | SCRAPE-ONLY | Grafana Synthetic Monitoring probes publish `probe_*`/`sm_*` Prometheus series into the stack; no OTLP metric egress is modelled or documented for the probe pipeline. `signals/sm.md` families `sm_checks`/`sm_logs`. Residual uncertainty recorded as SK-90. | 2026-08-27 |
| `cloudflare` | `construct/cloudflare` | SCRAPE-ONLY | The modelled producer is the `lablabs` Cloudflare exporter — a Prometheus exporter polling Cloudflare's GraphQL analytics API. Prometheus exposition is its only output. `signals/cloudflare.md`. | 2026-08-27 |
| `snowflake` | `construct/snowflake` | SCRAPE-ONLY | The modelled producer is `prometheus.exporter.snowflake` (27 gauges derived from `ACCOUNT_USAGE`) — a Prometheus exporter by construction, and collector-contrib has no Snowflake metrics receiver. `signals/snowflake.md`. | 2026-08-27 |
| `solace` | `construct/solace` | SCRAPE-ONLY | The modelled producer is the community `solace_prometheus_exporter` (pinned `v1.21.0`), a Prometheus exporter that polls the broker's SEMP API and serves `/metrics` — a Prometheus scrape target by construction. `signals/solace.md`. | 2026-10-22 |
| `langsmith_platform` | `construct/langsmithplatform` | SCRAPE-ONLY | Models a self-hosted LangSmith `/metrics` scrape of standard `process_*`/`python_*`/ClickHouse/redis/pg/nginx exporter families — all Prometheus exposition. `signals/langsmith.md`. | 2026-08-27 |
| `langsmith_eval` | `construct/langsmitheval` | SCRAPE-ONLY | Models an **API poller**: the LangSmith feedback API is polled and projected into `langsmith_eval_*` gauges. The poller is the producer and it is a Prometheus exporter; the upstream API is not a telemetry emitter at all. `signals/langsmith.md`. | 2026-08-27 |
| `portkey_poller` | `construct/portkeypoller` | SCRAPE-ONLY | As `langsmith_eval`: Portkey's Analytics API is polled and projected into `portkey_api_*` windowed-aggregate gauges plus `poller_*` self-telemetry. `signals/portkey.md`. | 2026-08-27 |
| `qualification_pipeline` | `construct/qualificationpipeline` | SCRAPE-ONLY | `gitlab_ci_pipeline_*` comes from the GitLab CI pipelines Prometheus exporter; GitLab's own OpenTelemetry support for CI/CD is trace export, not metrics. The coined `qualification_*` suite is synthkit-side and has no OTel form. `signals/qualification.md`. | 2026-08-27 |
| `snmp_exporter` | `construct/snmpexporter` | SCRAPE-ONLY | [snmp_exporter v0.30.1](https://github.com/prometheus/snmp_exporter/blob/v0.30.1/README.md) exposes a Prometheus scrape endpoint. The target report comes from Prometheus. | 2026-12-27 |
| `network_topology` | `construct/nettopo` | SCRAPE-ONLY | Mirrors a specific external SNMP topology exporter (`~/repos/network-topology-exporter`, the source of truth for this construct) whose only output is a Prometheus `/metrics` endpoint. `signals/nettopo.md`. Contrib's `snmpreceiver` exists but does not produce this exporter's families, so emitting one under this kind would fabricate. | 2026-08-27 |
| `k8s_profiling` | `construct/k8sprofiling` | SCRAPE-ONLY (n/a) | Declares `core.PyroscopeProfiles` and no metrics signal class whatsoever — there is nothing for an OTLP **metrics** lane to carry. Out of scope for SKT-0007 by construction. Measured from `Signals()` 2026-08-27. | 2026-08-27 |
| `portkey_gateway` | `construct/portkeygateway` | **UNRESOLVED** | The construct models a `/metrics` scrape of the Portkey LLM gateway (`portkey_*` custom metrics + a `node_*` runtime subset). Whether Portkey's gateway can also export those same counters as OTLP instruments — and under what names — was not established from vendor documentation. Do not build a lane until SK-84 resolves. | 2026-08-27 |

---

## Counts

| Verdict | Kinds |
|---|---|
| OTEL-NATIVE | 29 (19 have a different namespace: 17 CloudWatch kinds + `csp_azure` + `csp_gcp`; all six captured-service consumers remain RW-only) |
| SCRAPE-ONLY — must NOT gain an OTLP metrics lane | 33 (including `k8s_profiling`, which has no metrics class at all) |
| UNRESOLVED | 2 (`portkey_gateway`, `runai`) |
| **Total** | **64** |

The original 2026-08-27 study found one built OTEL-NATIVE kind (`web_service`). That historical implementation count is not a current inventory; the receiver promotion adds one native kind to the verdict table.

---

## Priority

Ordered by how much of a normal deployment the kind covers, and by how much of the OTel-side name
catalogue is already known.

1. **`k8s_cluster` — the base blueprint surface.** Every k8s blueprint carries it, including
   `blueprints/k8s-minimal.yaml`, whose whole estate is one cluster with
   `k8s_monitoring.features.cluster_metrics: true`. Nothing else can be emitted OTel-native
   end to end until this exists.
2. **`app` and `ai_agent`.** Highest confidence and lowest risk: `signals/genai.md` already records
   the `gen_ai_client_*` families as pre-mangled OTLP names, so the OTel-side spelling is derivable
   from a file already in the repo rather than from a new capture.
3. **`host`.** Second substrate; `hostmetricsreceiver` `system.*` names are stable and documented.
4. **`beyla_agent` and `envoy_gateway`.** Small, self-contained, each a single documented config
   switch in the real product.
5. **CloudWatch native profiles.** The original study covered 11 kinds. The six later
   captured-service consumers (`lambda`, `sqs`, `dynamodb`, `redshift`, `cloudwatch_logs`, `scheduler`) remain
   remote-write only. A shared
   source naming law (`amazonaws.com/{Namespace}/{MetricName}`) does not establish complete unit,
   resource/enrichment or runtime admission for every profile; native lanes are admitted separately.
6. **`csp_azure` and `csp_gcp`.** Lowest priority. Both name shapes are now established (SK-88): an
   emitter lane takes per-family kind, unit and labels from the vendor metric list, never from the
   Prometheus scrape form.

Independently of the waves, a guard is owed: an `internal/archtest` assertion that no kind marked
SCRAPE-ONLY above declares `core.OTLPMetrics`. That is what keeps this file load-bearing rather than
advisory.

---

## Open items

See [`cantfind.md`](../cantfind.md) for the evidence needed to resolve these items.

- **SK-136** — Does the Run:ai v2.17 scheduler expose native OTLP instruments?
- **SK-84** — Does `portkey_gateway` support OTLP metric export?
- **SK-85** — `k8s_cluster`: the `kubeletstatsreceiver` **default-enabled** metric name set.
- **SK-86** — `beyla_agent`: the OTLP instrument names under `internal_metrics.exporter: otel`.
- **SK-87** — `envoy_gateway`: the metric names on the OpenTelemetry sink.
- **SK-88 RESOLVED 2026-09-06** — `csp_azure` documented shape is exact `azure_` prefix plus resource
  attributes `azuremonitor.subscription`, `azuremonitor.subscription_id`, `azuremonitor.tenant_id`;
  `csp_gcp` receiver source (collector-contrib `v0.160.0`) reproduces the Cloud Monitoring metric type
  verbatim as the OTLP name with `gcp.resource_type` and bare resource labels, empty scope.
- **SK-89** — CloudWatch group: how an OTLP gateway normalises `amazonaws.com/{Namespace}/{Name}`
  into a queryable Prometheus name.
- **SK-90** — `synthetic_monitoring`: whether the Grafana SM probe pipeline has any OTLP metric
  egress. Verdict recorded as SCRAPE-ONLY on the documented Prometheus-publish path.

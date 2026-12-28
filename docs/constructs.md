---
title: Constructs & Workloads
description: Catalogue of every construct kind and workload that synthkit can model, grouped by technology area.
kind: reference
reader: user
---

# Constructs & Workloads

synthkit's catalog is a collection of isolated construct and workload modules. Each construct is a separate Go package under `internal/construct/<kind>/`; workloads live under `internal/workload/<kind>/`. Neither constructs nor workloads import each other or the blueprint package. `internal/archtest` enforces this isolation.

## Construct granularity principle

A construct boundary is drawn at the **smallest unit that is independently declarable in a blueprint AND carries a distinct shared identity or cross-construct join** — not at the delivery pipeline.

- **Distinct fixture + distinct declaration + distinct join → separate construct**, sharing a mechanic library. `ec2`, `rds`, and `elasticache` are separate because each hangs off its own fixture type (`fixture.Node`, `fixture.DB`, `fixture.Cache`) and joins to other constructs through that identity.
- **Same pipeline + same identity + declared together → one construct with config-gated sub-families.** `cw_infra` bundles ALB/NLB/EBS/NAT/EKS/S3/Firehose off one cloud identity, each family gated by a per-family switch. `k8s_cluster` gates OpenCost/Kepler/Alloy via `k8s_monitoring` config.
- **Engine/type variants of one resource → a config discriminator, not a new kind.** RDS Postgres vs Aurora Postgres share the `rds` construct; the engine selects the CloudWatch family variant.

For the emission switch that controls which constructs a declaration fans into, see [emission-switches.md](emission-switches.md).

## Kubernetes

Constructs in this group are **substrate-scoped** — they carry no `blueprint` label. The cluster name disambiguates across blueprints.

| Kind | Description | Signal area |
|---|---|---|
| `k8s_cluster` | Core k8s-monitoring substrate: kube-state-metrics, node-exporter, cAdvisor, kubelet. Gates OpenCost/Kepler and the Alloy collector via `k8s_monitoring` config. | [k8s](signal-areas.md) |
| `k8s_profiling` | Pyroscope-based continuous profiling substrate for workloads running in the cluster. | [profiles](signal-areas.md) |
| `ksm_ingress` | KSM ingress metrics (`kube_ingress_*`) with cluster disambiguation. | [k8s](signal-areas.md) |
| `etcd` | etcd cluster health and Raft metrics. | [k8s-addons](signal-areas.md) |

### Kubernetes add-ons

Add-ons are declared under `cluster.addons` in the blueprint. Each is substrate-scoped. The signal area lists the available metrics and logs.

| Kind | Description | Signal area |
|---|---|---|
| `argocd` | Argo CD controller and application metrics. | [k8s-addons](signal-areas.md) |
| `cert_manager` | cert-manager certificate lifecycle metrics. | [k8s-addons](signal-areas.md) |
| `cluster_autoscaler` | Cluster Autoscaler node scaling and utilization metrics. | [k8s-addons](signal-areas.md) |
| `core_dns` | CoreDNS request and cache metrics. | [k8s-addons](signal-areas.md) |
| `ebs_csi` | AWS EBS CSI driver metrics (volume attach, provision, I/O). | [k8s-addons](signal-areas.md) |
| `envoy_gateway` | Envoy Gateway proxy metrics (upstream/downstream request rates, latency). | [k8s-addons](signal-areas.md) |
| `external_dns` | ExternalDNS DNS sync and registry metrics. | [k8s-addons](signal-areas.md) |
| [`gpu_operator`](ai-factory/fixture.md#gpu-operator) | NVIDIA GPU Operator gauges, operand pods and whole GPU resources. | [k8s-addons](signal-areas.md) |
| `karpenter` | Karpenter node provisioner metrics (node lifecycle, disruption, scheduling). | [k8s-addons](signal-areas.md) |
| `load_balancer_controller` | AWS Load Balancer Controller metrics. | [k8s-addons](signal-areas.md) |
| `vpc_cni` | AWS VPC CNI IP allocation metrics. | [k8s-addons](signal-areas.md) |

### Alloy health

| Kind | Description | Signal area |
|---|---|---|
| `alloy_health` | Grafana Alloy / agent health and pipeline metrics. | [fm](signal-areas.md) |

## AWS infrastructure (CloudWatch)

These constructs are **blueprint-scoped** (they carry the `blueprint` selector label). They use `internal/cw` for the five-stat CloudWatch expansion (`_sum/_average/_maximum/_minimum/_sample_count`).

| Kind | Description | Signal area | Blueprint declaration |
|---|---|---|---|
| `ec2` | EC2 instance CloudWatch metrics (`aws_ec2_*`). Shares `fixture.Node` identity with the k8s cluster. | [cw](signal-areas.md) | Gated by `cluster.observability.cloudwatch` |
| `cw_infra` | CloudWatch infrastructure families: ALB, NLB, EBS, NAT Gateway, EKS control plane, S3, Kinesis Firehose. Each family is independently gated. | [cw](signal-areas.md) | `cloud.cloudwatch.*` switches |

## AWS databases and cache

| Kind | Description | Signal area | Blueprint declaration |
|---|---|---|---|
| `rds` | RDS CloudWatch metrics (`aws_rds_*`). Shares `fixture.DB` with dbo11y constructs. Supports Postgres, MySQL, Aurora variants. | [cw](signal-areas.md) | `databases[].observability.cloudwatch` |
| `elasticache` | ElastiCache CloudWatch metrics (`aws_elasticache_*`). | [cw](signal-areas.md) | `caches[].observability.cloudwatch` |
| `docdb` | Amazon DocumentDB CloudWatch metrics (`aws_docdb_*`). | [cw](signal-areas.md) | `databases[].engine: documentdb` |
| `neptune` | Amazon Neptune CloudWatch metrics (`aws_neptune_*`). | [cw](signal-areas.md) | `databases[].engine: neptune` |
| `aoss` | Amazon OpenSearch Serverless (AOSS) CloudWatch metrics. | [cw](signal-areas.md) | `integrations: aoss` |

### AWS managed services

| Kind | Description | Signal area |
|---|---|---|
| `glue` | AWS Glue job CloudWatch metrics. | [cw](signal-areas.md) |
| `mwaa` | Amazon Managed Workflows for Apache Airflow CloudWatch metrics. | [cw](signal-areas.md) |
| `lambda` | 11 FunctionName/account metric bases via remote-write. Optional [invocation logs](#lambda-invocation-logs) via Loki. | [cw](signal-areas.md) |
| `sqs` | Nine ordinary queue bases; optional `cloud.sqs.queues`. Remote-write only. | [cw](signal-areas.md) |
| `dynamodb` | 15 provisioned table/account bases; optional `cloud.dynamodb.tables`. Remote-write only. | [cw](signal-areas.md) |
| `redshift` | Ten provisioned-cluster/queue/latency bases; optional `cloud.redshift.clusters`. Remote-write only. | [cw](signal-areas.md) |
| `cloudwatch_logs` | Two uncompressed intake bases and four optional independent Lambda delivery-observation bases; `cloud.cloudwatch_logs.log_groups`. Remote-write only. | [cw](signal-areas.md) |
| `scheduler` | EventBridge Scheduler invocation attempts per schedule group and account for fixed-rate schedules, plus opt-in target error and dropped counts; `cloud.scheduler.schedules`. Remote-write only. | [cw](signal-areas.md) |

The five captured-service consumers have conservative one-declaration-per-blueprint/account/
region/kind admission. See [authoring and explicit model assumptions](blueprints.md#captured-cloudwatch-consumers)
and the [canonical emitted subset](https://github.com/rknightion/synthkit/blob/main/signals/cw.md#initial-captured-service-emitters-slug-cw-captured-emitted).
ESM/fair/info families remain withheld. Redshift user-query/NodeID/managed-storage expansions and
Logs by-data-source and other delivery selectors/profiles are withheld. Optional group-owned
`subscription_filters` use literal Lambda/P21 only and four required independent period values;
bytes are already compressed. No compression, retry/loss, intake relationship, pipeline or
cross-service join is inferred.

#### Lambda invocation logs

Add `logs` to a function under `cloud.lambda.functions` to emit START, END and REPORT
lines to Loki for each invocation. Omit the block to keep metrics alone.

```yaml
- name: order-handler
  invocations_per_min: 30
  duration_ms: 15.75
  logs:
    memory_size_mb: 256
    max_memory_used_mb: 87
```

Declare both memory values in whole MB. Allocate 128 to 10,240 MB and set usage between
1 MB and the allocation. The same values apply to every warm invocation. Throttled requests
and dropped async events produce no lines.

Each Lambda declaration shares a **45,000 line budget per minute** across its logged
functions. Loading fails if the peak can exceed 15,000 invocations. The check rounds up
each traffic source separately and allows for the full 100× volume control with
`load: business`. For a function bound to a concurrency resource, the check uses all slots
at the shortest possible hold, including fast failures. This can rule out logging on
a large resource even with little demand.

See the [lambda-promtail label and line contract](https://github.com/rknightion/synthkit/blob/main/signals/logs.md#lambda-invocation-logs-slug-logs-lambda)
for the fields and their relationship to CloudWatch metrics.

#### Declared pipelines

A batch pipeline is declared once, under the environment's `cloud.pipelines:`, and drives every
construct that executes or orchestrates one of its stages from one deterministic run timeline (the
shared `internal/pipelinerun` mechanic). It adds no metric names of its own: each construct maps the
timeline onto its existing CloudWatch families.

```yaml
cloud:
  mwaa: { environments: [etl-airflow] }
  glue: { jobs: [] }
  pipelines:
    - name: orders_daily
      environment: etl-airflow    # the MWAA environment orchestrating it; omit if none
      every: 24h                  # cadence, 1m to 168h
      offset: 2h                  # trigger phase inside every; omit for a seed-derived phase
      stages:
        - { name: extract,   service: glue,    resource: orders-extract,   duration: 12m }
        - { name: transform, service: glue,    resource: orders-transform, duration: 20m }
        - { name: publish,   service: airflow,                             duration: 2m }
```

- Pipeline names are **unique across the whole blueprint**, including different environments
  and pipelines with disjoint stage names. The loader rejects repeats with both owning environment
  names; rename the pipeline declaration, not its CloudWatch dimensions. Pipeline and stage names
  match `[a-z0-9_-]+`; the canonical incident target remains `<pipeline>.<stage>`. Environment names
  are not delimiter-restricted, so they are not concatenated into stage targets.
- Run `k` triggers at `k × every + offset`, anchored on the Unix epoch. Each stage takes its
  `duration` with a ±15% per-run jitter. The resolver supplies the same environment-scoped seed
  (`<blueprint>:<environment>`) to Glue and MWAA; phase, duration and failure draws additionally
  include the pipeline name. Named identity, not declaration order, determines the timeline.
  Existing single-environment targets and nonpipeline output are unchanged.
- `glue`: every glue-stage `resource` is emitted as a job (added to `jobs`). Its run-time
  aggregates and executor gauges follow the stage's execution time in each window and read zero
  between runs. Jobs that are not stages keep their usual values.
- `mwaa`: for the environment named by `environment`, `queued_tasks` and `running_tasks` (both
  namespaces) count the pipeline's waiting and executing stages, and
  `aws_mwaa_approximate_age_of_oldest_task` is the oldest wait. The environment must be listed in
  `mwaa.environments`. Declared pipelines also supply sparse `AmazonMWAA` DAG outcome
  timers: `aws_amazonmwaa_dagduration_success_*` and `aws_amazonmwaa_dagduration_failed_*`
  carry `dimension_DAG=<pipeline-name>`. Their five statistics describe actual
  trigger-to-terminal durations in **milliseconds**, including waits, with sample count
  equal to matching completions. `aws_amazonmwaa_task_instance_failures_*` aggregates
  failed stages across the environment with literal `dimension_DAG=All` and
  `dimension_Task=All`; it does not invent per-task failure dimensions. No matching
  outcome means no observation (all five series absent), even after an earlier nonempty
  window. Remote-write and native OTLP share this behavior. Environments without a
  pipeline retain their old output. See the MWAA contract in the
  [CloudWatch signal catalogue](https://github.com/rknightion/synthkit/blob/main/signals/cw.md).
- A glue stage needs a `cloud.glue` block and an `environment` needs a `cloud.mwaa` block; the
  loader rejects either missing.
- `lambda`, `sqs` and `redshift` stages are accepted and take part in the timeline, but have no
  emitting pipeline adapters. The independent `cloud.lambda` and `cloud.sqs` consumers do not
  consume that timeline; positive Redshift source observations do not install a consumer.
- Stages are failure targets: see [Incidents](incidents.md#pipeline_stage-axis).

## Database Observability (dbo11y)

Substrate-scoped. Shares `fixture.DB` identity with the corresponding CloudWatch construct.

| Kind | Description | Signal area | Blueprint declaration |
|---|---|---|---|
| `dbo11y_postgres` | Grafana Database Observability for PostgreSQL — query digests, connection pool, replication. | [dbo11y](signal-areas.md) | `databases[].observability.dbo11y: true` |
| `dbo11y_mysql` | Grafana Database Observability for MySQL. | [dbo11y](signal-areas.md) | `databases[].observability.dbo11y: true` |

Both accept the database declaration's optional `resource:` binding to a `dependency` or `pool`,
with the CloudWatch lane still required. Independently compiled causal models use the same master
clock; no shared mutable construct state or special scheduler is involved. The trailing-minute mean
latency scales statement-seconds increments and existing synthetic query/wait durations in both
metric and log output. Pool mean busy connections match the CloudWatch connection reading;
dependency-only bindings keep baseline connections. This does not attribute acquisition wait to a
server Lock/IO category or invent SQL errors. MySQL running threads and server maximum connections
remain baseline. Bound instances ignore legacy database-axis modes; unbound output is unchanged.
See [database bindings](blueprints.md#the-emission-switch) and
[bound incidents](incidents.md#bound-constructs). DocumentDB/Neptune dbo11y remains unsupported.

## CSP: Azure and GCP

Both are substrate-scoped. Sub-families are gated by `sub_signals: [...]` in the integration declaration (empty/omitted = all emit).

| Kind | Description | Signal area |
|---|---|---|
| `csp_azure` | Grafana CSP Azure integration: VMs, App Service, SQL, Storage, Cosmos DB, Functions, and more. | [cspazure](signal-areas.md) |
| `csp_gcp` | Grafana CSP GCP integration: Compute, Cloud SQL, Cloud Storage, Pub/Sub, Cloud Run, BigTable. | [cspgcp](signal-areas.md) |

## AI & LLM

The vLLM integration uses substrate scope. See the signal area for each other construct's scope. gen_ai metrics go via `sink/promrw` final names; spans via the hand-encoded OTLP seam. The OTel metrics SDK ban applies.

| Kind | Description | Signal area | Blueprint declaration |
|---|---|---|---|
| [`inference_serving`](ai-factory/inferenceserving.md) | vLLM v0.30.0 metrics for scheduled H100 HGX pods. | [inferenceserving](signal-areas.md) | `integrations: inference_serving` |
| `bedrock` | Amazon Bedrock CloudWatch model invocation metrics (`aws_bedrock_*`). | [bedrock](signal-areas.md) | `integrations: bedrock` |
| `agentcore` | AWS Bedrock AgentCore CloudWatch metrics and Loki logs. | [agentcore](signal-areas.md) | `integrations: agentcore` |
| `portkey_gateway` | Portkey AI gateway: request/token/cost metrics scraped from the Portkey API. | [portkey](signal-areas.md) | `integrations: portkey_gateway` |
| `portkey_poller` | Portkey native scrape metrics (the separate Portkey Prometheus exporter path). | [portkey](signal-areas.md) | `integrations: portkey_poller` |
| `langsmith_eval` | LangSmith evaluation metrics: scores, pass rates, latency by evaluator. | [langsmith](signal-areas.md) | `integrations: langsmith_eval` |
| `langsmith_platform` | LangSmith platform-level metrics: run volumes, latency, token counts. | [langsmith](signal-areas.md) | `integrations: langsmith_platform` |
| `snowflake` | Snowflake Cortex usage and query metrics via the Snowflake Grafana integration. | [snowflake](signal-areas.md) | `integrations: snowflake` |
| `qualification_pipeline` | AI qualification pipeline metrics (model evaluation + selection flow). | [qualification](signal-areas.md) | `integrations: qualification_pipeline` |

## AI Factory infrastructure

These integrations use substrate scope. Select the fixture inventory described in each guide.

| Kind | Description | Blueprint declaration |
|---|---|---|
| [`bcm`](ai-factory/bcm.md) | CMDaemon device and rack telemetry, with optional forwarded alerts. | `integrations: bcm` |
| [`redfish`](ai-factory/redfish.md) | Server health, power and iDRAC events. | `integrations: redfish` |
| [`runai`](ai-factory/runai.md) | Project queues and GPU ownership. | `integrations: runai` |
| [`slurm`](ai-factory/slurm.md) | Scheduler gauges and completion logs. | `integrations: slurm` |
| [`vast`](ai-factory/vast.md) | External VAST exporter metrics. | `integrations: vast` |

## Network

| Kind | Description | Signal area | Blueprint declaration |
|---|---|---|---|
| `snmp_exporter` | Target health, IF-MIB traffic and errors, and InfraPower rack metering. | [SNMP exporter](ai-factory/snmpexporter.md) | `integrations: snmp_exporter` |
| `network_topology` | SNMP topology exporter metrics: device inventory, discovered edges, walker health and federation metrics. Mirrors the external `network-topology-exporter` signal contract. | [nettopo](signal-areas.md) | `integrations: network_topology` |

## Hosts

| Kind | Description | Signal area | Blueprint declaration |
|---|---|---|---|
| `host` | Bare-metal or VM host metrics (node_exporter-style) for non-k8s hosts. | [host](signal-areas.md) | `hosts:` |

## Integrations and Grafana products

These constructs model external systems Grafana Cloud ingests, or Grafana Cloud products you have enabled.

| Kind | Description | Signal area | Blueprint section |
|---|---|---|---|
| `cloudflare` | Cloudflare zone metrics via the Grafana Cloudflare integration (blueprint-scoped). | [cloudflare](signal-areas.md) | `integrations: cloudflare` |
| `beyla_agent` | Grafana Beyla eBPF instrumentation — application RED metrics without SDK instrumentation. | [beyla](signal-areas.md) | `integrations: beyla` |
| `synthetic_monitoring` | Grafana Synthetic Monitoring check data: probe results, latency, reachability. | [sm](signal-areas.md) | `features: synthetic_monitoring` |
| `fleet_management` | Grafana Fleet Management collector registration and health. | [fm](signal-areas.md) | `features: fleet_management` |

### graph2otel Teams

Declare one fictional tenant under `integrations.graph2otel`. Its enabled families share the
same users, sites and voice inventory. Opt in with each family's `enabled` switch; omission or
`false` leaves that family off. Select only the groups you need:

- **Calls:** `teams_calls` for call records, `teams_call_metrics` for call metrics, `teams_pstn`
  for phone call reports and `teams_voiceapps` for voice apps. Turning off call records does not
  turn off metrics or the other call projections.
- **Inventory and reports:** `teams_phone` for phone inventory, `teams_network` for network
  topology and gateways, `m365_teams` for Teams census and usage, and `m365_health` for service
  health. Phone inventory requires `voice` but does not generate call traffic on its own.
- **Collector and process telemetry:** `selfobs_collectors` is per tenant and independent of
  business signals. Registered collectors can be present before a simulated poll completes.
  To emit graph2otel process metrics, which have no tenant label, designate **one** declaration
  in the selected set with `selfobs_exporter.enabled: true`. This switch does not turn on collector
  health. Duplicate process owners are rejected. A sole tenant is not elected automatically, and
  this does not coordinate independent synthkit processes.

The declaration switches above select families individually. The console groups configured
calls and voice output under one control; Teams Phone inventory has its own control. See the
[Graph2otel area switch](control-plane.md#pause-a-graph2otel-area) for what pauses and which
fresh observations can be published when the exporter applies the change back to on.

For H264S screen sharing, the model adjusts `video_frame_rate` for the sender's connection,
transport, platform and site. Healthy streams remain above 1 frame per second; a site incident
can reduce the rate below that threshold.

Client endpoints can report `bad` or `excellent` feedback. The model assumes a prompt after one
in ten calls, a 20% response rate among prompted endpoints and 10% negative responses; service
and PSTN endpoints provide no feedback. For one in ten revised calls, audio packet counts arrive
in the second version. This can change call health from `unclassified` to `good` or `poor`. The
[call metrics contract](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-teams-call-metrics.md)
explains how ratings and health transitions are counted without recounting earlier observations.

Use synthetic tenant identities, reserved example domains and private or documentation subnets.
Name sites and trunks explicitly when binding them. `tenant.sites[].phone_count` reserves fictional
numbers. Omit `phone_pool` to keep the UK range at any site. An explicit pool must match the site's
country. Sites draw from the same tenant pool in declaration order, independently of the other pools.

| `phone_pool` | Fictional range | Tenant capacity |
| --- | --- | --- |
| `GB` | [Ofcom no-area numbers](https://www.ofcom.org.uk/phones-and-broadband/phone-numbers/numbers-for-drama) | 1,000 |
| `DE` | [Bundesnetzagentur Frankfurt numbers](https://www.bundesnetzagentur.de/DE/Fachthemen/Telekommunikation/Nummerierung/DramaNumbers/artikel.html) | 1,000 |
| `US` | [NANPA fictional numbers](https://www.nanpa.com/numbering/555-line-numbers) in the New York 212 area | 100 |

Do not enter real phone numbers. `voice.numbers` selects existing
reservations by exact `site` name and one-based integer `slot`. Set `route` to `calling_plan`
(Calling Plan), `operator_connect` (Operator Connect) or `direct_routing` (Direct Routing).
Only an assigned Direct Routing number needs a declared trunk at its site. Assign at
most one owner: `subscriber` is a one-based user in that site's roster; `app` is a declared
attendant or queue key at that site. Attendant menus list queue keys. Queue agents use their own
exact `site` and one-based `user` selector; roster membership does not assign a number. Recheck
selectors after changing sites, reservations or census size.

A reservation, trunk or queue alone does not route traffic. Unassigned numbers stay idle.
Assigning a number makes it eligible for calls but does not create call demand. With no
`teams_call_workload` block, the call model retains employee-only demand. A supplied block uses
literal values: omitted scalars are zero, not defaults. Set `employee_starts_per_seat_busy_hour`
and `offered_inbound_per_busy_hour` (per tenant) separately. Set both shares between 0 and 1:
`service_inbound_share` divides inbound demand between assigned app and subscriber numbers;
`employee_outbound_share` applies to employee starts by subscribers with assigned numbers.
Positive inbound demand needs assigned numbers for each class it uses. Base rates on the scenario,
not on trying to fill every family in a single tick.

The [global enterprise blueprint](https://github.com/rknightion/synthkit/blob/main/blueprints/graph2otel-global-enterprise.yaml) splits 36 offered
calls per busy hour equally across three attendants. Each site's local clock shapes its share.
The UK uses Calling Plan. Germany and the US use their regional Direct Routing trunks.
Each attendant transfers to its own two-agent consumer care queue. APAC has employee calls only.

This inventory-only example reserves a staff line and a spare. The empty workload block sets
zero demand even if you later enable a call family for the same blueprint.

```yaml
name: teams-phone-preview
label: teams-phone-preview
environments: [{name: demo}]
integrations:
  graph2otel:
    tenant:
      domain: phones.example.com
      user_count: 1 # One fictional staff member to demonstrate one assignment.
      sites:
        - name: Office
          country: GB
          time_zone: Europe/London
          phone_count: 2 # One assigned line and one unassigned spare.
      trunks: [] # No Direct Routing in this example.
    voice:
      numbers:
        - {site: Office, slot: 1, route: calling_plan, subscriber: 1}
    teams_call_workload: {}
    teams_phone: {enabled: true}
```

This is synthetic authoring, not configuration of a real tenant. Use a build that includes Teams
voice authoring. Run `-validate` for the exact selection, then preview with `DRY_RUN=true` in an
isolated working directory with separate `BLUEPRINT_DATA_DIR` and `CONFIG_SNAPSHOT_PATH`. A
one-shot `-once -dump` starts the state-owning path; never share its state with a running emitter.
For a running synthkit process, read [`GET /control/inventory`](control-plane.md#endpoint-reference)
instead of starting a second writer. Offline admission and inventory show configuration and local
output only, not delivery or dashboard coverage.

### graph2otel Entra sign-ins and Graph activity

Set `integrations.graph2otel.entra_signin.enabled: true` for a fictional tenant to emit a passive
synthetic model of sign-ins and Graph activity. Omit the switch or set it to `false` to leave the
family off. This does not connect to Graph or Blob storage. See the [sign-in and Graph activity signal contract](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-entra-signin.md)
for supported routes, clock and wire types, and coverage limits.

### graph2otel directory, devices and security

Each family under `integrations.graph2otel` is independently enabled with `enabled: true`.
These are synthetic projections of a shared fictional tenant, not connections to Microsoft
services. They emit native OTLP metrics and logs; individual records depend on the family and
its collection schedule. The signal contracts list the emitted names, attributes and limits.

| Setting | Coverage and signal contract |
| --- | --- |
| `entra_risk` | [Risk detections and alerts](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-entra-risk.md) |
| `entra_directory` | [Directory inventory](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-entra-directory.md) |
| `entra_apps` | [Applications and credentials](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-entra-apps.md) |
| `entra_policy` | [Access and authentication policies](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-entra-policy.md) |
| `entra_governance` | [Roles and governance](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-entra-governance.md) |
| `intune_devices` | [Devices and compliance](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-intune-devices.md) |
| `intune_config` | [Configuration and apps](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-intune-config.md) |
| `intune_updates` | [Updates and Autopilot](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-intune-updates.md) |
| `intune_analytics` | [Endpoint analytics](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-intune-analytics.md) |
| `intune_platform` | [Intune platform](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-intune-platform.md) |
| `m365_audit` | [Unified audit](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-m365-audit.md) |
| `exchange_config` | [Exchange configuration and mailbox posture](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-exchange-config.md) |
| `exchange_trace` | [Exchange message trace](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-exchange-trace.md) |
| `defender_device_activity` | [Defender device activity](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-defender-device-activity.md) |
| `defender_device_state` | [Defender device state](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-defender-device-state.md) |
| `defender_office` | [Defender for Office](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-defender-office.md) |
| `defender_tvm` | [Defender vulnerability management](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-defender-tvm.md) |
| `mdca` | [Defender for Cloud Apps](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-mdca.md) |

`device_count` selects one fictional endpoint for each of the first users in census order. It must
be between zero and the smaller of the user count and 50000. When omitted with an Intune or
Defender device family enabled, it defaults to one endpoint per user; zero selects none. Intune and Defender use the same roster but
retain their product-specific device identifiers. Exchange message trace and Defender for Office
also share synthetic mail episodes when both are enabled.

For `m365_audit`, `transport` selects `audit_query` (the default) or `o365_activity`. Audit Query
polls every `30m` with a `1h` publication lag; Office 365 Activity polls every `10m`
with a `5m` lag. `activity_general: true` adds Teams records and `activity_directory: true`
adds directory audit records. Both options require `transport: o365_activity`; otherwise loading
fails. Audit and Exchange configuration are independently enabled.

### graph2otel Purview

Set `integrations.graph2otel.purview.enabled: true` to emit synthetic Purview data for the
shared tenant. Omit it or set it to `false` to leave the family off. Five collectors poll on the
first tick and then hourly, emitting inventory logs at each poll and retaining the last gauge
values between polls. The model includes DLP policies and rules, eDiscovery cases and case
health, retention labels and event types, and sensitivity labels. A tenant with no users has an
empty inventory. See the [Purview signal contract](https://github.com/rknightion/synthkit/blob/main/signals/graph2otel-purview.md)
for the emitted metrics, logs and their attributes.

## Workloads

Workloads mint request-correlated telemetry. They share the blueprint's ledger for end-to-end correlation IDs. Both workload kinds may coexist in one blueprint.

| Kind | When to use | Description |
|---|---|---|
| `web_service` | A single service | Emits RED metrics, traces (browser → backend → DB hops), optional RUM/Faro beacons, optional gen_ai hops. The simple, common case. |
| `app` | A multi-service graph | A declared graph of typed service nodes (`services:`), each emitting its own custom metrics/logs/spans via the telemetry DSL. One ledger mint drives one correlated trace across the whole graph. Use when you need per-service incident targeting, per-service scaling, or custom metric families per node. |

The `app` workload's telemetry DSL supports typed nodes (`frontend/web/grpc/worker/job/stream/gateway/db/cache/llm/agent/tool/workflow/retrieval`), `ValueModel` one-of value generators (`const`, `enum`, `int_range`, `float_range`, `normal`, `shape`, `ref`), and reusable `Profile` bundles from the catalog in `internal/telemetryspec/profiles`.

For workload configuration and the telemetry DSL reference, see [workloads.md](workloads.md).

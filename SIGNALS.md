# synthkit signal catalogue (data contract) — index

**Purpose.** This is the *frozen seam* between synthkit's construct/workload catalog and Grafana
Cloud. Every metric name/type, trace span/attribute, and log stream/field synthkit emits is the
exact contract recorded in the per-area files under [`signals/`](./signals/). It is reproduced
byte-exact from a proven private generator (the "predecessor"): synthkit emits the **real**
metric/label/field spellings of the technology each construct models, never invented names.
Anything still unverified lives in [`cantfind.md`](./cantfind.md) — it is NEVER asserted as fact.

> **Accuracy is the whole point.** If a real integration emits a value as a per-period *gauge*, the
> construct emits a gauge; if a CloudWatch namespace dimensions a metric only one way, the construct
> does not invent a per-app dimension. Where reality is "you can't get X", the synthetic data
> reproduces the *absence* so the dashboards teach the real constraint.

Read [ARCHITECTURE.md](./ARCHITECTURE.md) (frozen seams, §5 scoping, §7 invariants I1–I33) and
[AGENTS.md](./AGENTS.md) first. Mechanics (remote_write, hand-encoded OTLP, the two-cadence
scheduler, the ledger) are documented there and not repeated here.

---

## How to use this contract

The catalogue lives in [`signals/`](./signals/): cross-cutting rules in
[`signals/00-canon.md`](./signals/00-canon.md), one file per area below. **Each family has prose
(provenance + ⚠ traps) PLUS a fenced ` ```yaml signals ` block** — the machine-readable subset
(names, types, units, labels, verification). Read the prose for nuance; read the block for the
exact emitted contract.

- **Working on a construct?** Open the area file and jump to the family by its literal slug token,
  e.g. grep `[slug: cw-rds]` in [`signals/cw.md`](./signals/cw.md). Slugs are stable and never
  renumber; cite them from code as `signals/<area>.md [slug: <slug>]` (NOT a numeric `§N`).
- **`yaml signals` block schema:** `family` (series prefix), `scope` (blueprint|substrate),
  `sink` (promrw|loki|otlp|faro), `stats` (CW 5-stat expansion; omitted otherwise), `labels` (a
  key→value/shape **map** — `job` is just one label, not metadata), `metrics` (per-metric
  `{root,type,unit,v,note}`). Logs blocks use `stream_labels`/`structured_metadata`/`body_fields`;
  traces use `span_attributes`/`resource_attributes`/`correlation_fields`. The `v:` verification
  legend (`ok`=✅ / `assumed`=Ⓐ / `trap`=⚠) is defined in
  [`signals/00-canon.md`](./signals/00-canon.md). An absent dimension/label is **omitted** from the
  map (never `""`/`NA`).
- **Default and opt-in blocks.** A block fenced exactly ` ```yaml signals ` is the
  **default-emission** contract: every base the declaration can emit from its ordinary
  traffic and resource fields (a base that needs a nonzero rate, such as a conditional-failure or
  stream rate, stays here). Its name sets are pinned by tests and stay unchanged when an opt-in
  base is added. A base that the declaration never emits unless a dedicated opt-in field switches
  it on (such as a throttle or failure-injection field) goes in a separate block fenced
  ` ```yaml signals opt-in `,
  with the same schema plus two required keys: `opt_in` (the enabling blueprint field, spelled as in
  [`BLUEPRINT-SCHEMA.md`](./BLUEPRINT-SCHEMA.md) and prefixed by its declaration, e.g.
  `cloud.dynamodb.tables[].operations[].throttled_requests_per_second`) and `source` (provenance:
  the capture slug or vendor page). Each `metrics` root is one concrete name; `profiles` must name
  `dimension_profiles` keys. An opt-in name never also appears in a default block, and any other
  fence tag is rejected. The checker (`internal/conformance`, run by `just test`; the
  `signals-conformance` recipe applies the same parser to a dump) runs the engine once with each
  `opt_in` field set and once without it: every declared name and profile must be emitted when
  set, and none when unset. A new opt-in block therefore also needs an engine fixture entry in
  `internal/conformance/optin_test.go`.
- **Discovered a real signal via any pathway** (live capture, exporter/agent inspection,
  metric-stream output, vendor docs)? This catalogue is meant to GROW. Add/adjust the family's
  `yaml signals` block + prose in the right area file, resolve the matching `cantfind.md` SK-N
  (move it out of cantfind into the area file), and verify with the inventory diff:
  `DRY_RUN=true go run ./cmd/synthkit -once -dump`. Correct the synth to match observed reality,
  never the reverse.
- **NEVER invent a metric/label/value.** Source it from the area file (or the predecessor → vendor docs
  via `ctx7`); otherwise add a PENDING SK-N to [`cantfind.md`](./cantfind.md) and flag it.

## Global canon — [`signals/00-canon.md`](./signals/00-canon.md)

Cross-cutting rules that span ALL families (area files reference these by slug, never restate them):
`[slug: push-topology]` · `[slug: blueprint-label]` · `[slug: scoping]` · `[slug: env-label-keys]`
· `[slug: request-correlation]` · `[slug: cardinality]` · `[slug: content-strip]` · `[slug: shape-rules]`
· `[slug: cardinality-budget]`.

## Area index

| Area file | What it covers | Scope | Sink(s) | Family slugs |
|---|---|---|---|---|
| [`signals/cw.md`](./signals/cw.md) | AWS CloudWatch emitted families (51 RW-only captured-service bases: Lambda/SQS/DynamoDB plus ten Redshift/two Logs intake/four optional Lambda-delivery observations; plus three opt-in DynamoDB throttle bases and the EventBridge Scheduler family with two opt-in failure bases, plus ten optional Redshift bases and 25 optional remote-write Glue bases, each opt-in set in a `yaml signals opt-in` block) + separate positive-only source contracts (no new native admission) | blueprint | promrw; verified native aliases: otlp | `cw-naming` (LAW), `cw-captured-emitted`, `cw-lambda-emitted`, `cw-sqs-emitted`, `cw-dynamodb-emitted`, `cw-redshift-emitted`, `cw-logs-emitted`, `cw-scheduler`, `cw-captured`, `cw-lambda`, `cw-sqs`, `cw-dynamodb`, `cw-redshift`, `cw-logs`, `cw-glue-captured`, `cw-throttle-capture`, `cw-alb`, `cw-nlb`, `cw-ec2`, `cw-ebs`, `cw-natgw`, `cw-s3`, `cw-eks`, `cw-firehose`, `cw-rds`, `cw-elasticache`, `cw-mwaa`, `cw-docdb`, `cw-neptune`, `cw-aoss`, `cw-glue`, `cw-privatelink`, `cw-metric-stream-otlp` |
| [`signals/k8s.md`](./signals/k8s.md) | k8s-monitoring substrate (KSM, node-exporter, cAdvisor, kubelet, conformance, events) + addon pod correlation | substrate | promrw (+ loki events) | `k8s-label-types`, `k8s-ksm`, `k8s-node-exporter`, `k8s-cadvisor`, `k8s-kubelet`, `k8s-conformance`, `k8s-events`, `k8s-addon-pod-correlation` |
| [`signals/k8s-addons.md`](./signals/k8s-addons.md) | k8s add-on controllers | substrate | promrw | `k8s-lbc`, `k8s-externaldns`, `k8s-coredns`, `k8s-vpc-cni`, `k8s-cert-manager`, `k8s-cluster-autoscaler`, `k8s-ebs-csi`, `k8s-ksm-ingress`, `k8s-karpenter`, `k8s-argocd`, `k8s-envoy-gateway` |
| [`signals/dbo11y.md`](./signals/dbo11y.md) | Database Observability (MySQL, Postgres) | substrate | promrw + loki | `dbo11y-identity`, `dbo11y-shared-labels`, `dbo11ymysql`, `dbo11ymysql-logs`, `dbo11ypg`, `dbo11ypg-logs` |
| [`signals/cspazure.md`](./signals/cspazure.md) | CSP Azure (dual-path: serverless scraper vs azure_exporter) | substrate | promrw | `cspazure` + per-service: `cspazure-compute`, `cspazure-sql`, `cspazure-postgres`, `cspazure-storage`, `cspazure-lb`, `cspazure-appgw`, `cspazure-frontdoor`, `cspazure-vnet`, `cspazure-eventhubs`, `cspazure-servicebus`, `cspazure-logs` |
| [`signals/cspgcp.md`](./signals/cspgcp.md) | CSP GCP | substrate | promrw | `cspgcp` + per-service: `cspgcp-compute`, `cspgcp-cloudsql`, `cspgcp-alloydb`, `cspgcp-storage`, `cspgcp-networking`, `cspgcp-loadbalancing`, `cspgcp-pubsub`, `cspgcp-cloudrun`, `cspgcp-bigtable` |
| [`signals/cloudflare.md`](./signals/cloudflare.md) | Cloudflare zone + tunnel | blueprint | promrw | `cloudflare-zone`, `cloudflare-tunnel` |
| [`signals/apm.md`](./signals/apm.md) | APM span-metrics / service-graph | blueprint | promrw | `apm-calls`, `apm-latency`, `apm-size`, `apm-service-graph`, `apm-service-graph-latency`, `apm-target-info` |
| [`signals/traces.md`](./signals/traces.md) | Traces (v1 span tree → OTLP → Tempo) | blueprint | otlp | `traces-span-tree`, `traces-resource-attrs`, `traces-correlation`, `traces-timing` |
| [`signals/logs.md`](./signals/logs.md) | Logs, Faro/RUM, user-actions, browser spans, k8s-addon logs | blueprint + substrate | loki / faro / otlp | `logs-app`, `logs-sm`, `logs-dbo11y-csp`, `logs-faro-rum`, `logs-user-actions`, `logs-browser-spans`, `logs-derived-cloud`, `logs-k8s-addons`, `logs-syslog` |
| [`signals/bcm.md`](./signals/bcm.md) | CMDaemon device, load, process, alert, liquid leak and scrape health gauges | substrate | promrw | `bcm` |
| [`signals/nvlink.md`](./signals/nvlink.md) | BCM NetQ inventory and health counts for complete GB200 NVL72 racks and optional forwarded alerts | substrate | promrw + loki | `nvlink` |
| [`signals/fabric.md`](./signals/fabric.md) | Spectrum-X Cumulus 5.16 gauges, NetQ 5.3 selection and switch syslog | substrate | otlp, loki | spectrumx |
| [`signals/dcgm.md`](./signals/dcgm.md) | Pinned H100 HGX DCGM stock/DCP/fault profiles, clocks, event windows and health | substrate | promrw | dcgm-h100 |
| [`signals/redfish.md`](./signals/redfish.md) | SAPCC exporter chassis health, power, firmware and iDRAC events | substrate | promrw / loki | `redfish` |
| [`signals/runai.md`](./signals/runai.md) | Run:ai v2.17 project queues, workload waits and GPU ownership | substrate | promrw | runai |
| [`signals/vast.md`](./signals/vast.md) | External VAST 4.2 to 4.4 exporter, physical health, capacity, quota and latency | substrate | promrw | vast-storage |
| [`signals/inferenceserving.md`](./signals/inferenceserving.md) | vLLM serving engine throughput, cache and queue times on H100 HGX pods | substrate | promrw | vllm-hgx |
| [`signals/slurm.md`](./signals/slurm.md) | Slurm 25.11 controller gauges and completion logs | substrate | promrw + loki | `slurm` |
| [`signals/sm.md`](./signals/sm.md) | Synthetic Monitoring (fake SM checks) | substrate | promrw + loki | `sm-checks`, `sm-logs` |
| [`signals/fm.md`](./signals/fm.md) | Fleet Management + Alloy meta-health + optional gateway pool + content sentinel | substrate | promrw | `fm-fleet`, `fm-alloy-health`, `fm-content-sentinel`, `fm-syslog-health`, `fm-gateway` |
| [`signals/genai.md`](./signals/genai.md) | gen_ai semconv attrs + `gen_ai_client_*`/`gen_ai_server_*` metrics (workload-emitted) | blueprint | promrw + otlp | `genai-spans`, `genai-metrics` |
| [`signals/genai-models.md`](./signals/genai-models.md) | Per-model LLM catalogue (IDs, families, cost in/out per 1M tokens, VolumeWeight) — mirror of `internal/genai/models.go`; all four platforms (bedrock / azure-openai / openai / vertex-ai) | — | — | `genai-models`, `genai-models-bedrock`, `genai-models-azure-openai`, `genai-models-openai`, `genai-models-vertex` |
| [`signals/runtime-node.md`](./signals/runtime-node.md) | Node.js prom-client default metrics | blueprint | promrw | `runtime-node` |
| [`signals/portkey.md`](./signals/portkey.md) | Portkey LLM gateway (scrape) + Analytics poller + export log + derived rules | substrate | promrw + loki | `portkey-gateway`, `portkey-poller`, `portkey-logs`, `portkey-derived` |
| [`signals/bedrock.md`](./signals/bedrock.md) | AWS Bedrock CloudWatch (`AWS/Bedrock` + `/Agents` + `/Guardrails`) + invocation log | blueprint | promrw + loki | `bedrock-core`, `bedrock-agents`, `bedrock-guardrails`, `bedrock-logs` |
| [`signals/agentcore.md`](./signals/agentcore.md) | AWS Bedrock-AgentCore CloudWatch (invocation-class + resource-usage) + logs | blueprint | promrw + loki | `agentcore-invocation`, `agentcore-resource-usage`, `agentcore-logs` |
| [`signals/langsmith.md`](./signals/langsmith.md) | LangSmith platform self-metrics (scrape) + eval poll-gauges + runs log | substrate | promrw + loki | `langsmith-platform`, `langsmith-eval`, `langsmith-runs` |
| [`signals/snowflake.md`](./signals/snowflake.md) | Snowflake `prometheus.exporter.snowflake` (27 gauges) | substrate | promrw | `snowflake` |
| [`signals/solace.md`](./signals/solace.md) | Solace community SEMP/Prometheus exporter (queue, VPN and broker telemetry) | substrate | promrw | `solace-identity`, `solace-targets`, `solace-queue`, `solace-vpn`, `solace-system`, `solace-up` |
| [`signals/snmpexporter.md`](./signals/snmpexporter.md) | Prometheus SNMP target and module health, IF-MIB interfaces and InfraPower PDU metering | substrate | promrw | `snmp-target`, `snmp-walk`, `snmp-if`, `snmp-pdu` |
| [`signals/nettopo.md`](./signals/nettopo.md) | Network topology exporter (SNMP-based; device inventory, reconciled edges, change/conflict events, discovery health, freshness, self-obs; gated: session-pool, federation hub/spoke, OTLP-push) | substrate | promrw + loki | `nettopo-identity`, `nettopo-inventory`, `nettopo-edges`, `nettopo-changes`, `nettopo-discovery-health`, `nettopo-freshness`, `nettopo-self-obs`, `nettopo-session-pool`, `nettopo-federation`, `nettopo-otlp`, `nettopo-logs` |
| [`signals/beyla.md`](./signals/beyla.md) | Grafana Beyla eBPF auto-instrumentation (RED + network-flow + span-metrics xref + internal agent; ebpf_only + coexist_sdk contexts) | blueprint + substrate | promrw + otlp | `beyla-red-application`, `beyla-network`, `beyla-spanmetrics`, `beyla-internal`, `beyla-traces` |
| [`signals/otlp-metrics.md`](./signals/otlp-metrics.md) | Native OTLP application metrics (web_service `otel:` lane) — emitted OTLP instruments + expected post-gateway Prometheus shape (`http_server_request_duration_seconds`, `http_server_active_requests`, `target_info`, promoted labels, `otel_scope_*`) for naked + k8s_monitoring modes | blueprint | otlp | `otlp-metrics-emitted`, `otlp-duration`, `otlp-active-requests`, `otlp-resource-attrs`, `otlp-gateway-prom`, `otlp-target-info` |
| [`signals/otlp-native-verdicts.md`](./signals/otlp-native-verdicts.md) | Per-kind verdicts (SKT-0007.01): which catalog kinds have a real OTel-native metric form, which are Prometheus-scrape-only and must never gain an OTLP lane, and which are unresolved. Gates entry to `otlp-metrics.md`; asserts no emitted family of its own | — | — | (no families) |
| [`signals/qualification.md`](./signals/qualification.md) | GitLab CI qualification/validation pipeline (`gitlab_ci_pipeline_*` exporter families + coined `qualification_*` suite signals) | substrate | promrw + loki | `qualification-pipeline` |
| [`signals/profiles.md`](./signals/profiles.md) | Grafana Pyroscope continuous-profiling types + labels (eBPF/pprof-scrape/java/SDK-push emitter shapes) | blueprint + substrate | pyroscope | `profiles-discriminators`, `profiles-runtime-map`, `profiles-ebpf`, `profiles-pprof`, `profiles-java`, `profiles-sdk-go`, `profiles-sdk-python`, `profiles-pending` |
| [`signals/host.md`](./signals/host.md) | Standalone (non-k8s) host exporters via Alloy integrations — Linux node_exporter, macOS macos-node, windows_exporter, Docker cAdvisor (+ per-OS log streams); `integration`/`full` profiles; shares `internal/nodeexp` with the k8s profile | substrate | promrw + loki | `host-identity`, `host-node-linux`, `host-node-macos`, `host-windows`, `host-docker`, `host-logs` |
| [`signals/sigil.md`](./signals/sigil.md) | Grafana AI Observability / sigil — three concurrent lanes: native HTTP protojson generation ingest (Lane A; content-bearing sanctioned exception), OTLP traces (Lane B; coding 2-level + general 3-scope span trees), and `gen_ai_client_*` + `agento11y_eval_*` metrics (Lane C); optional Claude Code and Codex OTLP counters and logs; `ai_agent` workload | substrate | sigil + otlp + promrw | `sigil-lane-a`, `sigil-lane-b`, `sigil-spans-coding`, `sigil-spans-coding-tool`, `sigil-spans-general-envelope`, `sigil-spans-general-llm`, `sigil-lane-c`, `sigil-gen-ai-metrics`, `sigil-eval-metrics`, `sigil-archetypes`, `sigil-failure-modes`, `sigil-cardinality` |
| [`signals/graph2otel-teams-calls.md`](./signals/graph2otel-teams-calls.md) | Graph2otel Teams calls | substrate | otlp | `graph2otel-teams-calls` |
| [`signals/graph2otel-teams-call-metrics.md`](./signals/graph2otel-teams-call-metrics.md) | Graph2otel Teams call metrics | substrate | otlp | `graph2otel-teams-call-metrics` |
| [`signals/graph2otel-teams-pstn.md`](./signals/graph2otel-teams-pstn.md) | Graph2otel Teams PSTN | substrate | otlp | `graph2otel-teams-pstn` |
| [`signals/graph2otel-teams-voiceapps.md`](./signals/graph2otel-teams-voiceapps.md) | Graph2otel Teams voice apps | substrate | otlp | `graph2otel-teams-voiceapps` |
| [`signals/graph2otel-teams-network.md`](./signals/graph2otel-teams-network.md) | Graph2otel Teams network | substrate | otlp | `graph2otel-teams-network` |
| [`signals/graph2otel-teams-phone.md`](./signals/graph2otel-teams-phone.md) | Graph2otel Teams Phone | substrate | otlp | `graph2otel-teams-phone` |
| [`signals/graph2otel-m365-teams.md`](./signals/graph2otel-m365-teams.md) | Graph2otel M365 Teams | substrate | otlp | `graph2otel-m365-teams` |
| [`signals/graph2otel-m365-health.md`](./signals/graph2otel-m365-health.md) | Graph2otel M365 health | substrate | otlp | `graph2otel-m365-health` |
| [`signals/graph2otel-selfobs-collectors.md`](./signals/graph2otel-selfobs-collectors.md) | Graph2otel collector self-observability | substrate | otlp | `graph2otel-selfobs-collectors` |
| [`signals/graph2otel-entra-signin.md`](./signals/graph2otel-entra-signin.md) | Graph2otel Entra sign-ins | substrate | otlp | `graph2otel-entra-signin` |
| [`signals/graph2otel-entra-risk.md`](./signals/graph2otel-entra-risk.md) | Graph2otel Entra risk | substrate | otlp | `graph2otel-entra-risk` |
| [`signals/graph2otel-entra-directory.md`](./signals/graph2otel-entra-directory.md) | Graph2otel Entra directory | substrate | otlp | `graph2otel-entra-directory` |
| [`signals/graph2otel-entra-apps.md`](./signals/graph2otel-entra-apps.md) | Graph2otel Entra apps | substrate | otlp | `graph2otel-entra-apps` |
| [`signals/graph2otel-entra-policy.md`](./signals/graph2otel-entra-policy.md) | Graph2otel Entra policy | substrate | otlp | `graph2otel-entra-policy` |
| [`signals/graph2otel-entra-governance.md`](./signals/graph2otel-entra-governance.md) | Graph2otel Entra governance | substrate | otlp | `graph2otel-entra-governance` |
| [`signals/graph2otel-intune-devices.md`](./signals/graph2otel-intune-devices.md) | Graph2otel Intune devices | substrate | otlp | `graph2otel-intune-devices` |
| [`signals/graph2otel-intune-config.md`](./signals/graph2otel-intune-config.md) | Graph2otel Intune configuration | substrate | otlp | `graph2otel-intune-config` |
| [`signals/graph2otel-intune-updates.md`](./signals/graph2otel-intune-updates.md) | Graph2otel Intune updates | substrate | otlp | `graph2otel-intune-updates` |
| [`signals/graph2otel-intune-analytics.md`](./signals/graph2otel-intune-analytics.md) | Graph2otel Intune analytics | substrate | otlp | `graph2otel-intune-analytics` |
| [`signals/graph2otel-intune-platform.md`](./signals/graph2otel-intune-platform.md) | Graph2otel Intune platform | substrate | otlp | `graph2otel-intune-platform` |
| [`signals/graph2otel-m365-audit.md`](./signals/graph2otel-m365-audit.md) | Graph2otel M365 audit | substrate | otlp | `graph2otel-m365-audit` |
| [`signals/graph2otel-exchange-config.md`](./signals/graph2otel-exchange-config.md) | Graph2otel Exchange configuration | substrate | otlp | `graph2otel-exchange-config` |
| [`signals/graph2otel-exchange-trace.md`](./signals/graph2otel-exchange-trace.md) | Graph2otel Exchange message trace | substrate | otlp | `graph2otel-exchange-trace` |
| [`signals/graph2otel-m365-sharepoint.md`](./signals/graph2otel-m365-sharepoint.md) | Graph2otel M365 SharePoint | substrate | otlp | `graph2otel-m365-sharepoint` |
| [`signals/graph2otel-purview.md`](./signals/graph2otel-purview.md) | Graph2otel Purview | substrate | otlp | `graph2otel-purview` |
| [`signals/graph2otel-defender-device-activity.md`](./signals/graph2otel-defender-device-activity.md) | Graph2otel Defender device activity | substrate | otlp | `graph2otel-defender-device-activity` |
| [`signals/graph2otel-defender-device-state.md`](./signals/graph2otel-defender-device-state.md) | Graph2otel Defender device state | substrate | otlp | `graph2otel-defender-device-state` |
| [`signals/graph2otel-defender-alerts.md`](./signals/graph2otel-defender-alerts.md) | Graph2otel Defender alerts | substrate | otlp | `graph2otel-defender-alerts` |
| [`signals/graph2otel-defender-office.md`](./signals/graph2otel-defender-office.md) | Graph2otel Defender for Office | substrate | otlp | `graph2otel-defender-office` |
| [`signals/graph2otel-defender-tvm.md`](./signals/graph2otel-defender-tvm.md) | Graph2otel Defender vulnerability management | substrate | otlp | `graph2otel-defender-tvm` |
| [`signals/graph2otel-mdca.md`](./signals/graph2otel-mdca.md) | Graph2otel Defender for Cloud Apps | substrate | otlp | `graph2otel-mdca` |
| [`signals/graph2otel-selfobs-exporter.md`](./signals/graph2otel-selfobs-exporter.md) | Graph2otel exporter self-observability and shared wire contract | substrate | otlp | `graph2otel-selfobs-exporter` |

**AI/LLM catalogue (Spec 2b).** The gen_ai / LLM-gateway / agent-workflow / eval-platform families
are admitted as generic, tech-native catalogue (see [`signals/00-canon.md`](./signals/00-canon.md)).
The trace tree admits typed AI hops (`gateway`/`model`/`agent`/`tool`/`workflow`/`retrieval`)
carrying `gen_ai.*` attrs from `internal/genai`; see the genai/portkey/bedrock/agentcore/langsmith/
snowflake family files below. Customer identity stays blueprint-only.

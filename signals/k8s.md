# Kubernetes substrate — k8s-monitoring (→ Mimir) — ScopeSubstrate

All families in this file are substrate-scoped: every series carries `cluster` and `k8s_cluster_name`
(both required, same value) and NEVER a `blueprint` label. Substrate identity (cluster name,
node hostnames, AZs) disambiguates between declared clusters; collisions are rejected at load.

Global rules: see [`00-canon.md`](00-canon.md) — scoping `[slug: scoping]`, cardinality `[slug: cardinality]`, shape rules `[slug: shape-rules]`.

*Provenance: live a live reference EKS cluster capture 2026-06-14 (raw audit inventories not retained in-repo) + `internal/construct/k8scluster/{ksm,nodeexporter,cadvisor,kubelet,conformance,helpers}.go`; predecessor SIGNALS §2.8 + `research/apm-spanmetrics-k8s.md` (topology/pod-naming heritage).*

This is the comprehensive metrics DB for everything the `k8s_cluster` construct emits, organised by
**source/job**. Cardinalities cited are the live a live reference EKS cluster counts (3 nodes, OTel-demo workload);
synth scales them with declared node/pod count. Where synth emits a **representative subset** of a
real high-cardinality dimension (network devices, fs mounts, disk devices) it is flagged inline.

**Topology.** Each declared cluster gets a complete k8s-monitoring set.

**Node sizing [slug: k8s-node-floor-env]** *(realism enhancement 2026-06-16):* Node count is env-weight-aware:
`NodesNeeded = max(EnvFloor(weight), ceil(totalPods / 8))` where `EnvFloor` maps env weight to a minimum:
- weight ≥ 1.0 (production): floor **6** nodes
- weight ≥ 0.5 (staging/test): floor **4** nodes
- weight < 0.5 (dev/non-prod, or no weight declared): floor **3** nodes

`totalPods` includes app workload replicas only (substrate pods do not contribute to the node-floor derivation
at resolve time). `fixture.EnvNodeFloor(weight)` is the canonical Go function; `fixture.DeriveNodesFloor`
and `fixture.LiveNodes` use it. `fixture.DeriveNodes` (floor=3) remains available for callers that don't need
env-aware sizing (tests, EC2 construct). At the replicas=2 baseline: a prod cluster has 6 nodes; a dev
cluster has 3 nodes. ⚠ A PRD cluster kept at a back-compat name (`<bp>-eks-1`, not `-prd`) is a known
dashboard-variable dependency.

**kube-system + addon workload inventory [slug: k8s-kube-system-baseline]** *(realism enhancement 2026-06-16):*
The KSM deployment/daemonset inventory now includes the EKS baseline and addon-derived workloads:

*Always present (EKS baseline, regardless of addons):*
- `coredns` — Deployment, ns `kube-system`, 2 replicas
- `metrics-server` — Deployment, ns `kube-system`, 2 replicas
- `aws-node` — DaemonSet, ns `kube-system`, 1 pod/node (VPC CNI agent)
- `kube-proxy` — DaemonSet, ns `kube-system`, 1 pod/node

*Addon-derived (gated by `cluster.addons:` in the blueprint):*
| addon name | workload | kind | replicas |
|---|---|---|---|
| `load_balancer_controller` | `aws-load-balancer-controller` | Deployment | 2 |
| `cluster_autoscaler` | `cluster-autoscaler` | Deployment | 1 |
| `external_dns` | `external-dns` | Deployment | 1 |
| `ebs_csi` | `ebs-csi-controller` | Deployment | 2 |
| `ebs_csi` | `ebs-csi-node` | DaemonSet | 1/node |
| `cert_manager` | `cert-manager`, `cert-manager-webhook`, `cert-manager-cainjector` | Deployment | 1 each |
| `core_dns` / `vpc_cni` | (covered by baseline `coredns`/`aws-node`) | — | — |

`helpers.go` `workloadDeployments(cl)` populates the Deployment map; `substrateDaemonSets(cl)` returns
the DaemonSet list; both read `cl.Addons []string` (populated from `blueprint.ClusterDecl.Addons` by the
resolver). A prod cluster with the full addon set has ≥9 kube-system Deployments + 3 kube-system
DaemonSets + node-exporter DaemonSet in monitoring = ~15 workloads in the KSM inventory.

**Node identity (join seam, I12):** `EKSNode{Hostname, InstanceID, AZ, InstanceType, VCPUs, MemBytes}`;
hostname `ip-10-<o2>-<o3>-<o4>.<region>.compute.internal`; `kube_node_info.provider_id =
aws:///<az>/<instanceID>` is the EC2 join key (§2.1.4).

**Pod naming (deterministic, single source):** `PodSuffix(workload, idx)=fmt("%05x-%d",
hash(workload)&0xfffff, idx)`; `PodName=workload+"-"+PodSuffix`. This single source is shared by
k8s-monitoring series AND OTLP resource metrics (`target_info`, `traces_target_info`) so the
entity/knowledge graph resolves `service→pod` (I16).

**Per-controller pod naming + ownership [slug: k8s-controller-kinds].** Source: live `kubectl`
live capture on a reference EKS cluster, 2026-06-16, plus a
throwaway `gt-job`/`gt-cron` Job/CronJob (created + deleted same session). Each long-lived workload is
owned by exactly ONE controller; the pod name form, `kube_pod_owner.owner_kind` /
`kube_pod_info.created_by_kind`, and `namespace_workload_pod.workload_type` all follow the controller:

| Controller | Pod name | `owner_kind` / `created_by_kind` | `created_by_name` / `owner_name` | `workload_type` | desired count |
|---|---|---|---|---|---|
| **Deployment** | `<name>-<rshash10>-<podhash5>` (e.g. `coredns-6db8d9dc49-6twzr`) | `ReplicaSet` | `<name>-<rshash>` (the ReplicaSet) | `deployment` | `spec.replicas` |
| **StatefulSet** | `<name>-<ordinal>` (e.g. `argocd-application-controller-0`, `alloy-metrics-0/1/2`) | `StatefulSet` | `<name>` | `statefulset` | `spec.replicas` (ordinals `0..N-1`) |
| **DaemonSet** | `<name>-<5char>` (e.g. `aws-node-2g5t7`, `kube-proxy-czzxd`) | `DaemonSet` | `<name>` | `daemonset` | **count of SCHEDULABLE nodes** (NOT spec; selector-matched) |
| **Job** (pod) | `<job>-<5char>` (e.g. `gt-job-r2czp`) | `Job` | `<job>` | — | `spec.completions` |
| **CronJob** → Job | `<cronjob>-<scheduleIndex>` (e.g. `gt-cron-29693797`; index = unix-minutes for `*/1`) | `CronJob` (Job's owner) | `<cronjob>` | — | per `successful_job_history_limit` |

`namespace_workload_pod.workload_type ∈ {deployment, statefulset, daemonset}` (Job/CronJob pods are NOT
in this series — they are not long-lived workloads).

- **DaemonSet desired = count of schedulable nodes** (verified: `aws-node`/`kube-proxy`/`ebs-csi-node`
  desired=3 on a 3-node cluster; node-selector-only DaemonSets `ebs-csi-node-windows`/`dcgm-server`/
  `windows-exporter` desired=**0** — selector matches no nodes). A DaemonSet's replicas scale WITH the
  nodes; they do NOT drive node demand. synth zeroes a daemonset workload's `Replicas` at resolve time
  (so it never inflates the node cascade) and mints one pod per node, named by node hostname.
- **HPA is OPT-IN** (verified): only some Deployments carry one (`scaleTargetRef: Deployment/<name>`);
  infra/operator deployments (cert-manager, argocd, karpenter, coredns) have NONE. synth gates the
  `kube_horizontalpodautoscaler_*` family behind a per-workload opt-in (Deployment/StatefulSet only —
  never DaemonSet/Job).
- **StatefulSet PVC naming = `<volumeClaimTemplate>-<statefulset>-<ordinal>`** (verified:
  `datadir-mysql-app2-mysql-0`, `demo-postgres-1`), one PVC per (template, ordinal). Stateless
  Deployments carry NO PVC by default; a Deployment that does mount a claim uses a single shared
  `<template>-<name>` PVC (not per-ordinal). PVCs are opt-in via declared volume-claim templates.
- **Job pod batch labels** (verified on `gt-job`/`gt-cron` pods): `batch.kubernetes.io/job-name=<job>`,
  `batch.kubernetes.io/controller-uid=<uuid>` (plus the legacy unprefixed `job-name` / `controller-uid`).
  The Job's `spec.selector.matchLabels` = `{batch.kubernetes.io/controller-uid: <uuid>}`. In KSM these
  pod metadata labels surface on **`kube_pod_labels`** (`label_batch_kubernetes_io_*`), NOT on
  `kube_pod_info`. synthkit does not emit `kube_pod_labels` today, so it does NOT emit these labels at
  all — a Job pod's identity rides `kube_pod_info.created_by_kind=Job` + `kube_pod_owner.owner_kind=Job`.
  Adding the `kube_pod_labels` family (with batch labels) is a documented future addition.

---

> ⚠ **`le` rendering — Prometheus-v3 float normalisation.** Every family in this file reaches Mimir
> through an Alloy scrape, and Alloy 1.x embeds the Prometheus v3 scrape loop. Prometheus v3
> normalises the `le` label of classic histograms (and `quantile` on summaries) on ingestion via
> `labels.FormatOpenMetricsFloat`, so what the exporter prints is NOT what is stored: an integral
> bound arrives as `le="1.0"` / `le="10.0"`, never `le="1"` / `le="10"`. A dashboard or recording
> rule selecting `le="1"` matches nothing against real Grafana Cloud data while working perfectly
> against synthkit. The `buckets:` lists in the `signals:` blocks below are NUMERIC bound sets; the
> stored label form is `FormatOpenMetricsFloat(bound)` — GENERAL notation, so a bound at or past
> 1e6 renders scientific (`2.592e+06`), `0` and `1` render `0.0` and `1.0`, and non-integral bounds
> are unchanged. Emitted via `state.LEPromV3`.
>
> *Provenance: reality-corpus captures carry 154 `le` values and zero bare integers; cross-checked
> against prometheus/prometheus `model/textparse/openmetricsparse.go` (`normalizeFloatsInLabelValues`)
> and `model/labels/float.go` (`FormatOpenMetricsFloat`) at v0.310.0, read 2026-08-27. SKT-0010.11.*


## The label-pair TYPES (read first) [slug: k8s-label-types]

Every series is a `metric{labelset} value` pair. Five DISTINCT label patterns recur across the five
sources — recognise them and the rest of §2.2 reads cleanly:

| Type | What it is | Where it lives | Example pair |
|---|---|---|---|
| **Ambient target labels** | added by Alloy/scrape relabelling where that job supplies them — NOT emitted by the exporter | per job | `…{cluster="<cluster>", k8s_cluster_name="<cluster>", job="integrations/kubernetes/kube-state-metrics", instance="10.1.30.7:8080", source="kubernetes"}` |
| **metric-specific dimension labels** | enum/numeric fan-out keys that define one series per value | per metric | `kube_node_status_capacity{resource="pods", unit="integer"} 35` · `kube_node_status_condition{condition="Ready", status="true"} 1` · `node_cpu_seconds_total{cpu="0", mode="idle"}` |
| **histogram `le` buckets** | one cumulative bucket series per upper bound + the `_sum`/`_count` siblings | `*_bucket` | `kubelet_pod_worker_duration_seconds_bucket{operation_type="sync", le="0.5"}` |
| **info-metric identity labels** | high-key-count carrier series, value always `1`, all identity in the labels | `*_info`, `kube_node_labels`, `*build_info` | `kube_node_info{provider_id="aws:///eu-west-1a/i-0f10bea2eb75b5660", kernel_version="6.12.88", …} 1` |
| **`label_*` bags** | one label key per k8s object label — unbounded; provisioner-variant keys | `kube_node_labels`, `*_match_labels`, `*_selector_labels` | `kube_node_labels{label_node_kubernetes_io_instance_type="m6g.large", label_kubernetes_io_arch="arm64", …}` |

- **Ambient set, exact:** `cluster` AND `k8s_cluster_name` (dual, same value — both required), `job`,
  `instance`, and the job's documented source label. `source="kubernetes"` is job-scoped: the
  2026-08-27 captures confirm it on kube-state-metrics, cadvisor, and kubelet jobs, and confirm its
  absence on `integrations/kubernetes/kube-proxy`. node-exporter additionally injects the DaemonSet pod labels
  `app="node-exporter"`, `component="metrics"`, `container="node-exporter"`, `pod`,
  `namespace="monitoring"`, `workload="DaemonSet/<name>"`. (Real also carries `asserts_env` /
  `asserts_site` from the Asserts pipeline — synth does NOT emit Asserts labels.)
- **The uid / provider_id correlation keys.** `uid` (k8s object UUID) appears on KSM pod/container/PVC
  series and on OpenCost node/container/pv series — synth derives it deterministically (`podUID(ns,name)`)
  so the SAME pod's `uid` matches across KSM ↔ OpenCost. `provider_id` (`aws:///<az>/<instance-id>`) is
  the EC2 join key shared by `kube_node_info`, the OpenCost node-cost series and §2.1.4 EC2.
- **`label_*` provisioner variant.** Karpenter nodes carry `label_karpenter_sh_nodepool`; EKS
  managed-nodegroup nodes carry `label_eks_amazonaws_com_nodegroup` instead. ⚠ synth currently emits
  `label_eks_amazonaws_com_nodegroup` on `kube_node_labels` (managed-nodegroup variant); the reference cluster is
  Karpenter (`label_karpenter_sh_nodepool`) — known divergence.

**Scrape families & job labels (load-bearing for dashboard variables):**

| Family | `job` | `instance` | Defining convention |
|---|---|---|---|
| kube-state-metrics | `integrations/kubernetes/kube-state-metrics` | `<pod-ip>:8080` (live-verified port 8080) | object-scoped; pod/container/PVC series carry `uid` (genuine UUID v4) |
| cAdvisor | `integrations/kubernetes/cadvisor` | node hostname | container-scoped adds `id,image,name,node,pod,namespace,container`; CPU adds `cpu="total"`; `container_network_*` is pod-scoped (NO `container`, adds `interface`) |
| kubelet | `integrations/kubernetes/kubelet` | node hostname | + `node`; histograms carry `le`; probes sub-family `job=integrations/kubernetes/probes` (`prober_*`); resource sub-family `job=integrations/kubernetes/resources` (`node_cpu_usage_seconds_total`, `node_memory_working_set_bytes`) |
| node-exporter | `integrations/node_exporter` ⚠ **NO `kubernetes/` segment** | node hostname | carries DaemonSet pod labels (see ambient set above) |

### Prometheus Operator ServiceMonitor remote-write envelope [slug: k8s-prometheus-operator-rw]

The default Alloy envelope above and the Prometheus Operator envelope are different collector
paths over the same `k8s_cluster` catalogue. The latter is a discriminator, never a second
construct or copied family catalogue.

| Path | Reviewed families | `job` / `service` | External labels |
|---|---|---|---|
| Alloy default | families described by the source/job table above | the captured `integrations/...` job values; `service` is absent unless a family contract says otherwise | no `prometheus` or `prometheus_replica` envelope |
| Prometheus Operator remote-write | exactly the 30 names listed in [`e2e/lab/captures/prom-operator-rw-f09d3e977594254c.md`](../e2e/lab/captures/prom-operator-rw-f09d3e977594254c.md) | `job="apiserver"`, `service="kubernetes"` | `prometheus` and `prometheus_replica`, with values declared by the selected collector identity |

The Operator observation is the immutable 2026-09-04 k3d inventory with raw SHA-256
`f09d3e977594254c0cccb0ac869748669b77abdcc7265903625fa6f758662547`:
845 families, 272,984 Remote-Write v1 samples, and 3,952 metadata records over its 300-second
window. It does **not** authorize this envelope for the remaining `k8s_cluster` families, even
where a name or current Alloy job looks similar. A captured histogram family authorizes only its
synthetic `_bucket`, `_sum`, and `_count` components; it does not authorize another family.

`service` here is a collector-egress identity retained by the Prometheus Operator
ServiceMonitor path. It is separate from the CloudWatch read-path `service` enrichment: the
CloudWatch fact neither supplies nor implies this Kubernetes label. The capture contains no
chart-version-bearing series, so it does not change the SK-107 boundary.

> ⚠ **High-card guard.** cAdvisor's `id` (cgroup path) and `name` (full containerd hash) are present on
> every container-scoped series; `prober_probe_total` carries `pod_uid`. These are real but high-card —
> the chart's relabelling is expected to drop `id`/`name` pre-remote-write. synth emits them
> (representative single values) for shape fidelity.

---

## kube-state-metrics — `job=integrations/kubernetes/kube-state-metrics` [slug: k8s-ksm]

Gauges unless marked **(C)** counter. Ambient labels omitted from the per-metric label lists below.

### GPU extended resources

The [NVIDIA device plugin v0.18.0](https://github.com/NVIDIA/k8s-device-plugin/blob/v0.18.0/README.md)
advertises whole GPUs as `nvidia.com/gpu`. kube-state-metrics v2.17.0
[node](https://github.com/kubernetes/kube-state-metrics/blob/v2.17.0/internal/store/node.go)
and [pod](https://github.com/kubernetes/kube-state-metrics/blob/v2.17.0/internal/store/pod.go)
collectors apply [SanitizeLabelName](https://github.com/kubernetes/kube-state-metrics/blob/v2.17.0/internal/store/utils.go)
and [UnitInteger](https://github.com/kubernetes/kube-state-metrics/blob/v2.17.0/pkg/constant/resource_unit.go).
The resulting pair is `resource="nvidia_com_gpu", unit="integer"`.

With `gpu_operator`, `kube_node_status_capacity` counts declared GPUs on each bound node.
`kube_node_status_allocatable` excludes unavailable GPUs and includes healthy GPUs in use.
`kube_pod_container_resource_requests` and `kube_pod_container_resource_limits` carry each
worker's declared slot count throughout its pod lifetime. These values represent the pod spec.
The shared allocation snapshot determines whether the worker can run.

The [operand DaemonSets](k8s-addons.md#nvidia-gpu-operator-slug-k8s-gpu-operator) use the
[KSM v2.17.0 DaemonSet families](https://github.com/kubernetes/kube-state-metrics/blob/v2.17.0/internal/store/daemonset.go).
Synthkit models `gpu_operand_unavailable` on a node as a driver restart loop.
Desired and scheduled counts stay fixed. Driver readiness and availability fall by one.
The affected driver emits `kube_pod_container_status_waiting_reason` with the Kubernetes
[v1.35.2 CrashLoopBackOff reason](https://github.com/kubernetes/kubernetes/blob/v1.35.2/pkg/kubelet/container/sync_result.go)
and gains one restart per observation. Allocatable drops to zero on that node.
Recovery restores availability and retires the reason.

### Standard KSM families

**Node objects** (3 nodes):
| metric | type | metric-specific labels | example pair |
|---|---|---|---|
| `kube_node_info` | info | `node, container_runtime_version, internal_ip, kernel_version, kubelet_version, kubeproxy_version, os_image, provider_id, system_uuid` | `kube_node_info{kernel_version="6.12.88", os_image="Bottlerocket OS 1.62.0 (aws-k8s-1.35)", kubelet_version="v1.35.2-eks-f69f56f", container_runtime_version="containerd://2.1.7+bottlerocket", provider_id="aws:///eu-west-1a/i-0f10bea2eb75b5660"} 1` — plugin-discovery gate |
| `kube_node_created` | gauge | `node` | unix create ts |
| `kube_node_labels` | label-bag | `node` + `label_*` bag | `kube_node_labels{label_node_kubernetes_io_instance_type="m6g.large", label_kubernetes_io_arch="arm64", label_topology_kubernetes_io_zone="eu-west-1a", label_topology_kubernetes_io_region="eu-west-1", label_kubernetes_io_os="linux"} 1` — arch ∈ {amd64,arm64} derived per-node from instance type |
| `kube_node_spec_unschedulable` | gauge | `node` | `0` |
| `kube_node_status_capacity` | gauge | `node, resource, unit` | `kube_node_status_capacity{resource="pods", unit="integer"} 35`; `{resource="cpu", unit="core"}`, `{resource="memory", unit="byte"}`, `{resource="ephemeral_storage", unit="byte"}`, `{resource="hugepages_1Gi"/"hugepages_2Mi"/"hugepages_32Mi"/"hugepages_64Ki", unit="byte"} 0` |
| `kube_node_status_allocatable` | gauge | `node, resource, unit` | same resource/unit set as capacity |
| `kube_node_status_condition` | gauge | `node, condition, status` | `kube_node_status_condition{condition="Ready", status="true"} 1`. condition ∈ {Ready, MemoryPressure, DiskPressure, PIDPressure} + Bottlerocket extras {ContainerRuntimeReady, KernelReady, NetworkingReady, StorageReady} when OSID=bottlerocket; status ∈ {true,false,unknown} (unknown=0 at baseline, matching real KSM's 3-way fan-out) |

`kube_node_status_addresses` | gauge | `node, type, address` | type ∈ {Hostname, InternalDNS, InternalIP}; 3 series/node, value 1.

**Pods** (`uid` on all): `kube_pod_info` (info: `node, uid, created_by_kind="ReplicaSet", created_by_name,
host_ip, host_network, pod_ip, priority_class` ∈ {normal, system-node-critical}),
`kube_pod_owner` (`owner_kind, owner_name, owner_is_controller="true"`), `kube_pod_start_time`,
`kube_pod_restart_policy{type="Always"}`, `kube_pod_status_phase` (⚠ **ALL 5 phases emitted per pod** —
`{phase="Running"} 1` plus `Pending/Failed/Succeeded/Unknown` at 0 — matching real KSM's 93×5 fan-out;
at steady-state ~1% of pods are mid-startup → Pending=1 via `startingUp` churn model),
`kube_pod_status_reason` (5-reason fan-out: `reason` ∈ {Evicted, NodeAffinity, NodeLost, Shutdown,
UnexpectedAdmissionError}, baseline 0).
`kube_pod_status_ready` (3-condition fan-out per pod: `condition` ∈ {true,false,unknown}; ready pod:
`{condition="true"} 1, {false} 0, {unknown} 0`; starting-up or incident-down: `{true} 0, {false} 1,
{unknown} 0`. Source: kube-state-metrics standard; normal-transient reasons confirmed real on the reference cluster
Karpenter capture 2026-06-16: ContainerCreating, PodInitializing).
Container: `kube_pod_container_info` (info:
`container, container_id, image, image_id, image_spec`), `kube_pod_container_resource_requests` /
`_limits` (`resource` ∈ {cpu,memory,nvidia_com_gpu}, `unit` ∈ {core,byte,integer}, `node`),
`kube_pod_container_status_restarts_total` **(C)**.
`kube_pod_container_status_waiting` (gauge 0/1 per container; 1 when pod is mid-startup).
`kube_pod_container_status_waiting_reason` (gauge; `reason` label; normal-transient reasons at baseline:
`reason` ∈ {ContainerCreating, PodInitializing}; error reasons ImagePullBackOff/CrashLoopBackOff/ErrImagePull
are incident-only and NOT emitted at baseline. Source: kube-state-metrics standard; both reason values
confirmed real on the reference cluster Karpenter capture 2026-06-16).
**Incident-only** (failure-mode gated, not at
baseline): `kube_pod_container_status_last_terminated_reason{reason="OOMKilled"}`.
`namespace_workload_pod{workload="…"} 1` + recording-rule alias
`namespace_workload_pod:kube_pod_owner:relabel` (⚠ the reference cluster does NOT scrape these from the KSM job —
they are recording rules; synth emits them directly).

**Init containers:** `kube_pod_init_container_info`, `_status_ready`, `_status_running`,
`_status_terminated`, `_status_waiting`, `_status_restarts_total`, `_resource_requests`, `_resource_limits`,
`_status_terminated_reason{reason="Completed"}`.

**Workload controllers:**
- **Deployment:** `_spec_replicas`, `_status_replicas`, `_status_replicas_available`, `_status_replicas_updated`,
  `_metadata_generation`, `_status_observed_generation`, `_status_condition` (`condition` ∈ {Available,Progressing},
  `status` ∈ {true,false} + `reason` label e.g. MinimumReplicasAvailable/NewReplicaSetAvailable).
- **ReplicaSet:** `_owner` (`owner_kind="Deployment"`), `_spec_replicas`, `_status_replicas`,
  `_status_ready_replicas`, `_created`, `_metadata_generation`, `_status_observed_generation`,
  `_status_fully_labeled_replicas`, `_status_terminating_replicas` (full real set).
- **StatefulSet:** `_replicas`, `_status_replicas{,_available,_current,_ready,_updated}`, `_metadata_generation`,
  `_status_observed_generation`, `_status_current_revision`, `_status_update_revision`, `_created`,
  `_persistentvolumeclaim_retention_policy` (`when_deleted="Retain", when_scaled="Retain"`).
- **DaemonSet:** `_status_desired_number_scheduled`, `_current_number_scheduled`, `_number_ready`,
  `_number_available`, `_number_misscheduled`, `_number_unavailable`, `_updated_number_scheduled`,
  `_metadata_generation`, `_status_observed_generation`, `_created`.
- **HPA:** `_spec_min_replicas`, `_spec_max_replicas`, `_status_current_replicas`, `_status_desired_replicas`
  (label `horizontalpodautoscaler`).
- **Job / CronJob:** `kube_cronjob_info` (`cronjob, schedule="0 2 * * *", concurrency_policy="Forbid", timezone`),
  `_created`, `_status_active`, `_spec_suspend`, `_spec_successful_job_history_limit`,
  `_spec_failed_job_history_limit`, `_next_schedule_time`, `_status_last_schedule_time`,
  `_metadata_resource_version`; `kube_job_info`, `_owner` (`owner_kind="CronJob", job_name`), `_created`,
  `_spec_completions`, `_spec_parallelism`, `_status_active`, `_status_ready`, `_status_succeeded`,
  `_status_failed`, `_status_start_time`, `_status_completion_time`, `kube_job_complete{condition="true"}`.
  ✅ **Label set + family VERIFIED against a live 2026-06-14 capture** (Jobs/CronJobs created on the
  a live reference EKS cluster lab cluster, captured via gcx, then torn down) — `kube_cronjob_info.timezone` and
  `kube_job_status_ready` were confirmed real and added.
  CronJob-spawned Job NAME = `<cronjob>-<scheduleIndex>` (verified the reference clusternight 2026-06-16 — see
  [slug: k8s-controller-kinds]). The scheduleIndex is real-world unix-minutes, but synth derives it
  from `clusterCreatedUnix` (a STABLE per-cluster value, NOT wall-clock) so the job-series NAME does
  not churn every tick. Each Job also gets pod-level series: `kube_pod_info`/`kube_pod_owner` with
  `owner_kind="Job", owner_name=<job>`, pod name `<job>-<5char>`. The `batch.kubernetes.io/*` pod
  labels are NOT emitted (they belong on `kube_pod_labels`, which this construct does not emit — see
  [slug: k8s-controller-kinds]).

**Namespace / quota / config:** `kube_namespace_status_phase` (`phase` ∈ {Active,Terminating}),
`kube_resourcequota` (`resource, resourcequota, type` ∈ {hard,used}), `kube_configmap_info` +
`_metadata_resource_version`, `kube_secret_metadata_resource_version`.

**Ingress** (synth emits; documented from chart allowlist shape): `kube_ingress_info` (`ingress, ingressclass`),
`kube_ingress_path` (`host, path, path_type, service_name, service_port`), `kube_ingress_labels`,
`kube_ingress_annotations`, `kube_ingress_created`, `kube_ingress_metadata_resource_version`.

**PV / PVC family:** `kube_persistentvolumeclaim_info` (`persistentvolumeclaim, storageclass="gp3",
volumemode="Filesystem", volumename`), `_labels`, `_access_mode{access_mode="ReadWriteOnce"}`,
`_resource_requests_storage_bytes`, `_status_phase` (`phase` fan-out ∈ {Bound,Pending,Lost}, value 1 on Bound),
`kube_persistentvolume_status_phase` (`phase` ∈ {Available,Bound,Released,Failed,Pending}, 1 on Bound),
`kube_pod_spec_volumes_persistentvolumeclaims_info` (`pod, persistentvolumeclaim, volume`). PVC/PV names join
to kubelet `kubelet_volume_stats_*` and OpenCost `pv_hourly_cost`/`pod_pvc_allocation`.

```yaml signals
family: kube_state_metrics
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  job: integrations/kubernetes/kube-state-metrics
  instance: <pod-ip>:8080
  source: kubernetes
metrics:
  # Node objects
  - {root: kube_node_info, type: gauge, unit: bool, v: ok, note: info-metric; value always 1; identity in labels (provider_id, kernel_version, os_image, kubelet_version, etc.)}
  - {root: kube_node_created, type: gauge, unit: seconds, v: ok}
  - {root: kube_node_labels, type: gauge, unit: bool, v: ok, note: label-bag; label_* keys per node label}
  - {root: kube_node_spec_unschedulable, type: gauge, unit: bool, v: ok}
  - {root: kube_node_status_capacity, type: gauge, unit: varies, v: ok, note: "resource∈{pods,cpu,memory,ephemeral_storage,hugepages_*,nvidia_com_gpu}; unit∈{integer,core,byte}"}
  - {root: kube_node_status_allocatable, type: gauge, unit: varies, v: ok, note: same resource/unit set as capacity}
  - {root: kube_node_status_condition, type: gauge, unit: bool, v: ok, note: "condition∈{Ready,MemoryPressure,DiskPressure,PIDPressure}+Bottlerocket extras; status∈{true,false,unknown}; 3-way fan-out"}
  - {root: kube_node_status_addresses, type: gauge, unit: bool, v: ok, note: "type∈{Hostname,InternalDNS,InternalIP}; 3 series/node; value 1"}
  # Pod objects
  - {root: kube_pod_info, type: gauge, unit: bool, v: ok, note: "info-metric; uid+node+created_by_kind/name+host_ip+pod_ip+priority_class"}
  - {root: kube_pod_owner, type: gauge, unit: bool, v: ok, note: "owner_kind,owner_name,owner_is_controller"}
  - {root: kube_pod_start_time, type: gauge, unit: seconds, v: ok}
  - {root: kube_pod_restart_policy, type: gauge, unit: bool, v: ok, note: "type=Always"}
  - {root: kube_pod_status_phase, type: gauge, unit: bool, v: ok, note: "ALL 5 phases emitted per pod; Running=1, rest=0"}
  - {root: kube_pod_status_reason, type: gauge, unit: bool, v: ok, note: "5-reason fan-out; baseline 0"}
  - {root: kube_pod_container_info, type: gauge, unit: bool, v: ok, note: "info; container,container_id,image,image_id,image_spec"}
  - {root: kube_pod_container_resource_requests, type: gauge, unit: varies, v: ok, note: "resource∈{cpu,memory,nvidia_com_gpu}; unit∈{core,byte,integer}"}
  - {root: kube_pod_container_resource_limits, type: gauge, unit: varies, v: ok}
  - {root: kube_pod_container_status_restarts_total, type: counter, unit: count, v: ok}
  - {root: kube_pod_container_status_last_terminated_reason, type: gauge, unit: bool, v: ok, note: "incident-only (failure-mode gated); reason=OOMKilled"}
  - {root: kube_pod_status_ready, type: gauge, unit: bool, v: ok, note: "condition∈{true,false,unknown}; 3-way fan-out per pod; ready=true→1, starting-up/incident-down=false→1; kube-state-metrics standard; normal-transient reasons confirmed the reference cluster Karpenter 2026-06-16"}
  - {root: kube_pod_container_status_waiting, type: gauge, unit: bool, v: ok, note: "0/1 per container; 1 when pod is in startup transient (ContainerCreating/PodInitializing)"}
  - {root: kube_pod_container_status_waiting_reason, type: gauge, unit: bool, v: ok, note: "reason∈{ContainerCreating,PodInitializing} — normal-transient only; confirmed real on the reference cluster Karpenter 2026-06-16; error reasons (ImagePullBackOff/CrashLoopBackOff/ErrImagePull) are incident-only, not emitted at baseline"}
  - {root: namespace_workload_pod, type: gauge, unit: bool, v: ok, note: "raw KSM-style input series; synth emits directly. The k8s-monitoring recording rule consumes it to produce namespace_workload_pod:kube_pod_owner:relabel"}
  - {root: "namespace_workload_pod:kube_pod_owner:relabel", type: gauge, unit: bool, v: ok, note: "RECORDING-RULE output (k8s-monitoring app), NOT synth-emitted — synth pushing it directly created a duplicate-cardinality series that broke vector matching; the deployed rule is the sole producer"}
  # Init containers
  - {root: kube_pod_init_container_info, type: gauge, unit: bool, v: ok}
  - {root: kube_pod_init_container_status_ready, type: gauge, unit: bool, v: ok}
  - {root: kube_pod_init_container_status_running, type: gauge, unit: bool, v: ok}
  - {root: kube_pod_init_container_status_terminated, type: gauge, unit: bool, v: ok}
  - {root: kube_pod_init_container_status_waiting, type: gauge, unit: bool, v: ok}
  - {root: kube_pod_init_container_status_restarts_total, type: counter, unit: count, v: ok}
  - {root: kube_pod_init_container_resource_requests, type: gauge, unit: varies, v: ok}
  - {root: kube_pod_init_container_resource_limits, type: gauge, unit: varies, v: ok}
  - {root: kube_pod_init_container_status_terminated_reason, type: gauge, unit: bool, v: ok, note: "reason=Completed"}
  # Deployment
  - {root: kube_deployment_spec_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_deployment_status_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_deployment_status_replicas_available, type: gauge, unit: count, v: ok}
  - {root: kube_deployment_status_replicas_updated, type: gauge, unit: count, v: ok}
  - {root: kube_deployment_metadata_generation, type: gauge, unit: count, v: ok}
  - {root: kube_deployment_status_observed_generation, type: gauge, unit: count, v: ok}
  - {root: kube_deployment_status_condition, type: gauge, unit: bool, v: ok, note: "condition∈{Available,Progressing}; status∈{true,false}; reason label"}
  # ReplicaSet
  - {root: kube_replicaset_owner, type: gauge, unit: bool, v: ok, note: "owner_kind=Deployment"}
  - {root: kube_replicaset_spec_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_replicaset_status_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_replicaset_status_ready_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_replicaset_created, type: gauge, unit: seconds, v: ok}
  - {root: kube_replicaset_metadata_generation, type: gauge, unit: count, v: ok}
  - {root: kube_replicaset_status_observed_generation, type: gauge, unit: count, v: ok}
  - {root: kube_replicaset_status_fully_labeled_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_replicaset_status_terminating_replicas, type: gauge, unit: count, v: ok}
  # StatefulSet
  - {root: kube_statefulset_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_statefulset_status_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_statefulset_status_replicas_available, type: gauge, unit: count, v: ok}
  - {root: kube_statefulset_status_replicas_current, type: gauge, unit: count, v: ok}
  - {root: kube_statefulset_status_replicas_ready, type: gauge, unit: count, v: ok}
  - {root: kube_statefulset_status_replicas_updated, type: gauge, unit: count, v: ok}
  - {root: kube_statefulset_metadata_generation, type: gauge, unit: count, v: ok}
  - {root: kube_statefulset_status_observed_generation, type: gauge, unit: count, v: ok}
  - {root: kube_statefulset_status_current_revision, type: gauge, unit: bool, v: ok}
  - {root: kube_statefulset_status_update_revision, type: gauge, unit: bool, v: ok}
  - {root: kube_statefulset_created, type: gauge, unit: seconds, v: ok}
  - {root: kube_statefulset_persistentvolumeclaim_retention_policy, type: gauge, unit: bool, v: ok, note: "when_deleted=Retain,when_scaled=Retain"}
  # DaemonSet
  - {root: kube_daemonset_status_desired_number_scheduled, type: gauge, unit: count, v: ok}
  - {root: kube_daemonset_status_current_number_scheduled, type: gauge, unit: count, v: ok}
  - {root: kube_daemonset_status_number_ready, type: gauge, unit: count, v: ok}
  - {root: kube_daemonset_status_number_available, type: gauge, unit: count, v: ok}
  - {root: kube_daemonset_status_number_misscheduled, type: gauge, unit: count, v: ok}
  - {root: kube_daemonset_status_number_unavailable, type: gauge, unit: count, v: ok}
  - {root: kube_daemonset_status_updated_number_scheduled, type: gauge, unit: count, v: ok}
  - {root: kube_daemonset_metadata_generation, type: gauge, unit: count, v: ok}
  - {root: kube_daemonset_status_observed_generation, type: gauge, unit: count, v: ok}
  - {root: kube_daemonset_created, type: gauge, unit: seconds, v: ok}
  # HPA
  - {root: kube_horizontalpodautoscaler_spec_min_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_horizontalpodautoscaler_spec_max_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_horizontalpodautoscaler_status_current_replicas, type: gauge, unit: count, v: ok}
  - {root: kube_horizontalpodautoscaler_status_desired_replicas, type: gauge, unit: count, v: ok}
  # Job / CronJob (✅ live-verified 2026-06-14)
  - {root: kube_cronjob_info, type: gauge, unit: bool, v: ok, note: "cronjob,schedule,concurrency_policy,timezone — timezone live-confirmed"}
  - {root: kube_cronjob_created, type: gauge, unit: seconds, v: ok}
  - {root: kube_cronjob_status_active, type: gauge, unit: count, v: ok}
  - {root: kube_cronjob_spec_suspend, type: gauge, unit: bool, v: ok}
  - {root: kube_cronjob_spec_successful_job_history_limit, type: gauge, unit: count, v: ok}
  - {root: kube_cronjob_spec_failed_job_history_limit, type: gauge, unit: count, v: ok}
  - {root: kube_cronjob_next_schedule_time, type: gauge, unit: seconds, v: ok}
  - {root: kube_cronjob_status_last_schedule_time, type: gauge, unit: seconds, v: ok}
  - {root: kube_cronjob_metadata_resource_version, type: gauge, unit: count, v: ok}
  - {root: kube_job_info, type: gauge, unit: bool, v: ok}
  - {root: kube_job_owner, type: gauge, unit: bool, v: ok, note: "owner_kind=CronJob,job_name"}
  - {root: kube_job_created, type: gauge, unit: seconds, v: ok}
  - {root: kube_job_spec_completions, type: gauge, unit: count, v: ok}
  - {root: kube_job_spec_parallelism, type: gauge, unit: count, v: ok}
  - {root: kube_job_status_active, type: gauge, unit: count, v: ok}
  - {root: kube_job_status_ready, type: gauge, unit: count, v: ok, note: live-confirmed 2026-06-14}
  - {root: kube_job_status_succeeded, type: gauge, unit: count, v: ok}
  - {root: kube_job_status_failed, type: gauge, unit: count, v: ok}
  - {root: kube_job_status_start_time, type: gauge, unit: seconds, v: ok}
  - {root: kube_job_status_completion_time, type: gauge, unit: seconds, v: ok}
  - {root: kube_job_complete, type: gauge, unit: bool, v: ok, note: "condition=true"}
  # Namespace / quota / config
  - {root: kube_namespace_status_phase, type: gauge, unit: bool, v: ok, note: "phase∈{Active,Terminating}"}
  - {root: kube_resourcequota, type: gauge, unit: varies, v: ok, note: "resource,resourcequota,type∈{hard,used}"}
  - {root: kube_configmap_info, type: gauge, unit: bool, v: ok}
  - {root: kube_configmap_metadata_resource_version, type: gauge, unit: count, v: ok}
  - {root: kube_secret_metadata_resource_version, type: gauge, unit: count, v: ok}
  # Ingress
  - {root: kube_ingress_info, type: gauge, unit: bool, v: ok, note: "ingress,ingressclass"}
  - {root: kube_ingress_path, type: gauge, unit: bool, v: ok, note: "host,path,path_type,service_name,service_port"}
  - {root: kube_ingress_labels, type: gauge, unit: bool, v: ok}
  - {root: kube_ingress_annotations, type: gauge, unit: bool, v: ok}
  - {root: kube_ingress_created, type: gauge, unit: seconds, v: ok}
  - {root: kube_ingress_metadata_resource_version, type: gauge, unit: count, v: ok}
  # PV / PVC
  - {root: kube_persistentvolumeclaim_info, type: gauge, unit: bool, v: ok, note: "persistentvolumeclaim,storageclass=gp3,volumemode=Filesystem,volumename"}
  - {root: kube_persistentvolumeclaim_labels, type: gauge, unit: bool, v: ok}
  - {root: kube_persistentvolumeclaim_access_mode, type: gauge, unit: bool, v: ok, note: "access_mode=ReadWriteOnce"}
  - {root: kube_persistentvolumeclaim_resource_requests_storage_bytes, type: gauge, unit: bytes, v: ok}
  - {root: kube_persistentvolumeclaim_status_phase, type: gauge, unit: bool, v: ok, note: "phase∈{Bound,Pending,Lost}; 1 on Bound"}
  - {root: kube_persistentvolume_status_phase, type: gauge, unit: bool, v: ok, note: "phase∈{Available,Bound,Released,Failed,Pending}; 1 on Bound"}
  - {root: kube_pod_spec_volumes_persistentvolumeclaims_info, type: gauge, unit: bool, v: ok, note: "pod,persistentvolumeclaim,volume"}
```

---

## node-exporter — `job=integrations/node_exporter` (NO `kubernetes/` segment) [slug: k8s-node-exporter]

> The `node_*` metric vocabulary + physics is now SHARED via `internal/nodeexp` (this is the k8s
> profile, carrying the DaemonSet pod ambient labels). The standalone (non-k8s) host fleet uses
> the SAME lib — see `signals/host.md [slug: host-node-linux]`.

node-exporter 1.11.1; all series carry the DaemonSet pod ambient labels. ~160 distinct native metrics.

- **Identity (info):** `node_uname_info` (`machine="aarch64", sysname="Linux", release="6.12.88",
  nodename`(=instance)`, domainname="(none)", version="#1 SMP …"`), `node_os_info` (`id="bottlerocket",
  name, pretty_name, version, version_id, variant_id, build_id` — ⚠ synth omits `variant_id`/`build_id`
  for Amazon-Linux platforms, present for Bottlerocket), `node_exporter_build_info`
  (`version, revision, branch, goversion, goos, goarch, tags`).
- **CPU:** `node_cpu_seconds_total` **(C)** `cpu` 0..N-1 × `mode` ∈ {idle,iowait,irq,nice,softirq,steal,
  system,user}; `node_cpu_guest_seconds_total` **(C)** `cpu` × `mode` ∈ {nice,user}; `node_cpu_online` `cpu`.
- **Memory (MemInfo set, 43 flat gauges, no metric-specific labels):** `node_memory_MemTotal_bytes`,
  `_MemFree_bytes`, `_MemAvailable_bytes`, `_Buffers_bytes`, `_Cached_bytes`, `_Active_bytes`,
  `_Active_anon_bytes`, `_Active_file_bytes`, `_Inactive_bytes`/`_anon`/`_file`, `_AnonPages_bytes`,
  `_AnonHugePages_bytes`, `_Mapped_bytes`, `_Shmem_bytes`/`_ShmemHugePages`/`_ShmemPmdMapped`, `_Slab_bytes`,
  `_SReclaimable_bytes`, `_SUnreclaim_bytes`, `_KernelStack_bytes`, `_PageTables_bytes`, `_Percpu_bytes`,
  `_Dirty_bytes`, `_Writeback_bytes`/`_WritebackTmp`, `_CommitLimit_bytes`, `_Committed_AS_bytes`,
  `_Mlocked_bytes`, `_Unevictable_bytes`, `_Bounce_bytes`, `_NFS_Unstable_bytes`, `_HardwareCorrupted_bytes`,
  `_Vmalloc{Total,Used,Chunk}_bytes`, `_Cma{Total,Free}_bytes`, `_HugePages_{Total,Free,Rsvd,Surp}`,
  `_Hugepagesize_bytes`, `_Swap{Total,Free,Cached}_bytes` (=0 — no swap on EKS), `_Zswap_bytes`, `_Zswapped_bytes`.
- **Disk I/O (C, `device`):** `node_disk_{read_bytes,written_bytes,reads_completed,writes_completed,
  read_time_seconds,write_time_seconds,io_time_seconds,io_time_weighted_seconds}_total`. ⚠ synth devices =
  **representative {nvme0n1, nvme1n1, dm-0}**; real adds nvme2n1 (EBS CSI) on one node.
- **Filesystem (`device, fstype, mountpoint`):** `node_filesystem_{avail,size,free}_bytes`, `_files`,
  `_files_free`, `_device_error`, `_readonly`. ⚠ synth emits a **single representative mount**
  `{device="/dev/nvme0n1p1", fstype="ext4", mountpoint="/"}`; real has 7 mounts (ext4 `/boot` `/.bottlerocket`
  + xfs `/var` `/opt` `/local` `/mnt`) + CSI volume mounts. Also emits `node_filesystem_mount_info`
  (`device, major, minor, mountpoint` — no fstype) + `node_filesystem_purgeable_bytes` (`device, fstype, mountpoint`).
- **Network — traffic (C, `device`):** `node_network_{receive,transmit}_bytes_total`, `_packets_total`,
  `_{drop,errs,fifo,compressed}_total`, receive-only `_multicast_total`, transmit-only `_queue_length`.
  Info/state (`device`): `node_network_carrier`, `node_network_up`, `node_network_mtu_bytes`,
  `node_network_speed_bytes` (only speed-bearing devices), `node_network_info`
  (`device, address, adminstate, broadcast, operstate` — e.g. lo: `adminstate="up", operstate="unknown"`).
  ⚠ synth devices = **representative {lo, eth0, eth1, eth2}** (lo lacks speed); real has ~30 (lo + eth0-2 +
  pod-id-link0 + ~25 `eni*` VPC ENIs). synth does NOT emit `node_arp_entries` per-eni spray (one `eth0` series).
- **Netstat (29 flat gauges):** `node_netstat_{Tcp,Udp,Udp6,UdpLite,Icmp,Icmp6,IpExt,TcpExt}_*` — full set
  per audit (e.g. `_Tcp_RetransSegs`, `_TcpExt_TCPSynRetrans`, `_Udp_RcvbufErrors`).
- **Sockstat (18 flat gauges):** `node_sockstat_{TCP,TCP6,UDP,UDP6,RAW,RAW6,FRAG,FRAG6,UDPLITE,UDPLITE6}_*`
  + `_sockets_used` (`_TCP_alloc`, `_TCP_tw`, `_TCP_orphan`, `_TCP_mem`/`_mem_bytes`).
- **Vmstat (7 C):** `node_vmstat_{oom_kill,pgfault,pgmajfault,pgpgin,pgpgout,pswpin,pswpout}`.
- **Timex/time:** `node_timex_{offset,maxerror,estimated_error}_seconds`, `_sync_status`,
  `node_time_zone_offset_seconds{time_zone="UTC"}`.
- **Softnet (per-CPU, `cpu`):** `node_softnet_{processed,dropped,times_squeezed}_total` (C).
- **Conntrack:** `node_nf_conntrack_entries`, `_entries_limit`. **ARP:** `node_arp_entries` (`device`).
- **Load:** `node_load1`, `node_load5`, `node_load15`. **Filefd:** `node_filefd_allocated`, `_maximum`.
- **Misc scalar:** `node_boot_time_seconds`, `node_context_switches_total` (C), `node_intr_total` (C),
  `node_procs_running`, `node_textfile_scrape_error`.
- **process_* self-metrics:** `process_cpu_seconds_total` (C), `process_resident_memory_bytes`,
  `process_open_fds`, `process_max_fds` (full real set).

```yaml signals
family: node_exporter
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  job: integrations/node_exporter
  instance: <node-hostname>
  source: kubernetes
  app: node-exporter
  component: metrics
  container: node-exporter
  pod: <daemonset-pod-name>
  namespace: monitoring
  workload: DaemonSet/<name>
metrics:
  # Identity / info
  - {root: node_uname_info, type: gauge, unit: bool, v: ok, note: "machine,sysname,release,nodename,domainname,version"}
  - {root: node_os_info, type: gauge, unit: bool, v: ok, note: "id,name,pretty_name,version,version_id; variant_id/build_id omitted for non-Bottlerocket"}
  - {root: node_exporter_build_info, type: gauge, unit: bool, v: ok, note: "version,revision,branch,goversion,goos,goarch,tags"}
  # CPU
  - {root: node_cpu_seconds_total, type: counter, unit: seconds, v: ok, note: "cpu=0..N-1 × mode∈{idle,iowait,irq,nice,softirq,steal,system,user}"}
  - {root: node_cpu_guest_seconds_total, type: counter, unit: seconds, v: ok, note: "cpu × mode∈{nice,user}"}
  - {root: node_cpu_online, type: gauge, unit: bool, v: ok, note: "cpu label"}
  # Memory (43 flat gauges — representative list)
  - {root: node_memory_MemTotal_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_memory_MemFree_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_memory_MemAvailable_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_memory_Buffers_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_memory_Cached_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_memory_Active_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_memory_SwapTotal_bytes, type: gauge, unit: bytes, v: ok, note: "=0 on EKS (no swap)"}
  - {root: node_memory_SwapFree_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_memory_SwapCached_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_memory_Zswap_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_memory_Zswapped_bytes, type: gauge, unit: bytes, v: ok}
  # Disk I/O (representative — full pattern node_disk_*_total, device label)
  - {root: node_disk_read_bytes_total, type: counter, unit: bytes, v: ok, note: "device label; synth devices={nvme0n1,nvme1n1,dm-0}"}
  - {root: node_disk_written_bytes_total, type: counter, unit: bytes, v: ok}
  - {root: node_disk_reads_completed_total, type: counter, unit: count, v: ok}
  - {root: node_disk_writes_completed_total, type: counter, unit: count, v: ok}
  - {root: node_disk_read_time_seconds_total, type: counter, unit: seconds, v: ok}
  - {root: node_disk_write_time_seconds_total, type: counter, unit: seconds, v: ok}
  - {root: node_disk_io_time_seconds_total, type: counter, unit: seconds, v: ok}
  - {root: node_disk_io_time_weighted_seconds_total, type: counter, unit: seconds, v: ok}
  # Filesystem (device,fstype,mountpoint labels)
  - {root: node_filesystem_avail_bytes, type: gauge, unit: bytes, v: ok, note: "synth: single representative mount /dev/nvme0n1p1 ext4 /"}
  - {root: node_filesystem_size_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_filesystem_free_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_filesystem_files, type: gauge, unit: count, v: ok}
  - {root: node_filesystem_files_free, type: gauge, unit: count, v: ok}
  - {root: node_filesystem_device_error, type: gauge, unit: bool, v: ok}
  - {root: node_filesystem_readonly, type: gauge, unit: bool, v: ok}
  - {root: node_filesystem_mount_info, type: gauge, unit: bool, v: ok, note: "device,major,minor,mountpoint; no fstype"}
  - {root: node_filesystem_purgeable_bytes, type: gauge, unit: bytes, v: ok}
  # Network traffic (C, device label; synth devices={lo,eth0,eth1,eth2})
  - {root: node_network_receive_bytes_total, type: counter, unit: bytes, v: ok}
  - {root: node_network_transmit_bytes_total, type: counter, unit: bytes, v: ok}
  - {root: node_network_receive_packets_total, type: counter, unit: count, v: ok}
  - {root: node_network_transmit_packets_total, type: counter, unit: count, v: ok}
  - {root: node_network_receive_drop_total, type: counter, unit: count, v: ok}
  - {root: node_network_transmit_drop_total, type: counter, unit: count, v: ok}
  - {root: node_network_receive_errs_total, type: counter, unit: count, v: ok}
  - {root: node_network_transmit_errs_total, type: counter, unit: count, v: ok}
  - {root: node_network_receive_fifo_total, type: counter, unit: count, v: ok}
  - {root: node_network_transmit_fifo_total, type: counter, unit: count, v: ok}
  - {root: node_network_receive_compressed_total, type: counter, unit: count, v: ok}
  - {root: node_network_transmit_compressed_total, type: counter, unit: count, v: ok}
  - {root: node_network_receive_multicast_total, type: counter, unit: count, v: ok}
  - {root: node_network_transmit_queue_length, type: gauge, unit: count, v: ok}
  # Network info/state (device label)
  - {root: node_network_carrier, type: gauge, unit: bool, v: ok}
  - {root: node_network_up, type: gauge, unit: bool, v: ok}
  - {root: node_network_mtu_bytes, type: gauge, unit: bytes, v: ok}
  - {root: node_network_speed_bytes, type: gauge, unit: bytes_per_second, v: ok, note: "only speed-bearing devices"}
  - {root: node_network_info, type: gauge, unit: bool, v: ok, note: "device,address,adminstate,broadcast,operstate"}
  # Netstat (29 flat gauges; pattern node_netstat_<Proto>_*)
  - {root: node_netstat_Tcp_RetransSegs, type: gauge, unit: count, v: ok, note: "representative; full set per audit"}
  - {root: node_netstat_TcpExt_TCPSynRetrans, type: gauge, unit: count, v: ok}
  - {root: node_netstat_Udp_RcvbufErrors, type: gauge, unit: count, v: ok}
  # Sockstat (18 flat gauges; pattern node_sockstat_*)
  - {root: node_sockstat_sockets_used, type: gauge, unit: count, v: ok}
  - {root: node_sockstat_TCP_alloc, type: gauge, unit: count, v: ok}
  - {root: node_sockstat_TCP_tw, type: gauge, unit: count, v: ok}
  # Vmstat (7 counters)
  - {root: node_vmstat_oom_kill, type: counter, unit: count, v: ok}
  - {root: node_vmstat_pgfault, type: counter, unit: count, v: ok}
  - {root: node_vmstat_pgmajfault, type: counter, unit: count, v: ok}
  - {root: node_vmstat_pgpgin, type: counter, unit: count, v: ok}
  - {root: node_vmstat_pgpgout, type: counter, unit: count, v: ok}
  - {root: node_vmstat_pswpin, type: counter, unit: count, v: ok}
  - {root: node_vmstat_pswpout, type: counter, unit: count, v: ok}
  # Timex / time
  - {root: node_timex_offset_seconds, type: gauge, unit: seconds, v: ok}
  - {root: node_timex_maxerror_seconds, type: gauge, unit: seconds, v: ok}
  - {root: node_timex_estimated_error_seconds, type: gauge, unit: seconds, v: ok}
  - {root: node_timex_sync_status, type: gauge, unit: bool, v: ok}
  - {root: node_time_zone_offset_seconds, type: gauge, unit: seconds, v: ok, note: "time_zone=UTC"}
  # Softnet (per-CPU, cpu label)
  - {root: node_softnet_processed_total, type: counter, unit: count, v: ok}
  - {root: node_softnet_dropped_total, type: counter, unit: count, v: ok}
  - {root: node_softnet_times_squeezed_total, type: counter, unit: count, v: ok}
  # Conntrack / ARP
  - {root: node_nf_conntrack_entries, type: gauge, unit: count, v: ok}
  - {root: node_nf_conntrack_entries_limit, type: gauge, unit: count, v: ok}
  - {root: node_arp_entries, type: gauge, unit: count, v: ok, note: "device label; synth=one eth0 series (not per-ENI spray)"}
  # Load
  - {root: node_load1, type: gauge, unit: ratio, v: ok}
  - {root: node_load5, type: gauge, unit: ratio, v: ok}
  - {root: node_load15, type: gauge, unit: ratio, v: ok}
  # Filefd
  - {root: node_filefd_allocated, type: gauge, unit: count, v: ok}
  - {root: node_filefd_maximum, type: gauge, unit: count, v: ok}
  # Misc scalar
  - {root: node_boot_time_seconds, type: gauge, unit: seconds, v: ok}
  - {root: node_context_switches_total, type: counter, unit: count, v: ok}
  - {root: node_intr_total, type: counter, unit: count, v: ok}
  - {root: node_procs_running, type: gauge, unit: count, v: ok}
  - {root: node_textfile_scrape_error, type: gauge, unit: bool, v: ok}
  # process_* self-metrics
  - {root: process_cpu_seconds_total, type: counter, unit: seconds, v: ok}
  - {root: process_resident_memory_bytes, type: gauge, unit: bytes, v: ok}
  - {root: process_open_fds, type: gauge, unit: count, v: ok}
  - {root: process_max_fds, type: gauge, unit: count, v: ok}
note: "Integration-allowlist extras (node_md_disks*, node_systemd_*, node_memory_DirectMap*, node_network_transmit_multicast_total) deferred — EKS/Bottlerocket lack them; see upstream node-exporter integration allowlist for non-EKS scope."
```

---

## cAdvisor — `job=integrations/kubernetes/cadvisor`, instance=node hostname [slug: k8s-cadvisor]

> The `container_*`/`machine_*` cAdvisor vocabulary + physics is now SHARED via `internal/nodeexp`
> (this is the k8s profile, which adds `node`/`pod`/`namespace`/`container`). The standalone
> Docker lane uses the SAME lib with the native `name`/`image`/`id` scope only (no k8s labels) —
> see `signals/host.md [slug: host-docker]`.

Container-scoped series add `id` (cgroup path), `image`, `name` (containerd hash), `node`, `pod`,
`namespace`, `container` (high-card `id`/`name` flagged above).

The shared synthetic baseline memory model bounds total usage by the positive container memory
limit before projecting working set, RSS and cache. Neither Gaussian jitter, the load multiplier
nor the ordinary usage floor can override that budget, including a limit below the floor.
Usage may exceed the memory request; the request is not a usage ceiling. Component proportions
are synthetic modeling assumptions, not universal cAdvisor accounting identities. This bound
does not infer or activate an OOM incident. Memory projection preserves the existing random-draw
budget and unrelated filesystem values.

| metric | type | extra labels | note |
|---|---|---|---|
| `container_cpu_usage_seconds_total` | C | `cpu="total"` | ⚠ only `cpu="total"` — no per-core breakdown (normal for containerd/EKS) |
| `container_cpu_cfs_periods_total`, `_throttled_periods_total` | C | — | |
| `container_memory_working_set_bytes`, `_cache`, `_rss`, `_swap`(=0), `_usage_bytes` | gauge | — | |
| `container_fs_reads_bytes_total`, `_writes_bytes_total`, `_reads_total`, `_writes_total` | C | `device` | ⚠ synth device = representative `/dev/nvme0n1p1`; real {nvme0n1, nvme1n1, nvme2n1} |
| `container_network_{receive,transmit}_bytes_total`, `_packets_total`, `_packets_dropped_total` | C | `interface` (NO `container`) | **pod-scoped**; ⚠ synth `interface="eth0"` only; real eth0/eth1/eth2 |
| `machine_memory_bytes` | gauge | `node` (=instance) | 1/node |

⚠ `machine_cpu_cores` is in the chart allowlist but **absent from live data** on this EKS/containerd cluster — synth does NOT emit it (correct).

```yaml signals
family: cadvisor
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  job: integrations/kubernetes/cadvisor
  instance: <node-hostname>
  source: kubernetes
  # container-scoped series additionally carry: id, image, name, node, pod, namespace, container
  # pod-scoped network series carry: interface (NOT container)
metrics:
  - {root: container_cpu_usage_seconds_total, type: counter, unit: seconds, v: ok, note: "cpu=total only — no per-core breakdown (containerd/EKS)"}
  - {root: container_cpu_cfs_periods_total, type: counter, unit: count, v: ok}
  - {root: container_cpu_cfs_throttled_periods_total, type: counter, unit: count, v: ok}
  - {root: container_memory_working_set_bytes, type: gauge, unit: bytes, v: ok}
  - {root: container_memory_cache, type: gauge, unit: bytes, v: ok}
  - {root: container_memory_rss, type: gauge, unit: bytes, v: ok}
  - {root: container_memory_swap, type: gauge, unit: bytes, v: ok, note: "=0 on EKS"}
  - {root: container_memory_usage_bytes, type: gauge, unit: bytes, v: ok}
  - {root: container_fs_reads_bytes_total, type: counter, unit: bytes, v: ok, note: "device label; synth=/dev/nvme0n1p1"}
  - {root: container_fs_writes_bytes_total, type: counter, unit: bytes, v: ok}
  - {root: container_fs_reads_total, type: counter, unit: count, v: ok}
  - {root: container_fs_writes_total, type: counter, unit: count, v: ok}
  - {root: container_network_receive_bytes_total, type: counter, unit: bytes, v: ok, note: "pod-scoped; interface label (no container); synth=eth0 only"}
  - {root: container_network_transmit_bytes_total, type: counter, unit: bytes, v: ok}
  - {root: container_network_receive_packets_total, type: counter, unit: count, v: ok}
  - {root: container_network_transmit_packets_total, type: counter, unit: count, v: ok}
  - {root: container_network_receive_packets_dropped_total, type: counter, unit: count, v: ok}
  - {root: container_network_transmit_packets_dropped_total, type: counter, unit: count, v: ok}
  - {root: machine_memory_bytes, type: gauge, unit: bytes, v: ok, note: "node label (=instance); 1/node"}
```

---

## kubelet — `job=integrations/kubernetes/kubelet` (+ `/probes`, `/resources`) [slug: k8s-kubelet]

All carry `node`. Histograms emit `_bucket{le}` + `_sum` + `_count`.

- **Counts:** `kubelet_running_pods`, `kubelet_running_containers` (⚠ real adds `container_state` label —
  synth omits), `kubelet_node_name`.
- **Runtime ops (C, `operation_type`):** `kubelet_runtime_operations_total`, `_errors_total`(=0).
  Synthkit emits the plausible representative subset {create_container, start_container,
  stop_container, pull_image, remove_container, run_podsandbox}. Current kubelet source defines
  the complete possible set as {version, status, create_container, start_container, stop_container,
  remove_container, list_containers, container_status, update_container, reopen_container_log,
  exec_sync, exec, attach, run_podsandbox, stop_podsandbox, remove_podsandbox, podsandbox_status,
  list_podsandbox, container_stats, list_container_stats, podsandbox_stats, list_podsandbox_stats,
  port_forward, update_podsandbox_resources, update_runtime_config, list_images, image_status,
  pull_image, remove_image, image_fs_info, close, checkpoint_container, checkpoint_pod, restore_pod,
  get_container_events, list_metric_descriptors, list_podsandbox_metrics, runtime_config}. Provenance:
  Kubernetes `pkg/kubelet/metrics/cri/instrumented_services.go` at
  `b2ec8b6fefac451a2dedafc4dd71f2f16c7a6abe`, read 2026-09-06; every wrapper passes its literal to
  both counters. The 2026-08-25 k3d capture independently observed `run_podsandbox`. SK-99 resolved.
  ⚠ `kubelet_runtime_operations_duration_seconds` histogram does NOT exist (counters only).
- **Histograms (H):** `kubelet_cgroup_manager_duration_seconds` (`operation_type`),
  `kubelet_pleg_relist_duration_seconds`, `kubelet_pleg_relist_interval_seconds`,
  `kubelet_pod_start_duration_seconds`, `kubelet_pod_worker_duration_seconds` (`operation_type`). ✅ SK-7,
  re-confirmed against `reality-corpus/k8s/k3d-lab.json` (2026-08-27, SKT-0010.03):
  cgroup_manager/pleg_relist(_duration)/pleg_relist_interval/pod_worker use the **Prometheus client
  default seconds buckets** `[0.005,0.01,0.025,0.05,0.1,0.25,0.5,1,2.5,5,10]`;
  `kubelet_pod_start_duration_seconds` uses a **custom 25-boundary set**
  `[0.5,1,2,3,4,5,6,8,10,20,30,45,60,120,180,240,300,360,480,600,900,1200,1800,2700,3600]`.
  Synth emits the matching set for each — the SK-73 pod_start divergence is resolved.
- **Volume stats (`namespace, persistentvolumeclaim`):** `kubelet_volume_stats_{capacity,used,available}_bytes`,
  `_inodes`, `_inodes_used`, `_inodes_free` — capacity joins the shared `volEntry` so it agrees with
  `kube_persistentvolumeclaim_resource_requests_storage_bytes`.
- **Certs:** `kubelet_certificate_manager_server_ttl_seconds`, `kubelet_server_expiration_renew_errors`(=0).
  ⚠ real omits `kubelet_certificate_manager_client_ttl_seconds`/`_client_expiration_renew_errors`/
  `kubelet_node_config_error` (synth also omits — matches).
- **Build/storage/volume-manager (live-confirmed additions):** `kubernetes_build_info` (info: `build_date,
  compiler="gc", git_commit, git_tree_state="clean", git_version, go_version, major, minor,
  platform="linux/<arch>"`; 1/node), `volume_manager_total_volumes` (`plugin_name="kubernetes.io/csi",
  state` ∈ {actual_state_of_world, desired_state_of_world}), `storage_operation_duration_seconds_count` (C;
  `node`; `operation_name` ∈ {volume_mount, volume_unmount, unmount_device, verify_controller_attached_volume,
  volume_apply_access_control} (a reference cluster EBS-CSI recon 2026-06-16 — legacy in-tree `volume_attach` absent
  from the CSI path), `status="success"`, `volume_plugin="kubernetes.io/csi"`,
  `migrated="false"`). The 2026-08-30 k3d `alloy-default` refresh captured 22,219 RW1 series over
  300 seconds with this `_count` active, but no `_bucket`, `_sum`, histogram block, or `le` reached
  egress; retain the literal counter and do not choose bounds. ⚠ real `storage_operation_errors_total`
  not present (synth omits — matches).
- **Probes sub-family** (`job=integrations/kubernetes/probes`; **gated by `control_plane.kubelet_probes`, chart default OFF**):
  `prober_probe_total` **(C)** (`container, namespace, pod, pod_uid, probe_type, result="successful"`;
  `probe_type` ∈ {readiness, liveness, startup}; ⚠ `pod_uid` high-card), `prober_probe_duration_seconds`
  (H, `container, namespace, pod, probe_type`; default seconds buckets).
- **Resource sub-family** (`job=integrations/kubernetes/resources`): `node_cpu_usage_seconds_total` (C),
  `node_memory_working_set_bytes` (gauge) — node-level only.
- ⚠ `rest_client_requests_total` (`code, method, host`) appears on the REAL kubelet job (card 23) but in
  synth is emitted by the **cluster-autoscaler add-on** (§2.3), not the k8scluster construct.
  `go_goroutines` / `process_*` self-metrics on the real kubelet job are NOT emitted by the default
  permutation here. The explicitly selected P3 envelope below includes captured `go_goroutines`.

> **Recording rules / scrape meta (NOT construct output).** Under these jobs the live stack also returns
> `up`, `scrape_samples_scraped`, the `node_namespace_pod_container:*` and `cluster:namespace:pod_*` recording
> rules, and `asserts:*` series. These are Prometheus/Asserts pipeline artefacts, not exporter scrape output,
> and synth does not (and should not) emit them.

### Coverage-audit disposition — exporter self-metrics and kube-proxy components (2026-09-01)

The current corpus has **43 raw k8s `extra_metric` rows**, not the 41 in the
SKT-0021.03 prose.  The 2026-08-30 `alloy-default` refresh added
`process_network_receive_bytes_total` and `process_network_transmit_bytes_total`; they use the
same disposition as the other captured process self-metrics.  This table is the row-by-row
disposition, sourced from `reality-corpus/k8s/eks-live-readback.json` and
`reality-corpus/k8s/k3d-lab.json`.  It does not change either capture.

| Raw rows | Count | Verdict | Reason |
|---|---:|---|---|
| `kubeproxy_{conntrack_reconciler_sync,network_programming,sync_full_proxy_rules,sync_partial_proxy_rules,sync_proxy_rules}_duration_seconds_{bucket,count,sum}` | 15 | closed — already emitted | These are five classic-histogram families already emitted by `internal/construct/k8scluster/kubeproxy.go`. The EKS read-back retains their three Prometheus components as separate metric entries, while synth inventory folds them to their family base. This is producer-side component folding, not absent emission. |
| `go_gc_gogc_percent`, `go_gc_gomemlimit_bytes`, `go_info`, `go_memstats_alloc_bytes_total`, `go_memstats_buck_hash_sys_bytes`, `go_memstats_frees_total`, `go_memstats_gc_sys_bytes`, `go_memstats_heap_idle_bytes`, `go_memstats_heap_objects`, `go_memstats_heap_released_bytes`, `go_memstats_heap_sys_bytes`, `go_memstats_last_gc_time_seconds`, `go_memstats_mallocs_total`, `go_memstats_mcache_inuse_bytes`, `go_memstats_mcache_sys_bytes`, `go_memstats_mspan_inuse_bytes`, `go_memstats_mspan_sys_bytes`, `go_memstats_next_gc_bytes`, `go_memstats_other_sys_bytes`, `go_memstats_stack_inuse_bytes`, `go_memstats_stack_sys_bytes`, `go_memstats_sys_bytes`, `go_sched_gomaxprocs_threads` | 23 | deliberately out of scope | These are the kubelet/exporter process's Go runtime self-metrics. The construct models Kubernetes substrate telemetry, not the implementation-runtime telemetry of every scraped binary; this is the existing `go_goroutines` / `process_*` boundary above. |
| `process_network_receive_bytes_total`, `process_network_transmit_bytes_total`, `process_start_time_seconds`, `process_virtual_memory_bytes`, `process_virtual_memory_max_bytes` | 5 | deliberately out of scope | These are likewise process self-metrics, with no Kubernetes resource contract or construct-owned identity. The two network rows are the post-task capture addition that makes the current total 43. |

No k8s missing-family row is emitted by this disposition: 15 rows are closed as already
emitted and 28 are deliberate exporter-self-metric exclusions.  A future decision to model a
specific collector binary's runtime surface must introduce that binary's declared identity and
cannot borrow it from a sibling construct.

```yaml signals
family: kubelet
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  job: integrations/kubernetes/kubelet
  instance: <node-hostname>
  node: <node-hostname>
  source: kubernetes
metrics:
  - {root: kubelet_running_pods, type: gauge, unit: count, v: ok}
  - {root: kubelet_running_containers, type: gauge, unit: count, v: ok, note: "⚠ real adds container_state label; synth omits"}
  - {root: kubelet_node_name, type: gauge, unit: bool, v: ok}
  - {root: kubelet_runtime_operations_total, type: counter, unit: count, v: ok, note: "representative operation_type subset∈{create_container,start_container,stop_container,pull_image,remove_container,run_podsandbox}; complete source-defined set in prose above; source-verified 2026-09-06 (SK-99)"}
  - {root: kubelet_runtime_operations_errors_total, type: counter, unit: count, v: ok, note: "=0 at baseline"}
  # ⚠ kubelet_runtime_operations_duration_seconds does NOT exist (runtime ops are counters only)
  - {root: kubelet_cgroup_manager_duration_seconds, type: histogram, unit: seconds, v: ok, buckets: [0.005,0.01,0.025,0.05,0.1,0.25,0.5,1,2.5,5,10], note: "operation_type label; Prometheus default buckets"}
  - {root: kubelet_pleg_relist_duration_seconds, type: histogram, unit: seconds, v: ok, buckets: [0.005,0.01,0.025,0.05,0.1,0.25,0.5,1,2.5,5,10]}
  - {root: kubelet_pleg_relist_interval_seconds, type: histogram, unit: seconds, v: ok, buckets: [0.005,0.01,0.025,0.05,0.1,0.25,0.5,1,2.5,5,10], note: "confirmed via reality-corpus/k8s/k3d-lab.json 2026-08-27 (SKT-0010.03); matches Prometheus client defaults — resolves the SK-73 'assumed' note"}
  - {root: kubelet_pod_start_duration_seconds, type: histogram, unit: seconds, v: ok, buckets: [0.5,1,2,3,4,5,6,8,10,20,30,45,60,120,180,240,300,360,480,600,900,1200,1800,2700,3600], note: "corrected to the kubelet's real 25-boundary scheme; confirmed via reality-corpus/k8s/k3d-lab.json 2026-08-27 (SKT-0010.03) — SK-73 divergence resolved"}
  - {root: kubelet_pod_worker_duration_seconds, type: histogram, unit: seconds, v: ok, buckets: [0.005,0.01,0.025,0.05,0.1,0.25,0.5,1,2.5,5,10], note: "operation_type label"}
  - {root: kubelet_volume_stats_capacity_bytes, type: gauge, unit: bytes, v: ok, note: "namespace,persistentvolumeclaim labels"}
  - {root: kubelet_volume_stats_used_bytes, type: gauge, unit: bytes, v: ok}
  - {root: kubelet_volume_stats_available_bytes, type: gauge, unit: bytes, v: ok}
  - {root: kubelet_volume_stats_inodes, type: gauge, unit: count, v: ok}
  - {root: kubelet_volume_stats_inodes_used, type: gauge, unit: count, v: ok}
  - {root: kubelet_volume_stats_inodes_free, type: gauge, unit: count, v: ok}
  - {root: kubelet_certificate_manager_server_ttl_seconds, type: gauge, unit: seconds, v: ok}
  - {root: kubelet_server_expiration_renew_errors, type: gauge, unit: count, v: ok, note: "=0 at baseline"}
  - {root: kubernetes_build_info, type: gauge, unit: bool, v: ok, note: "info; build_date,compiler=gc,git_commit,git_tree_state=clean,git_version,go_version,major,minor,platform=linux/<arch>; 1/node"}
  - {root: volume_manager_total_volumes, type: gauge, unit: count, v: ok, note: "plugin_name=kubernetes.io/csi; state∈{actual_state_of_world,desired_state_of_world}"}
  - {root: storage_operation_duration_seconds_count, type: counter, unit: count, v: ok, note: "node; operation_name∈{volume_mount,volume_unmount,unmount_device,verify_controller_attached_volume,volume_apply_access_control} (a reference cluster EBS-CSI recon 2026-06-16; legacy volume_attach absent); status=success; volume_plugin=kubernetes.io/csi; migrated=false. 2026-08-30 k3d alloy-default, 300s, 22,219 RW1 series: active _count only; no _bucket, _sum, histogram block, or le reached egress; retain the literal counter and do not choose bounds"}

# Probes sub-family (job=integrations/kubernetes/probes)
# prober_probe_total: counter; container,namespace,pod,pod_uid(⚠ high-card),probe_type,result=successful; probe_type∈{readiness,liveness,startup}
# prober_probe_duration_seconds: histogram; container,namespace,pod,probe_type; default seconds buckets

# Resource sub-family (job=integrations/kubernetes/resources)
# node_cpu_usage_seconds_total: counter; node-level only
# node_memory_working_set_bytes: gauge; node-level only
```

---

## k8s-monitoring conformance / discovery series (I22) ✅ [slug: k8s-conformance]

The vendor Kubernetes Monitoring app lights up only with these exact discovery series. Constructs own
version canonicalization:

- `grafana_kubernetes_monitoring_build_info{cluster, k8s_cluster_name,
  job="integrations/kubernetes/kubernetes_monitoring_telemetry", instance="grafana-k8s-monitoring",
  namespace="monitoring", version}` = 1 (✅ observed real version=`4.1.5` — the Helm chart version,
  deployment-specific). Plugin status: `topk(1, group by(version)(…) OR vector(0))`>0.
- `alloy_build_info{cluster, k8s_cluster_name, job="integrations/alloy", instance="<pod-ip>:12345",
  namespace="infra", version, revision, goversion}` = 1. ⚠ `version` **MUST start with `"v"`** (status
  check regex `version=~"v.+"`). Emitted for EVERY enabled cluster. ✅ observed real values (staff stack):
  version=`v1.16.3`, revision=`1e2007e`, goversion=`go1.26.3` (real k8s-monitoring Alloy pods live in
  `namespace="monitoring"`; synthkit's fake-collector Alloy in §6 uses `namespace="infra"`).
- **OpenCost** (`job="integrations/opencost"`, instance = first node hostname). Gauges unless **(C)**.
  Metric-specific labels in `{}`; `uid` (k8s UUID) and `provider_id` join to KSM / EC2:
  - `opencost_build_info{version, revision}` (✅ observed real version=`1.120.3`/`85c87a3`; ⚠ synth emits
    constants `1.120.2`/`cb9a0cb` — known divergence).
  - `kubecost_cluster_info{provider="AWS", provisioner="EKS", region, id, name, clusterprofile="development"}`,
    `kubecost_cluster_management_cost{provisioner_name="EKS"}`, `kubecost_cluster_memory_working_set_bytes`.
  - `kubecost_http_requests_total` **(C)** `{code="200", method="GET", handler}` (handler ∈ {/metrics,/healthz})
    — the ONLY HTTP metric. ✅ SK-30: live OpenCost 1.120.3 does NOT emit `kubecost_http_response_size_bytes`/
    `_http_response_time_seconds` (DROPPED — synth omits, matching).
  - `kubecost_load_balancer_cost{namespace="envoy-gateway-system", service_name, ingress_ip, uid}` (synth IP in
    RFC 6598 100.64/10 space, matching real `100.124.x.y`), `kubecost_network_internet_egress_cost`,
    `_network_region_egress_cost`, `_network_zone_egress_cost` (no metric-specific labels).
  - Node cost (per node, shared label set `{arch, instance_type, node, provider_id, region, uid}`):
    `node_cpu_hourly_cost`, `node_ram_hourly_cost`, `node_total_hourly_cost`, `node_gpu_count`(=0),
    `node_gpu_hourly_cost`(=0), `kubecost_node_is_spot`(=0).
  - Container alloc (per pod `{container, namespace, node, pod, uid}`): `container_cpu_allocation`,
    `container_memory_allocation_bytes`, `container_gpu_allocation`(=0).
  - PV cost: `pv_hourly_cost{persistentvolume, provider_id(=EBS vol-id), volumename, uid}`,
    `pod_pvc_allocation{namespace, persistentvolume, persistentvolumeclaim, pod, uid}` (joins KSM PVC + kubelet volume_stats).
  - `label_*` bags (one series per workload): `deployment_match_labels{deployment, namespace, uid}`,
    `service_selector_labels{service, namespace, uid}`, `statefulSet_match_labels{statefulSet, namespace, uid}` —
    each plus a representative `label_app_kubernetes_io_name`/`label_app_kubernetes_io_component` pair (⚠ real
    sprays one `label_*` key per actual workload label; synth emits the structural shape, not the full spray).
- **Kepler** (`job="integrations/kepler"`): synth emits `kepler_exporter_build_info{version="release-0.7.12",
  revision}` (1/node), per-node **(C)** `kepler_node_{package,core,dram,platform}_joules_total`, and
  per-container **(C)** `kepler_container_joules_total` + `kepler_container_core_joules_total`
  (`{namespace, pod, container, node}`).
  > ✅ **Live reference (staff stack Kepler v0.8.0).** Real Kepler additionally emits `kepler_node_info`,
  > a `kepler_node_uncore_joules_total`, the full `kepler_container_{dram,package,platform,other,uncore}` set and
  > bpf counters (`kepler_container_{bpf_cpu_time_ms,bpf_*_irq,cpu_cycles,cpu_instructions,…}_total`), with
  > container labels `{container_id, container_name, container_namespace, pod_name, mode∈{dynamic,idle},
  > source="trained_power_model"}` (Graviton/arm64 = estimated, no RAPL). ⚠ synth currently emits the
  > **reduced set above (4 node + 2 container families)** and an older `release-0.7.12` version — known
  > divergence from the v0.8.0 reference. k8s-monitoring v4 `telemetryServices.kepler.deploy=true` deploys the
  > DaemonSet but does NOT auto-wire a scrape (real installs need a podMonitor/annotation scrape on `:9102`).

```yaml signals
family: k8s_conformance
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  source: kubernetes
metrics:
  # k8s-monitoring telemetry (job=integrations/kubernetes/kubernetes_monitoring_telemetry)
  - {root: grafana_kubernetes_monitoring_build_info, type: gauge, unit: bool, v: ok, note: "instance=grafana-k8s-monitoring; namespace=monitoring; version=Helm chart version e.g. 4.1.5"}
  # Alloy (job=integrations/alloy)
  - {root: alloy_build_info, type: gauge, unit: bool, v: ok, note: "instance=<pod-ip>:12345; namespace=infra; version MUST start with v; revision,goversion"}
  # OpenCost (job=integrations/opencost)
  - {root: opencost_build_info, type: gauge, unit: bool, v: assumed, note: "version,revision; synth=1.120.2/cb9a0cb vs real 1.120.3/85c87a3"}
  - {root: kubecost_cluster_info, type: gauge, unit: bool, v: ok, note: "provider=AWS,provisioner=EKS,region,id,name,clusterprofile=development"}
  - {root: kubecost_cluster_management_cost, type: gauge, unit: dollars_per_hour, v: ok, note: "provisioner_name=EKS"}
  - {root: kubecost_cluster_memory_working_set_bytes, type: gauge, unit: bytes, v: ok}
  - {root: kubecost_http_requests_total, type: counter, unit: count, v: ok, note: "code=200,method=GET,handler∈{/metrics,/healthz}; ONLY HTTP metric (SK-30)"}
  - {root: kubecost_load_balancer_cost, type: gauge, unit: dollars_per_hour, v: ok, note: "namespace,service_name,ingress_ip,uid"}
  - {root: kubecost_network_internet_egress_cost, type: gauge, unit: dollars_per_hour, v: ok}
  - {root: kubecost_network_region_egress_cost, type: gauge, unit: dollars_per_hour, v: ok}
  - {root: kubecost_network_zone_egress_cost, type: gauge, unit: dollars_per_hour, v: ok}
  - {root: node_cpu_hourly_cost, type: gauge, unit: dollars_per_hour, v: ok, note: "arch,instance_type,node,provider_id,region,uid"}
  - {root: node_ram_hourly_cost, type: gauge, unit: dollars_per_hour, v: ok}
  - {root: node_total_hourly_cost, type: gauge, unit: dollars_per_hour, v: ok}
  - {root: node_gpu_count, type: gauge, unit: count, v: ok, note: "=0"}
  - {root: node_gpu_hourly_cost, type: gauge, unit: dollars_per_hour, v: ok, note: "=0"}
  - {root: kubecost_node_is_spot, type: gauge, unit: bool, v: ok, note: "=0"}
  - {root: container_cpu_allocation, type: gauge, unit: cores, v: ok, note: "container,namespace,node,pod,uid"}
  - {root: container_memory_allocation_bytes, type: gauge, unit: bytes, v: ok}
  - {root: container_gpu_allocation, type: gauge, unit: count, v: ok, note: "=0"}
  - {root: pv_hourly_cost, type: gauge, unit: dollars_per_hour, v: ok, note: "persistentvolume,provider_id(=EBS vol-id),volumename,uid"}
  - {root: pod_pvc_allocation, type: gauge, unit: bytes, v: ok, note: "namespace,persistentvolume,persistentvolumeclaim,pod,uid"}
  - {root: deployment_match_labels, type: gauge, unit: bool, v: ok, note: "label_* bag; deployment,namespace,uid"}
  - {root: service_selector_labels, type: gauge, unit: bool, v: ok, note: "label_* bag; service,namespace,uid"}
  - {root: statefulSet_match_labels, type: gauge, unit: bool, v: ok, note: "label_* bag; statefulSet,namespace,uid"}
  # Kepler (job=integrations/kepler)
  - {root: kepler_exporter_build_info, type: gauge, unit: bool, v: assumed, note: "version=release-0.7.12; 1/node; ⚠ real v0.8.0 — known divergence"}
  - {root: kepler_node_package_joules_total, type: counter, unit: joules, v: ok}
  - {root: kepler_node_core_joules_total, type: counter, unit: joules, v: ok}
  - {root: kepler_node_dram_joules_total, type: counter, unit: joules, v: ok}
  - {root: kepler_node_platform_joules_total, type: counter, unit: joules, v: ok}
  - {root: kepler_container_joules_total, type: counter, unit: joules, v: ok, note: "namespace,pod,container,node"}
  - {root: kepler_container_core_joules_total, type: counter, unit: joules, v: ok}
```

---

## k8s events + manifests (→ Loki) — ScopeSubstrate [slug: k8s-events]

*Provenance: live the reference cluster eventhandler 2026-06-15.*

Two stream families per cluster (substrate — no blueprint label):

**Cluster events** (`job="integrations/kubernetes/eventhandler"`): logfmt body carrying
`kind/objectAPIversion/objectRV/eventRV/reportingcontroller/reportinginstance/sourcecomponent/sourcehost/reason/type/count/msg`.
Reason vocab (from live capture): `Scheduled`/`Pulling`/`Pulled`/`Created`/`Started`/`Killing` (Info);
`BackOff`/`FailedScheduling` (Warning — sparse, first pod only); `ScalingReplicaSet` (Deployment, Info).
Kubelet events have `kind=Pod` ONLY (never `kind=Deployment+kubelet`). `level ∈ {Info, Warning}`.
`name` and (for kubelet events) `node` are **STRUCTURED METADATA** on the Loki line (`loki.Line.Meta`),
NOT stream labels. `namespace` is omitted for cluster-scoped (Node) objects.

**Manifests** (`job="integrations/kubernetes/manifests"`): JSON body `{"apiVersion","kind","metadata":{"name","namespace"}}`.
Stream labels include `action` (`manifest`|`created`|`deleted`|`modified` — ⚠ NOT `sync`), `k8s_kind`
(`Pod`|`Deployment`|`StatefulSet`|`DaemonSet`), `k8s_namespace_name`. Structured metadata: `k8s_<kind>_name`
(`k8s_deployment_name` or `k8s_pod_name`).

```yaml signals
family: k8s_events
scope: substrate
sink: loki

streams:
  # --- Cluster events stream ---
  - stream_labels:
      cluster: <cluster-name>
      k8s_cluster_name: <cluster-name>
      job: integrations/kubernetes/eventhandler
      service_name: integrations/kubernetes/eventhandler
      source: kubernetes-events
      namespace: <namespace>      # omitted for cluster-scoped objects
      reason: Scheduled|Pulling|Pulled|Created|Started|Killing|BackOff|FailedScheduling|ScalingReplicaSet
      level: Info|Warning         # Warning is sparse (first pod only, idle baseline)
    structured_metadata:
      name: <object-name>         # pod name (kubelet events) or deployment (controller events)
      node: <node-hostname>       # kubelet events only; omitted for non-kubelet events
    body_fields:
      - logfmt: "kind objectAPIversion objectRV eventRV reportingcontroller reportinginstance sourcecomponent sourcehost reason type count msg"
    enums:
      reason_Info: [Scheduled, Pulling, Pulled, Created, Started, Killing, ScalingReplicaSet]
      reason_Warning: [BackOff, FailedScheduling]

  # --- Manifests stream ---
  - stream_labels:
      cluster: <cluster-name>
      k8s_cluster_name: <cluster-name>
      job: integrations/kubernetes/manifests
      service_name: integrations/kubernetes/manifests
      action: manifest|created|deleted|modified   # ⚠ NOT "sync"
      k8s_kind: Pod|Deployment|StatefulSet|DaemonSet
      k8s_namespace_name: <namespace>
    structured_metadata:
      k8s_deployment_name: <deploy-name>   # Deployment manifests
      k8s_pod_name: <pod-name>             # Pod manifests
    body_fields:
      - JSON: '{"apiVersion":"...","kind":"...","metadata":{"name":"...","namespace":"..."}}'
```

---

## k8s pod logs (two transports) — ScopeSubstrate [slug: k8s-pod-logs]

*Provenance: BOTH transports now live-captured at COLLECTOR EGRESS in the k3d lab, k8s-monitoring
4.4.0 — OTLP with `podLogsViaOpenTelemetry.enabled: true` 2026-08-25, and Loki-native with
`podLogsViaLoki.enabled: true` 2026-08-27 (`reality-corpus/k8s/k3d-lab.json`, `inventory.logs[]`,
`source: k8s_pod_logs`). DESTINATION-side stream labels for the OTLP transport live-verified on the
staff stack 2026-06-15 (SK-20).*

*The Loki-native block below was DOC-SOURCED until 2026-08-27 and the capture contradicted it in
four places — see "What the first working Loki capture changed" below. The capture receiver could
not decode Alloy's Loki wire form at all until SKT-0013.04 (it understood gzip+JSON, and a real
`loki.write` sends a snappy-compressed `logproto.PushRequest`), so for the entire prior life of the
k3d lab this transport was structurally invisible and its shape was never observed once.* The resource-vs-record split is established from the collector-contrib `container`
operator contract (`pkg/stanza/docs/operators/container.md`, read 2026-08-27), which puts the k8s
identity on the RESOURCE and `log.iostream`/`logtag` on the RECORD; the corpus schema flattens both
into one list and cannot express the split on its own.*

k8s-monitoring 4.x splits pod logs into two features and synthkit models both. `Features["pod_logs"]`
gates collection; `PodLogsMethod` is the CLUSTER-LEVEL transport selector, matching the
collector-level chart flag it models:

| `pod_logs_method` | chart feature | transport | synthkit lane |
|---|---|---|---|
| `opentelemetry` (default when `""`) | `podLogsViaOpenTelemetry` | OTLP logs → `/v1/logs` | `core.OTLPLogs` → `internal/sink/otlp` |
| `kubernetes_api` \| `loki` | `podLogsViaLoki` | Loki push → `/loki/api/v1/push` | `core.Logs` → `internal/sink/loki` |
| `none` \| `objects` | — | none (`objects` deferred) | — |

One line per pod×container per tick. Both transports carry IDENTICAL content — switching transport
changes the observable shape and never adds, drops or alters a log line.

**Naming.** The OTLP wire carries dotted OTel names beside the flat `cluster` and
`app_kubernetes_io_name`. That mix is real and deliberate on the collector's part; it reaches the
gateway verbatim. An absent dimension is OMITTED, never `""` — the corpus contains a pod with no
`k8s.deployment.name`, no `app_kubernetes_io_name` and no `k8s.node.name`.

**Not sent.** `log.file.path` (the `container` parser can add it; the capture has no such key) and
`k8s.pod.uid` (on the chart's `default-remove-lists/resource-attributes.yaml`).

**Severity.** `severity_number`/`severity_text` are NOT set: the captured pipeline runs the filelog
`container` parser with no severity parser, and Loki derives `detected_level` from the body.
`v: PENDING` — the corpus log schema has no severity field, so absence is inferred from the pipeline
contract, not observed (cantfind SK-98).

### What the first working Loki capture changed

Four corrections to the previously doc-sourced Loki block, each observed at egress on 2026-08-27:

| | Was documented | Captured reality |
|---|---|---|
| `pod` | a stream label (and metadata) | **structured metadata only** — an index-cardinality choice, since a pod name churns on every restart |
| `service_instance_id` | a stream label (and metadata) | **structured metadata only** |
| `detected_level` | a stream label | **absent at egress** — Loki derives it destination-side, exactly as the OTLP block already said |
| `flags` | absent | **present** — the CRI partial/full marker, the Loki-path spelling of `logtag` |

`k8s_cluster_name` is also on the wire and the doc block omitted it, and the documented metadata
key `k8s_pod_name` does not exist on this transport — the key is `pod`.

**synthkit's Loki pod-log lane does not match any of this.** It emits `k8s_namespace_name`,
`k8s_pod_name`, `k8s_container_name` and `log_iostream` as stream labels where the collector emits
`namespace`, `container` and `stream`; it emits `detected_level` and `service_instance_id` as stream
labels, which the collector does not; it emits no `job` and no `flags`; and it emits no structured
metadata at all. That is a real emission defect, not a permutation difference — synthkit models this
exact lane behind `pod_logs_method` — and it was invisible for the whole prior life of the k3d lab
because nothing could decode the transport. It is now the one new contradiction the fidelity gate
reports, and it is tracked as SKT-0013.08.

**Selectable native-OTLP collector profile.** The cluster setting
`k8s_monitoring.pod_logs_collector` accepts empty or `k8s_monitoring` for the existing
Alloy shape, and `otel_collector` for the independently captured resource shape in
`reality-corpus/logs/k3d-lab-otel-receivers.json` (2026-08-27, Alloy v1.18.0 as
`otelcol`). Other values fail load. The OTel profile requires an emitting
`pod_logs_method: opentelemetry`; active `loki` and `kubernetes_api` combinations
fail load. Disabled `none` and deferred `objects` methods retain an inert selector.

The new profile retains the nine shared keys in the OTLP block below, omits `cluster`
and `app_kubernetes_io_name`, and adds `container.image.name`, `container.image.tag`,
`k8s.cluster.uid`, `k8s.container.restart_count`, `k8s.pod.start_time`, `k8s.pod.uid`,
`k8s.replicaset.name`, `k8s.replicaset.uid` and `service.version`. This is an 18-key
union and the full scheduled Deployment-owned entry set. Ownerless and non-Deployment
records remain present with inapplicable owner keys omitted; unscheduled records omit
the node key. No StatefulSet or DaemonSet keys are invented to expand the captured set.
Identities join the existing native pod and ReplicaSet helpers. Image/tag/version and
pod start time follow existing native fixture conventions; restart count uses the
existing steady-state zero baseline and does not represent accumulated incident restarts.
All added attributes remain OTLP resource metadata. Selecting this profile does not
itself declare the whole `otel-receivers` permutation modelled. The inventory exporter
now declares that permutation and preserves each emitted collector profile separately
for source-scoped comparison. `k8s-otel-native` exercises the OTel Collector profile;
ordinary blueprints retain the Kubernetes Monitoring default. Collector attribution is
internal inventory provenance and adds no wire attribute. See the
[collector comparison contract](../reality-corpus/README.md#collector-specific-pod-log-inventory).

**Instrumentation scope.** EMPTY. A non-empty scope name would surface as a `scope_name`
structured-metadata key at Loki, and the capture has none — so the synth does NOT apply the
`"synthkit"` scope fallback the traces/metrics OTLP lanes use.

```yaml signals
family: k8s_pod_logs
scope: substrate

# -- Transport A: OTLP logs (pod_logs_method: opentelemetry; chart podLogsViaOpenTelemetry) --
# Live-captured at collector egress, k3d lab, k8s-monitoring 4.4.0, 2026-08-25.
transport_otlp:
  sink: otlp
  path: /v1/logs
  resource_attributes:
    cluster: <cluster-name>
    k8s.cluster.name: <cluster-name>
    k8s.namespace.name: <namespace>
    k8s.pod.name: <pod-name>
    k8s.container.name: <container-name>
    k8s.node.name: <node-hostname>            # omitted when the pod has no node
    k8s.deployment.name: <deploy-name>        # omitted when the pod has no Deployment owner
    app_kubernetes_io_name: <deploy-name>     # flat; from the app.kubernetes.io/name pod label
    service.name: <deploy-name>               # alignServiceNameWithOTelSemConv
    service.namespace: <namespace>
    service.instance.id: "<ns>.<pod-name>.<container>"
  record_attributes:
    log.iostream: stdout|stderr
    logtag: F|P
  severity_number: unset        # no severity parser in the captured pipeline (v: PENDING, SK-98)
  severity_text: unset
  scope: ""                     # empty; a name would appear as scope_name structured metadata
  # DESTINATION-side observable. Config-dependent -- do NOT treat as a fixed contract.
  promotion:
    rule: >
      Only RESOURCE attributes are promotion candidates. Promoted keys are sanitised (dots ->
      underscores), so k8s.pod.name on the wire reads as k8s_pod_name in a Loki query. Every
      record attribute, and every non-promoted resource attribute, becomes structured metadata.
      Loki adds a derived detected_level that is never sent.
    reference_allowlist:        # labelsToKeep, reference k8s-monitoring values.yaml
      [app.kubernetes.io/name, container, instance, job, level, namespace, service.name,
       service.namespace, deployment.environment, deployment.environment.name,
       k8s.namespace.name, k8s.deployment.name, k8s.statefulset.name, k8s.daemonset.name,
       k8s.cronjob.name, k8s.job.name, k8s.node.name]
    observed_stream_labels:     # SK-20, staff stack 2026-06-15, a DIFFERENT destination config
      [cluster, k8s_cluster_name, k8s_namespace_name, k8s_pod_name, k8s_container_name,
       k8s_node_name, k8s_deployment_name, app_kubernetes_io_name, service_name,
       service_namespace, service_instance_id, detected_level]
    observed_structured_metadata: [log_iostream, logtag]
    # log_iostream and logtag are RECORD attributes on the wire, so they are NEVER stream labels
    # on this transport — only resource attributes are promotion candidates. They appear in a
    # Loki query as structured metadata, which reads similarly but is not indexed. The Loki-native
    # transport below is the one that puts a `stream` label on the wire.
    # No `job` label on this path.

# -- Transport B: Loki-native push (pod_logs_method: kubernetes_api|loki; chart podLogsViaLoki) --
# LIVE-CAPTURED at collector egress, k3d lab, k8s-monitoring 4.4.0, 2026-08-27. This block was
# doc-sourced before that capture and was wrong in four places; the deltas are listed under
# "What the first working Loki capture changed".
transport_loki:
  sink: loki
  path: /loki/api/v1/push
  stream_labels:
    cluster: <cluster-name>
    k8s_cluster_name: <cluster-name>
    namespace: <namespace>
    container: <container-name>
    job: "<namespace>/<container>"
    app_kubernetes_io_name: <deploy-name>   # omitted when the pod has no Deployment owner
    service_name: <deploy-name>             # omitted when the pod has no Deployment owner
    service_namespace: <namespace>
    stream: stdout|stderr
    flags: F|P                              # the CRI partial/full marker, `logtag` on the OTLP path
  structured_metadata:
    pod: <pod-name>                         # NOT a stream label: pod name churns on every restart
    service_instance_id: "<ns>.<pod-name>.<container>"
  # detected_level is DESTINATION-derived and is NOT on the wire, exactly as on the OTLP path.

body: '<RFC3339> level=info msg="request handled" path=/healthz status=200'
note: >
  objects method deferred (not implemented). Both transports project the same content set
  (namespace, pod, container, body) -- switching transport never adds or drops a line.
```


---

## k8s node logs (→ Loki) — ScopeSubstrate [slug: k8s-node-logs]

*Provenance: live the reference cluster journal (Bottlerocket OS) 2026-06-15. Non-Bottlerocket units doc-sourced (v: PENDING).*

Gated by `Features["node_logs"]`. One stream per node×unit. Journal-unit content varies by node OS.

**Bottlerocket** (live-confirmed): units `host-containers@control.service` (level=`INFO`) and `init.scope`
(level=`UNKNOWN`). **Other OS** (non-Bottlerocket, doc-sourced): units `kubelet.service` + `containerd.service`
(level=`INFO`) — `v: PENDING` (no live Linux EKS node journal capture yet; see cantfind.md SK-50).

Note: `level` values are UPPERCASE (not lowercase). `service_name` mirrors the `unit` label.

```yaml signals
family: k8s_node_logs
scope: substrate
sink: loki
stream_labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  job: integrations/kubernetes/journal
  instance: <node-hostname>
  source: journal
  unit: <systemd-unit>
  service_name: <systemd-unit>   # mirrors unit
  level: INFO|UNKNOWN            # UPPERCASE; INFO for most units; UNKNOWN for init.scope
  detected_level: info          # Loki lowercase auto-detected level; OMITTED when level=UNKNOWN (live the reference cluster 2026-06-15)
enums:
  unit_bottlerocket: ["host-containers@control.service", "init.scope"]
  level_bottlerocket: {host-containers@control.service: INFO, init.scope: UNKNOWN}
  unit_other: ["kubelet.service", "containerd.service"]   # v: PENDING — non-Bottlerocket
  level_other: INFO    # v: PENDING
note: "Bottlerocket units live-confirmed 2026-06-15; non-Bottlerocket units PENDING (see SK-50)"
```

---

## kube-proxy (→ Mimir) — ScopeSubstrate [slug: k8s-kube-proxy]

*Provenance: live-evidenced the reference cluster 2026-06-15 (EXCEPT histogram bucket boundaries — see cantfind.md SK-51).
The 2026-08-27 `gcx_live_readback` confirms this job has no `source` label and that
`kubeproxy_conntrack_reconciler_deleted_entries_total` carries `ip_family="IPv4"`.*
Gated by `control_plane.kube_proxy` (default depends on cluster config). Per node,
`instance=<node.PrivateIP>:10249`, `job="integrations/kubernetes/kube-proxy"`.*

```yaml signals
family: kube_proxy
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  job: integrations/kubernetes/kube-proxy
  instance: <nodePrivateIP>:10249    # one per node
metrics:
  # Histograms — ip_family ∈ {IPv4,IPv6} × histogram; the captured conntrack reconciler uses IPv4
  - {root: kubeproxy_sync_proxy_rules_duration_seconds, type: histogram, unit: seconds, v: ok, note: "ip_family ∈ {IPv4,IPv6}; buckets v: PENDING (see SK-51)"}
  - {root: kubeproxy_sync_full_proxy_rules_duration_seconds, type: histogram, unit: seconds, v: ok, note: "ip_family; buckets PENDING"}
  - {root: kubeproxy_sync_partial_proxy_rules_duration_seconds, type: histogram, unit: seconds, v: ok, note: "ip_family; buckets PENDING"}
  - {root: kubeproxy_network_programming_duration_seconds, type: histogram, unit: seconds, v: ok, note: "ip_family; buckets PENDING"}
  - {root: kubeproxy_conntrack_reconciler_sync_duration_seconds, type: histogram, unit: seconds, v: ok, note: "ip_family=IPv4 (gcx_live_readback 2026-08-27); buckets PENDING"}
  # Gauges — ip_family × table ∈ {filter,nat} where applicable
  - {root: kubeproxy_sync_proxy_rules_last_timestamp_seconds, type: gauge, unit: seconds, v: ok, note: "ip_family"}
  - {root: kubeproxy_sync_proxy_rules_last_queued_timestamp_seconds, type: gauge, unit: seconds, v: ok, note: "ip_family"}
  - {root: kubeproxy_sync_proxy_rules_iptables_last, type: gauge, unit: count, v: ok, note: "ip_family × table ∈ {filter,nat}"}
  - {root: kubeproxy_sync_proxy_rules_endpoint_changes_pending, type: gauge, unit: count, v: ok}
  - {root: kubeproxy_sync_proxy_rules_service_changes_pending, type: gauge, unit: count, v: ok}
  # Counters
  - {root: kubeproxy_sync_proxy_rules_iptables_total, type: counter, unit: count, v: ok, note: "ip_family × table"}
  - {root: kubeproxy_sync_proxy_rules_no_local_endpoints_total, type: counter, unit: count, v: ok, note: "ip_family × traffic_policy ∈ {external,internal}"}
  - {root: kubeproxy_sync_proxy_rules_endpoint_changes_total, type: counter, unit: count, v: ok}
  - {root: kubeproxy_sync_proxy_rules_service_changes_total, type: counter, unit: count, v: ok}
  - {root: kubeproxy_conntrack_reconciler_deleted_entries_total, type: counter, unit: count, v: ok, note: "=0 at baseline; ip_family=IPv4 (gcx_live_readback 2026-08-27)"}
  - {root: kubeproxy_iptables_ct_state_invalid_dropped_packets_total, type: counter, unit: count, v: ok, note: "=0 at baseline"}
  - {root: kubeproxy_iptables_localhost_nodeports_accepted_packets_total, type: counter, unit: count, v: ok, note: "=0 at baseline"}
  - {root: rest_client_requests_total, type: counter, unit: requests, v: ok, note: "code=200,method=GET,host=<apiserver>:443"}
  # Build info
  - {root: kubernetes_build_info, type: gauge, unit: info, v: ok, note: "same label shape as kubelet; build_date,compiler,git_commit,git_tree_state,git_version,go_version,major,minor,platform"}
enums:
  ip_family: [IPv4, IPv6]
  table: [filter, nat]
  traffic_policy: [external, internal]
note: "no source label (gcx_live_readback 2026-08-27); histogram buckets v: PENDING — see SK-51"
```

---

## kube-apiserver (→ Mimir) — ScopeSubstrate [slug: k8s-apiserver]

*Provenance: ✅ LIVE-CAPTURED on a live reference EKS cluster EKS 2026-06-15 (apiServer scrape enabled — EKS DOES expose
the apiserver `/metrics` endpoint; 430 distinct families seen, synth emits a representative subset). Label
KEYS are live-verified (v: ok); histogram bucket boundaries still PENDING (SK-52). Opt-in via
`control_plane.api_server` (default OFF). `job="integrations/kubernetes/kube-apiserver"`. Real series also
carry ambient `namespace="default"`, `service="kubernetes"`, `instance=<apiserverIP>:443`, `source` — synth
emits the representative job/instance form.*

```yaml signals
family: kube_apiserver
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  job: integrations/kubernetes/kube-apiserver
  instance: kubernetes.default.svc:443
metrics:
  - {root: apiserver_request_total, type: counter, unit: requests, v: ok, note: "live labels: verb,code,component=apiserver,group(empty→omitted for core),version,resource,scope∈{cluster,namespace,resource}"}
  - {root: apiserver_request_duration_seconds, type: histogram, unit: seconds, v: ok, note: "verb,resource,scope; bucket boundaries PENDING (SK-52)"}
  - {root: apiserver_current_inflight_requests, type: gauge, unit: count, v: ok, note: "request_kind ∈ {mutating,readOnly} (live-confirmed)"}
  - {root: workqueue_adds_total, type: counter, unit: count, v: ok, note: "name=<controller>"}
  - {root: workqueue_depth, type: gauge, unit: count, v: ok}
  - {root: workqueue_queue_duration_seconds, type: histogram, unit: seconds, v: ok, note: "buckets PENDING"}
  - {root: workqueue_work_duration_seconds, type: histogram, unit: seconds, v: ok, note: "buckets PENDING"}
  - {root: rest_client_requests_total, type: counter, unit: requests, v: ok, note: "live: code∈{200,201,403,404,409,429,500,<error>}, method∈{GET,POST,PUT,PATCH,DELETE}, host=<EKS endpoint>"}
  - {root: etcd_request_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,group,instance,job,k8s_cluster_name,le,namespace,operation,resource,service,source; buckets [0.005,0.025,0.05,0.1,0.2,0.4,0.6,0.8,1,1.25,1.5,2,3,4,5,6,8,10,15,20,30,45,60]"}
note: "label keys live-verified on EKS 2026-06-15 (SK-52); etcd_request_duration_seconds RKE2 bounds observed 2026-09; apiserver_request_duration_seconds bounds remain PENDING"
```

---

## kube-scheduler (→ Mimir) — ScopeSubstrate [slug: k8s-scheduler]

*Provenance: RKE2 2026-09 observed the three emitted scheduler roots marked below; EKS 2026-09 also
observed them under `job="kube-scheduler"`. The prior EKS-unreachable conclusion was false.
Unmarked rows remain `v: PENDING`. Opt-in via `control_plane.kube_scheduler` (default OFF).
`job="kube-scheduler"`, `instance="kube-scheduler:10259"`.*

```yaml signals
family: kube_scheduler
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  job: kube-scheduler
  instance: kube-scheduler:10259
metrics:
  - {root: scheduler_scheduling_attempt_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 and EKS 2026-09; labels cloud,cluster,instance,job,k8s_cluster_name,le,profile,result; buckets [0.001,0.002,0.004,0.008,0.016,0.032,0.064,0.128,0.256,0.512,1.024,2.048,4.096,8.192,16.384]"}
  - {root: scheduler_pending_pods, type: gauge, unit: count, v: observed, note: "observed RKE2 and EKS 2026-09; queue ∈ {active,backoff,unschedulable,gated}"}
  - {root: scheduler_schedule_attempts_total, type: counter, unit: count, v: observed, note: "observed RKE2 and EKS 2026-09; labels cloud,cluster,instance,job,k8s_cluster_name,profile,result; EKS instrument type unknown, existing emitter type retained"}
  - {root: scheduler_event_handling_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,event,instance,job,k8s_cluster_name,le; buckets [0.0001,0.0002,0.0004,0.0008,0.0016,0.0032,0.0064,0.0128,0.0256,0.0512,0.1024,0.2048]"}
  - {root: scheduler_framework_extension_point_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,extension_point,instance,job,k8s_cluster_name,le,profile,status; buckets [0.0001,0.0002,0.0004,0.0008,0.0016,0.0032,0.0064,0.0128,0.0256,0.0512,0.1024,0.2048]"}
  - {root: scheduler_plugin_execution_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,extension_point,instance,job,k8s_cluster_name,le,plugin,status; buckets [0.00001,0.000015000000000000002,0.000022500000000000005,0.00003375000000000001,0.00005062500000000001,0.00007593750000000002,0.00011390625000000003,0.00017085937500000006,0.0002562890625000001,0.00038443359375000017,0.0005766503906250003,0.0008649755859375004,0.0012974633789062506,0.0019461950683593758,0.0029192926025390638,0.004378938903808595,0.006568408355712893,0.009852612533569338,0.014778918800354007,0.02216837820053101]"}
  - {root: scheduler_pod_scheduling_attempts, type: histogram, unit: count, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,instance,job,k8s_cluster_name,le; buckets [1,2,4,8,16]"}
  - {root: scheduler_pod_scheduling_sli_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels attempts,cloud,cluster,instance,job,k8s_cluster_name,le; buckets [0.01,0.02,0.04,0.08,0.16,0.32,0.64,1.28,2.56,5.12,10.24,20.48,40.96,81.92,163.84,327.68,655.36,1310.72,2621.44,5242.88]"}
  - {root: scheduler_preemption_victims, type: histogram, unit: count, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,instance,job,k8s_cluster_name,le; buckets [1,2,4,8,16,32,64]"}
  - {root: scheduler_queueing_hint_execution_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,event,hint,instance,job,k8s_cluster_name,le,plugin; buckets [0.00001,0.000015000000000000002,0.000022500000000000005,0.00003375000000000001,0.00005062500000000001,0.00007593750000000002,0.00011390625000000003,0.00017085937500000006,0.0002562890625000001,0.00038443359375000017,0.0005766503906250003,0.0008649755859375004,0.0012974633789062506,0.0019461950683593758,0.0029192926025390638,0.004378938903808595,0.006568408355712893,0.009852612533569338,0.014778918800354007,0.02216837820053101]"}
  - {root: scheduler_scheduling_algorithm_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,instance,job,k8s_cluster_name,le; buckets [0.001,0.002,0.004,0.008,0.016,0.032,0.064,0.128,0.256,0.512,1.024,2.048,4.096,8.192,16.384]"}
  - {root: workqueue_depth, type: gauge, unit: count, v: PENDING, note: "name=DynamicConfigMap"}
  - {root: workqueue_adds_total, type: counter, unit: count, v: PENDING}
  - {root: rest_client_requests_total, type: counter, unit: requests, v: PENDING, note: "code,method,host"}
note: "observed scheduler rows use RKE2 and EKS 2026-09 evidence; remaining rows stay PENDING. See SK-53"
```

### Coverage-audit disposition - RKE2 scheduler 2026-09

| Raw row | Verdict | Evidence |
|---|---|---|
| `scheduler_cache_size` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `scheduler_goroutines` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `scheduler_inflight_events` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `scheduler_plugin_evaluation_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `scheduler_preemption_attempts_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `scheduler_queue_incoming_pods_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `scheduler_unschedulable_pods` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |

---

## kube-controller-manager (→ Mimir) — ScopeSubstrate [slug: k8s-controller-manager]

*Provenance: EKS 2026-09 observed the two marked controller-manager workqueue histograms under
`job="kube-controller-manager"`; the prior EKS-unreachable conclusion was false. Asserts and service
labels are read-path enrichment, not emitter labels. Other rows remain `v: PENDING`. Opt-in via
`control_plane.kube_controller_manager` (default OFF).
`job="kube-controller-manager"`, `instance="kube-controller-manager:10257"`.*

```yaml signals
family: kube_controller_manager
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  job: kube-controller-manager
  instance: kube-controller-manager:10257
metrics:
  - {root: workqueue_adds_total, type: counter, unit: count, v: PENDING, note: "name ∈ {node,replicaset,daemonset,deployment,disruption}"}
  - {root: workqueue_depth, type: gauge, unit: count, v: PENDING}
  - {root: workqueue_queue_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed EKS 2026-09; emitter labels cluster,instance,job,k8s_cluster_name,le,name; buckets [1e-8,1e-7,1e-6,1e-5,1e-4,0.001,0.01,0.1,1,2,4,6,8,10,15]"}
  - {root: workqueue_work_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed EKS 2026-09; emitter labels cluster,instance,job,k8s_cluster_name,le,name; buckets [1e-8,1e-7,1e-6,1e-5,1e-4,0.001,0.01,0.1,1,2,4,6,8,10,15]"}
  - {root: workqueue_retries_total, type: counter, unit: count, v: PENDING, note: "=0 at baseline"}
  - {root: rest_client_requests_total, type: counter, unit: requests, v: PENDING, note: "code,method,host"}
enums:
  name: [node, replicaset, daemonset, deployment, disruption]
note: "two workqueue histogram rows are observed on EKS 2026-09; remaining rows stay PENDING. See SK-53"
```

---

## windows_exporter (→ Mimir) — ScopeSubstrate [slug: k8s-windows-exporter]

> The `windows_*` metric vocabulary + physics is now SHARED via `internal/nodeexp` (this is the
> k8s profile, `job="integrations/windows-exporter"` — **hyphen**). The standalone host fleet uses
> the SAME lib with `job="integrations/windows_exporter"` (**underscore**) — see
> `signals/host.md [slug: host-windows]`.

*Provenance: ✅ LIVE-CAPTURED 2026-06-15 from a real k8s-monitoring windows-exporter on a Windows
Server 2022 EKS node (live reference). The chart's DEFAULT enabled collectors are cpu,container,logical_disk,
memory,net,os — so windows_cs_* (computer-system) and windows_system_* collectors are NOT enabled and
their families do NOT exist; windows_os_* exposes only windows_os_info / windows_os_hostname (not
visible_memory). Names + label shapes below are live-verified (v: ok); values are representative.
OS=windows nodes only; `instance=<node-hostname>`; ambient labels only. `job="integrations/windows-exporter"`
(hyphenated). NOTE: getting these to flow end-to-end to Grafana Cloud also needs the Windows host
firewall opened for the exporter port :9182 (the scrape times out otherwise — up=0).*

Note: `kube_node_labels{label_kubernetes_io_os="windows"}` identifies Windows nodes via KSM.

```yaml signals
family: windows_exporter
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  source: kubernetes
  job: integrations/windows-exporter    # ⚠ hyphenated (load-bearing)
  instance: <node-hostname>             # OS=windows nodes only; NO pod/namespace/container labels
metrics:
  # CPU (cpu collector)
  - {root: windows_cpu_time_total, type: counter, unit: seconds, v: ok, note: "core=\"<group>,<core>\" e.g. \"0,0\" × mode ∈ {idle,user,privileged,interrupt,dpc}"}
  - {root: windows_cpu_logical_processor, type: gauge, unit: count, v: ok, note: "no labels (live; replaces cs-collector windows_cs_logical_processors)"}
  # Memory (memory collector)
  - {root: windows_memory_physical_total_bytes, type: gauge, unit: bytes, v: ok, note: "replaces cs windows_cs_physical_memory_bytes"}
  - {root: windows_memory_available_bytes, type: gauge, unit: bytes, v: ok}
  - {root: windows_memory_physical_free_bytes, type: gauge, unit: bytes, v: ok}
  - {root: windows_memory_committed_bytes, type: gauge, unit: bytes, v: ok}
  # OS (os collector — info only; NO windows_os_visible_memory_bytes)
  - {root: windows_os_info, type: gauge, unit: info, v: ok, note: "=1; labels product,version,major_version,minor_version,build_number,revision"}
  - {root: windows_os_hostname, type: gauge, unit: info, v: ok, note: "=1; label hostname"}
  # Disk (logical_disk collector, per volume)
  - {root: windows_logical_disk_size_bytes, type: gauge, unit: bytes, v: ok, note: "volume label e.g. C:"}
  - {root: windows_logical_disk_free_bytes, type: gauge, unit: bytes, v: ok}
  - {root: windows_logical_disk_read_bytes_total, type: counter, unit: bytes, v: ok, note: "volume label"}
  - {root: windows_logical_disk_write_bytes_total, type: counter, unit: bytes, v: ok}
  # Network (net collector, per NIC — friendly adapter name)
  - {root: windows_net_bytes_received_total, type: counter, unit: bytes, v: ok, note: "nic label = adapter friendly name"}
  - {root: windows_net_bytes_sent_total, type: counter, unit: bytes, v: ok}
  - {root: windows_net_packets_received_total, type: counter, unit: count, v: ok}
  # NOT emitted (collector disabled in default k8s-monitoring): windows_cs_* (cs), windows_system_* (system)
  # NOT modelled: windows_container_* (container collector — pod-scoped, carries high-card container_id)
enums:
  cpu_mode: [idle, user, privileged, interrupt, dpc]
  volume: ["C:"]
  nic: ["Amazon Elastic Network Adapter"]
note: "live-verified 2026-06-15 (SK-54 resolved); default collectors cpu/container/logical_disk/memory/net/os — cs+system NOT enabled"
```

---

## Addon pod correlation — SubstrateWorkloads join model `[slug: k8s-addon-pod-correlation]`

*Provenance: k8saddon helpers (`internal/construct/k8saddon/`), live a live reference EKS cluster capture 2026-06-16. Applies to ALL k8s-addon constructs (certmanager, coredns, extdns, lbc, karpenter, argocd, envoygateway).*

### How addon metrics join to KSM series

Addon constructs emit metrics stamped with the per-pod identity labels below. These labels make the addon metric series JOIN-COMPATIBLE with `kube_pod_*` (KSM) and `kube_pod_container_info` series emitted by the `k8s_cluster` construct:

| Label | Value form | Join target |
|---|---|---|
| `pod` | `<workload>-<hash>` (or `<statefulset>-<ordinal>` for StatefulSets) | `kube_pod_info.pod` |
| `namespace` | ns the addon runs in | `kube_pod_info.namespace` |
| `container` | the scraped container name (see table below) | `kube_pod_container_info.container` |
| `instance` | `<podIP>:<scrapePort>` | `kube_pod_info.pod_ip` (join fragment) |
| `node` | node hostname | `kube_pod_info.node` |

**`kube_pod_info` carries `pod_ip` and `host_ip` labels (live-confirmed 2026-06-16)** — these are the IP fields that enable the `instance=<podIP>:<port>` → `pod_ip` join. `kube_pod_info.pod_ip` is the raw IP (no port); synthkit's `instance` label adds the `:port` suffix per Prometheus scrape convention.

### Per-addon container names (`kube_pod_container_info.container`)

| Addon construct | Deployment/Workload | Container name (scraped) | Notes |
|---|---|---|---|
| `coredns` | `coredns` | `coredns` | One container per pod |
| `lbc` | `aws-load-balancer-controller` | `aws-load-balancer-controller` | |
| `external_dns` | `external-dns` | `external-dns` | |
| `cert_manager` | `cert-manager` | `cert-manager-controller` | ⚠ container ≠ deployment name |
| `cert_manager` | `cert-manager-cainjector` | `cert-manager-cainjector` | |
| `cert_manager` | `cert-manager-webhook` | `cert-manager-webhook` | |
| `karpenter` | `karpenter` | `controller` | ⚠ container ≠ deployment name |
| `argocd` | `argocd-application-controller` | `application-controller` | StatefulSet |
| `argocd` | `argocd-applicationset-controller` | `applicationset-controller` | |
| `argocd` | `argocd-server` | `server` | |
| `argocd` | `argocd-repo-server` | `repo-server` | |
| `argocd` | `argocd-redis` | `redis` (process) + `metrics` (redis_exporter sidecar) | `StampPodsContainer(container="metrics")` for the exporter |
| `envoy_gateway` | `envoy-gateway` | `envoy-gateway` | Control plane |
| `envoy_gateway` | `envoy-<gw-ns>-<gw-name>-<hash>` | `envoy` | Data plane proxy |
| `envoy_gateway` | (same proxy pod) | `shutdown-manager` | Sidecar on data-plane pods |

### `k8saddon` helper stamp functions

- `k8saddon.StampPods(workload)` — stamps `pod`, `namespace`, `instance`, `node` on ALL pods of a workload.
- `k8saddon.StampLeader(workload)` — stamps the leader pod only (single-replica or leader-elected metrics).
- `k8saddon.StampPodsContainer(workload, container)` — stamps ALL pods with an EXPLICIT container label override (use when the scraped container name differs from the pod's primary container, e.g. the argocd redis `metrics` sidecar).

All three return `nil` when `SubstrateWorkloads` is absent in the blueprint (graceful degradation → cluster-scoped series only, no per-pod breakout).

### `kube_pod_info` labels relevant to addon correlation (live-confirmed 2026-06-16)

`kube_pod_info` carries these labels used for addon join:

```yaml signals
family: kube_pod_info_addon_labels
scope: substrate
sink: promrw
note: "Subset of kube_pod_info labels relevant for addon pod correlation"
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster>
  job: integrations/kubernetes/kube-state-metrics
relevant_fields:
  - pod            # pod name — primary join key
  - namespace      # namespace — combined with pod for uniqueness
  - node           # node hostname — joins to kube_node_info
  - pod_ip         # raw pod IP (no port) — matches the IP part of addon instance=<IP>:<port>
  - host_ip        # node's host IP
  - uid            # pod UUID — joins to kube_pod_container_info
  - created_by_kind  # ReplicaSet | StatefulSet | DaemonSet | Job
  - created_by_name  # the owning controller name
```

---

## OTel Collector with Prometheus exporters permutation — EMITTED [slug: k8s-otel-collector-prom]

This is the documented Grafana Cloud Kubernetes Monitoring alternative
`configuration/config-other-methods/otel-collector`: a metrics **Deployment** scrapes cAdvisor,
kubelet, kube-state-metrics and node-exporter with the Prometheus receiver, and remote-writes
metrics; a separate logs **DaemonSet** uses `filelog`, while the Deployment sends Kubernetes events
with `k8sobjects`. It is not the OTel-native-receivers permutation below: its metrics remain
Prometheus-shaped.

*Provenance: the credential-free k3d lab captured the documented configuration at collector egress
on 2026-09-05, OpenTelemetry Collector chart 0.171.0 (chart appVersion/image 0.158.0), for a full
300-second window. The receiver decoded 10,997 Prometheus Remote-Write v1 records across 147 metric
families and 173 OTLP-log records across the two source shapes below. Root review promoted 142
target metric families to `reality-corpus/k8s/k3d-lab-otel-collector-prom.json` and both classified
log sources to `reality-corpus/logs/k3d-lab-otel-collector-prom.json`; the four `scrape_*` families
and exact `up` family were excluded as scrape health/volume rather than target telemetry. This
capture's RW1 stream carried no `MetricMetadata` records for these families, so that original capture
recorded unknown instrument types rather than inferring them from names. That is a property of this
capture, not of the transport: RW1 does carry TYPE metadata and the receiver decodes it
(`e2e/receiver/receiver_test.go` `TestReceiverRecordsDeclaredInstrumentTypesFromRW1Metadata` and
`TestReceiverRW1MetadataProvesAHistogramFamily`). The cause is the exporter default -
`prometheusremotewriteexporter` ships `send_metadata: false` and
`protobuf_message: prometheus.WriteRequest` (RW1), and
the original `e2e/lab/permutations/otel-collector-prom/values-deployment.yaml` overrode neither,
so that stream emitted no `MetricMetadata` record. The 2026-09-08 recapture sets
`send_metadata: true` on the same RW1 path, deliberately diverging from the documented default. The areas `k8s` and `logs` were decided from the
output, not pre-guessed. The source was
Grafana Cloud's current “OTel with Prometheus exporters” page, resolved through Context7 as
`/grafana/k8s-monitoring-helm` and retrieved 2026-09-05.*

### Observable differences from the `alloy-default` k3d capture

- **Metrics stay RW1 and Prometheus-shaped, but the collector envelope differs.** All 147 captured
  families carry `cluster`, `k8s_cluster_name`, `job`, and `instance`; the capture contains no
  `source` label. `otel_scope_name` and `otel_scope_version` occur on 146 of the 147 families,
  while neither key appears in the 2026-08-30 `alloy-default` inventory. The observed scope is
  `github.com/open-telemetry/opentelemetry-collector-contrib/receiver/prometheusreceiver`, version
  `0.158.0`; it is evidence of this Collector path, not a general Prometheus-label rule.
- **The documented four jobs all arrived.** Their exact values are
  `integrations/kubernetes/cadvisor`, `integrations/kubernetes/kubelet`,
  `integrations/kubernetes/kube-state-metrics`, and `integrations/node_exporter`. The first capture
  contains 147 families, including kube-state-metrics families such as `kube_node_info`,
  `kube_pod_info`, and `kube_deployment_status_condition`, plus `node_*` families. The
  `alloy-default` lab deliberately did not deploy kube-state-metrics, so its 2026-08-30 inventory
  cannot establish their absence from an operator's Alloy deployment; it is only the controlled
  lab difference.
- **Logs and events are OTLP, not Loki.** `integrations/kubernetes/eventhandler` has OTLP stream
  labels `k8s.cluster.name`, `k8s.namespace.name`, and `service.name`, with structured metadata
  `event.domain`, `event.name`, and `k8s.resource.name`. `k8s_pod_logs` has OTLP stream labels
  `k8s.cluster.name`, `k8s.container.name`, `k8s.container.restart_count`,
  `k8s.namespace.name`, `k8s.pod.name`, and `k8s.pod.uid`, with structured metadata
  `log.file.path`, `log.iostream`, and `logtag`. This differs from the `alloy-default` capture's
  Loki streams and its underscore-form label vocabulary.

Select `cluster.otel_collector_prom: true` for the captured target-family and label projection
and the OTLP pod-log/event attribute envelope. This is exclusive with explicit Alloy emission,
Prometheus Operator projection, default allow lists and native metrics. Pod logs still respect
the `pod_logs` feature switch. Metrics use synthkit's existing RW2 sink; the captured RW1 wire
encoding is not reproduced and is a deliberate non-goal: RW2 supports both classic and native
histograms without changing the telemetry shape. The reference blueprint
`blueprints/k8s-collector-prom.yaml` emits all 142 captured target families and both OTLP log
sources, with no foreign metric family. Five classic-histogram roots expand to their `_bucket`,
`_sum` and `_count` components, so the raw dump contains 152 names. Family completeness does not
establish observed sample values: values remain elided. The additional 2026-09-08 recapture
recovered declared types for 136 of the 137 previously unknown families, through 1,395 decoded
RW1 metadata records. `CanonicalMerge` added 24 counter and 112 gauge declarations while retaining
the old unknown observations; the five histogram declarations are unchanged. `target_info` remains
unknown because contrib v0.158.0
[`addResourceTargetInfo`](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.158.0/pkg/translator/prometheusremotewrite/helper.go)
generates its value-1 sample directly without metadata. Labels, producers and transport are
unchanged on all 142 families. This is additional evidence in the existing document, with its
configuration divergence and candidate hash recorded in provenance; the sourced semantics below
remain the instrument contract.

### P3 producer and label envelope completion

The P3 selection emits `process_cpu_seconds_total` and `process_resident_memory_bytes`
under both the captured kubelet job and node-exporter job. The kubelet rows use only
the kubelet envelope; they never inherit node-exporter's namespace labels.
`kube_node_info` carries `pod_cidr`, using the same deterministic per-node /24 as
`kube_node_spec_pod_cidrs`; [KSM v2.20.0 node.go](https://github.com/kubernetes/kube-state-metrics/blob/v2.20.0/internal/store/node.go)
provides the descriptor. P3 `machine_memory_bytes` carries a deterministic UUID-shaped
`boot_id`, sourced from [cAdvisor v0.52.1 machine.go](https://github.com/google/cadvisor/blob/v0.52.1/info/v1/machine.go).
Container siblings do not acquire it.

P3 models one additional failed filesystem mount. Only its
`node_filesystem_device_error` and `node_filesystem_readonly` status rows carry
`device_error="permission denied"`, with error value 1 and read-only value 0.
The error text is one observed OS-error example, not a closed enum. The failed
mount emits no capacity or inode rows; the healthy representative mount and
non-P3 output are unchanged. This follows node-exporter v1.9.1
[filesystem_common.go](https://github.com/prometheus/node_exporter/blob/v1.9.1/collector/filesystem_common.go)
and [filesystem_linux.go](https://github.com/prometheus/node_exporter/blob/v1.9.1/collector/filesystem_linux.go):
status rows precede the error check, and a failed stat skips capacity emission.
`target_info` remains free of scope keys. Tests deliberately inject filesystem,
container, kubelet, target-info and non-P3 label leaks and reject them.

### P3 family completion and source semantics

The seventeen additions are the two KSM rows below, seven CPU rows in
`signals/host.md` [slug: host-node-p3-cpu], `go_goroutines`, `rest_client_requests_total`,
`target_info`, and five classic histograms. Four histograms reuse the documented kubelet
definitions above: `kubelet_cgroup_manager_duration_seconds`,
`kubelet_pleg_relist_duration_seconds`, `kubelet_pod_start_duration_seconds`, and
`kubelet_pod_worker_duration_seconds`. P3's `storage_operation_duration_seconds` has only the
captured `+Inf` bucket, plus sum and count; the default Alloy permutation retains its separately
observed literal `_count` surface. These differences are selected by the collector configuration.
P3's captured `le` labels use bare integer strings (`1`, `5`, `10`), which differ from the default
Alloy path's Prometheus-v3 forms (`1.0`, `5.0`, `10.0`). The P3 tests read all five exact label
sets from the committed capture; numeric-bound equality alone does not prove this spelling.

Names, producer identity, label keys and `le` sets come from the committed P3 metric corpus.
KSM semantics are independently sourced from
[`internal/store/node.go` at 240b184ff27610a4f5743f49351427e7e89aec2c](https://github.com/kubernetes/kube-state-metrics/blob/240b184ff27610a4f5743f49351427e7e89aec2c/internal/store/node.go):
`kube_node_role` is a Gauge with value 1 for each node-role label; `kube_node_spec_pod_cidrs`
is a Gauge with value 1 for each `Node.Spec.PodCIDRs` item. This current source establishes
semantics, not the exporter version in the older capture. The synthetic fixture models worker
nodes with one IPv4 /24 pod subnet each; captured role/CIDR values are not available.

The collector's `target_info` family is emitted under the four captured jobs. `job` is consumed
as producer identity by the corpus projection, so its absence from the corpus's ordinary label
list does not mean the wire label is absent. Target resource keys are the captured family-level
union; the corpus does not retain an exact per-job key map. The model assigns node keys to node
targets and pod ownership keys to KSM/node-exporter targets. No scope labels are added to
`target_info`, matching its captured key set. Sample values and target identity values are modeled.

```yaml signals
family: k8s_collector_prom_completion
scope: substrate
sink: promrw
note: "P3 only; names/keys/bounds from reality-corpus/k8s/k3d-lab-otel-collector-prom.json; types sourced separately, numeric values modeled"
metrics:
  - {root: kube_node_role, type: gauge, unit: info, v: ok, note: "KSM job; node,role; value=1 per role; source node.go at 240b184ff27610a4f5743f49351427e7e89aec2c"}
  - {root: kube_node_spec_pod_cidrs, type: gauge, unit: info, v: ok, note: "KSM job; node,pod_cidr; value=1 per CIDR; same pinned node.go source"}
  - {root: go_goroutines, type: gauge, unit: count, v: ok, note: "P3 kubelet job; Go runtime gauge semantics already documented in host.md; captured values elided"}
  - {root: rest_client_requests_total, type: counter, unit: requests, v: ok, note: "P3 kubelet job; code,host,method; existing client counter semantics; modeled quiet-node API read cadence"}
  - {root: storage_operation_duration_seconds, type: histogram, unit: seconds, v: ok, buckets: [], note: "P3 kubelet job; +Inf-only captured le layout, sum/count; operation_name,status,volume_plugin,migrated; node key omitted by captured projection; default permutation remains literal count-only"}
  - {root: target_info, type: gauge, unit: info, v: ok, note: "Four captured producer jobs; value=1; target resource keys vary by modeled scrape target; no otel_scope_name or otel_scope_version"}
```

## OTel Collector native-receivers permutation — OBSERVED, NOT EMITTED [slug: k8s-otel-native-permutation]

Everything above this section describes the **default** Grafana Cloud Kubernetes permutation:
Alloy `k8s-monitoring` scraping kube-state-metrics, cAdvisor, kubelet and node-exporter, shipping
Prometheus-shaped names by remote-write. This section records a **different documented
permutation of the same product**, `config-other-methods/otel-collector-receivers`: a DaemonSet
running `otlp`/`hostmetrics`/`filelog` beside a Deployment running `otlp`/`k8s_cluster`/
`k8sobjects`, shipping OTLP.

**It is a different metric NAMESPACE, not a transport change.** Not one family below shares a
name with anything above. A user running this permutation sees `k8s.pod.phase`, never
`kube_pod_status_phase`, and a dashboard written against one is blank against the other.

**synthkit emits NONE of these families.** They are recorded here as the ground truth a future
OTel-native lane must be built from, and re-spelling the `kube_*`/`container_*` names above in an
OTLP envelope would fabricate a shape no collector produces. Emission is tracked as SKT-0007.04
and SKT-0007.06.

*Provenance: v: ok — captured at collector egress in the credential-free k3d permutation lab
2026-08-27, `open-telemetry/opentelemetry-collector` chart 0.171.0 running `grafana/alloy:v1.18.0`
as `bin/otelcol`, 300s window, 8302 OTLP metric records decoded. Corpus:
`reality-corpus/k8s/k3d-lab-otel-receivers.json` (permutation `otel-receivers`), host families in
`reality-corpus/host/k3d-lab-otel-receivers.json`, pod logs in
`reality-corpus/logs/k3d-lab-otel-receivers.json`. Instrument types are the OTLP data-shape field
itself, not inferred from any name.*

### Chart-preset trap, verified by rendering

The values file names `service.pipelines.metrics.receivers: [otlp, hostmetrics]` and yet
`kubeletstats` runs. The chart's `presets.kubeletMetrics` APPENDS its receiver to the pipeline
rather than being overwritten by the explicit list, and it supplies the `nodes/stats` RBAC rule.
Reading the values file alone would conclude kubeletstats is disabled. It is not — every
`container.*`, `k8s.pod.*` and `k8s.node.*` family below arrives because of that preset.

The same chart renders Alloy's snake_case component spellings (`file_log`, `k8s_attributes`,
`otlp_http`) when `command.name: bin/otelcol`, so a config grep for `filelog` finds nothing in
the rendered ConfigMap.

### `kubeletstatsreceiver` — the DEFAULT-ENABLED set (resolves cantfind SK-85)

Metric groups `container`, `pod` and `node` are on by default; `volume` is NOT, and no
`k8s.volume.*` family was observed. The opt-in `*.node.utilization` ratios were likewise absent,
confirming they stay off unless declared.

| Family | Instrument | Group |
|---|---|---|
| `container.cpu.time` | counter | container |
| `container.cpu.usage` | gauge | container |
| `container.filesystem.available` `.capacity` `.usage` | gauge | container |
| `container.memory.available` `.major_page_faults` `.page_faults` `.rss` `.usage` `.working_set` | gauge | container |
| `k8s.pod.cpu.time` | counter | pod |
| `k8s.pod.cpu.usage` | gauge | pod |
| `k8s.pod.filesystem.available` `.capacity` `.usage` | gauge | pod |
| `k8s.pod.memory.available` `.major_page_faults` `.page_faults` `.rss` `.usage` `.working_set` | gauge | pod |
| `k8s.pod.network.io` `k8s.pod.network.errors` | counter | pod |
| `k8s.node.cpu.time` | counter | node |
| `k8s.node.cpu.usage` | gauge | node |
| `k8s.node.filesystem.available` `.capacity` `.usage` | gauge | node |
| `k8s.node.memory.available` `.major_page_faults` `.page_faults` `.rss` `.usage` `.working_set` | gauge | node |
| `k8s.node.network.io` `k8s.node.network.errors` | counter | node |

`container.*` and `k8s.pod.*` carry the full pod-identity attribute set: `k8s.cluster.name`,
`k8s.cluster.uid`, `k8s.namespace.name`, `k8s.node.name`, `k8s.pod.name`, `k8s.pod.uid`,
`k8s.pod.start_time`, `k8s.container.name`, the owning-controller pair for whichever controller
owns the pod (`k8s.deployment.name`, `k8s.replicaset.name`/`.uid`, `k8s.daemonset.name`/`.uid`),
`container.image.name`, `container.image.tag`, `service.name`, `service.namespace`,
`service.instance.id`, `service.version`, `host.name` and `os.type`. `k8s.node.*` carries only
`k8s.cluster.name`, `k8s.node.name`, `host.name`, `os.type`. The network families add
`interface` and `direction` ∈ {`receive`, `transmit`}.

### `k8sclusterreceiver` — the observed set

| Family | Instrument | Attributes beyond `k8s.cluster.name` |
|---|---|---|
| `k8s.container.cpu_limit` `.cpu_request` `.memory_limit` `.memory_request` `.ready` `.restarts` | gauge | full pod identity + `container.id` |
| `k8s.container.status.reason` | gauge | full pod identity + `container.id` + `k8s.container.status.reason` |
| `k8s.pod.phase` | gauge | full pod identity |
| `k8s.deployment.available` `.desired` | gauge | `k8s.deployment.name`, `k8s.deployment.uid`, `k8s.namespace.name`, `service.namespace` |
| `k8s.replicaset.available` `.desired` | gauge | `k8s.replicaset.name`, `k8s.replicaset.uid`, `k8s.namespace.name`, `service.namespace` |
| `k8s.daemonset.current_scheduled_nodes` `.desired_scheduled_nodes` `.misscheduled_nodes` `.ready_nodes` | gauge | `k8s.daemonset.name`, `k8s.daemonset.uid`, `k8s.namespace.name`, `service.namespace` |
| `k8s.namespace.phase` | gauge | `k8s.namespace.name`, `k8s.namespace.uid`, `service.namespace` |
| `k8s.node.condition_ready` | gauge | `k8s.node.name`, `k8s.node.uid`, `host.name` |

### Reading the instrument column

`gauge` here means "not a monotonic Sum". OTLP carries the data shape explicitly and the
capture decodes that field rather than guessing from a name, but the corpus vocabulary is
Prometheus-shaped and has no UpDownCounter, so a **non-monotonic Sum is recorded as `gauge`**
and is indistinguishable from a true OTLP Gauge in this document. `k8sclusterreceiver` declares
several of these families as non-monotonic Sums, so an emitter that reads `gauge` here and
emits an OTLP Gauge would produce the wrong wire shape. Resolve the per-family split from the
receiver's own `metadata.yaml` before emitting. Tracked as cantfind SK-103.

`k8s.container.restarts` is not a counter despite naming a count — observed, not assumed. `k8s.container.status.reason` is emitted exhaustively, one datapoint per Kubernetes
container state reason, so the observed set IS the closed enum: `Completed`,
`ContainerCannotRun`, `ContainerCreating`, `CrashLoopBackOff`, `CreateContainerConfigError`,
`ErrImagePull`, `Error`, `ImagePullBackOff`, `OOMKilled`. It is off by default and was enabled
explicitly by the documented values file.

Workload-object families carry NO `host.name` and NO `os.type`: those come from the DaemonSet's
`resourcedetection` and `resource/hostname` processors, and a cluster-scoped object has no node
to resolve them from. Reading `host.name` as universal would be wrong.

### What this permutation does NOT produce

A blueprint modelling it must not emit these, and their absence is not a capture gap:

- **Every `kube_*` family.** There is no kube-state-metrics in this permutation at all, so
  `kube_pod_info`, `kube_node_info`, `kube_pod_status_phase` and the whole KSM surface are
  absent by construction, not by sampling.
- **Every `container_*` cAdvisor family, every `kubelet_*` family, `node_*`, `kubeproxy_*` and
  `up`.** No Prometheus scrape exists on this path.
- **`k8s.volume.*`** — the `volume` metric group is not default-enabled.
- **The `*.node.utilization` ratio families** — opt-in, and not enabled by the documented values.
- **`k8s.node.allocatable_*`** — not observed.

### Absent because the lab had no such object — NOT evidence of the contract

The k3d lab runs Deployments, ReplicaSets and DaemonSets only. `k8s_cluster` families for
StatefulSet, Job, CronJob, HorizontalPodAutoscaler, ResourceQuota and ReplicationController were
therefore never exercised, and their absence from the corpus says nothing about the receiver.
Confirm them against a cluster that runs those objects before treating the list above as
complete. Tracked as cantfind SK-101.

### Conditional metric keys in corpus comparisons

`kube_node_labels` carries an open `label_*` bag selected from the node's actual labels and
kube-state-metrics' allowlist. A managed-nodegroup capture cannot disprove a Karpenter label, or
the reverse. `node_os_info` carries `variant_id` and `build_id` only for OS variants that supply
them, as recorded above. `kube_job_owner` supplies `owner_kind`, `owner_name` and
`owner_is_controller` for owned Jobs; upstream emits empty values for ownerless Jobs, and
Prometheus treats empty label values as absent. A capture of ownerless Jobs cannot disprove the
owned-Job shape. These conditional-key differences remain coverage findings. Other keys retain
the strict contradiction rule.

Sources: [node store](https://github.com/kubernetes/kube-state-metrics/blob/main/internal/store/node.go),
[job store](https://github.com/kubernetes/kube-state-metrics/blob/main/internal/store/job.go),
[Prometheus data model](https://prometheus.io/docs/concepts/data_model/), and this catalogue's
node OS observations. Upstream store source re-read 2026-09-08.

### Control-plane histogram profiles reconciled from retained captures

The generic workqueue renderer selects the observed RKE2 10-bucket profile (build-info
`v1.34.3+rke2r1`). The managed control-plane capture additionally contains boundaries
2, 4, 6, 8 and 15 seconds. Those five boundaries remain retained coverage evidence; the captures
do not agree on one profile. Scheduler and controller-manager direct scrape envelopes omit
`source`. Kube-proxy and API-server histogram boundaries follow the retained direct captures,
including their exact observed floating-point values. No comparison tolerance was added.

P3 event metadata semantics were verified against the Collector v0.158.0
[`k8sobjectsreceiver` conversion source](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/v0.158.0/receiver/k8sobjectsreceiver/unstructured_to_logdata.go)
on 2026-09-08: `event.domain=k8s`, `event.name` is the Event object metadata name,
and `k8s.resource.name=events`. A watch record carries a map body with `type` and
`object`, not a Loki logfmt string. The synthetic object body is a minimal Event representation.

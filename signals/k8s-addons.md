# k8s add-ons (→ Mimir) — ScopeSubstrate

AWS and Kubernetes add-on constructs. All substrate-scoped: carry `cluster` + `k8s_cluster_name`,
never a `blueprint` label. Feature-gated (default OFF).
Global rules: see [`00-canon.md`](00-canon.md) — `[slug: scoping]`, `[slug: cardinality]`.

*Provenance: predecessor SIGNALS §6.3 Group A + `emit/{lbc,externaldns,coredns,vpccni,certmanager,clusterautoscaler,ebscsi,ksm_ingress}.go`.*

> ✅ **Job-label reality check (live staff stack capture, k8s-monitoring 4.1.5, 2026-06-13 — SK-10).** The
> `integrations/<addon>` convention below is **systematically wrong** vs how real k8s-monitoring scrapes
> add-ons. Real patterns: **annotation autodiscovery → `job=<bare service name>`**; **built-in
> integration → `job=integrations/kubernetes/<name>`**. Verified corrections: cert-manager →
> **`cert-manager`**, ExternalDNS → **`external-dns`**, CoreDNS → **`integrations/kubernetes/kube-dns`**
> (NOT `coredns`). cluster-autoscaler is absent on EKS-Karpenter stacks — the real autoscaler is
> **Karpenter** (`job=karpenter`, ns `kube-system`, `karpenter_build_info` version `1.13.0`; metrics
> `karpenter_{nodes_created_total,nodeclaims_created_total,cluster_state_node_count,pods_scheduling_decision_duration_seconds,cloudprovider_duration_seconds,build_info}`).
> LBC job label is **`aws-load-balancer-controller`** (bare app name — SK-10 live-confirmed 2026-06-14
> via k8s-monitoring annotation autodiscovery on a real LBC install; matches the cert-manager/external-dns
> bare-name pattern, NOT `integrations/aws-load-balancer-controller`). VPC-CNI / EBS-CSI job labels
> remain Ⓐ (absent on the capture stack — not falsifiable here).
> The per-construct headers below are annotated inline; the constructs themselves remain valid (synthkit
> models clusters that DO run these add-ons) — only the hardcoded `job` constant needs to follow reality.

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


## AWS Load Balancer Controller (`job="aws-load-balancer-controller"`, ns `kube-system` — SK-10 live-confirmed 2026-06-14) [slug: k8s-lbc]

`awslbc_readiness_gate_ready_seconds` (H), `awslbc_controller_reconcile_errors_total` (C;
`error_category` ∈ {transient,terminal}), `awslbc_controller_reconcile_stage_duration` (H;
`reconcile_stage` ∈ {sync,finalize}), `awslbc_webhook_validation_failure_total` (C),
`awslbc_webhook_mutation_failure_total` (C), `awslbc_controller_cache_object_total` (G; `resource` ∈
{ingress,service,targetgroupbinding}), `awslbc_controller_top_talkers` (G),
`awslbc_quic_target_missing_server_id` (C). AWS-SDK: `aws_api_calls_total` (C; `service,operation,
status_code` + `error_code` only on errored calls — OMITTED on success per I13, never `error_code=""`),
`aws_api_call_duration_seconds` (H), `aws_api_call_retries` (H),
`aws_api_requests_total`, `aws_api_request_duration_seconds` (H),
`aws_api_call_{permission,service_limit_exceeded,throttled,validation}_errors_total`,
`aws_target_group_info`. controller-runtime: `controller_runtime_reconcile_total` (C; `result` ∈
{success,error,requeue}), `_reconcile_errors_total`, `_reconcile_time_seconds` (H), `_active_workers`,
`_max_concurrent_reconciles`, `_webhook_requests_total` (`code` ∈ {200,400,500}), `_webhook_latency_seconds`
(H); workqueue: `workqueue_depth`, `_adds_total`, `_queue_duration_seconds` (H), `_work_duration_seconds`
(H), `_retries_total`. ⚠ LBC does NOT emit `rest_client_*` (cluster-autoscaler only).
> ✅ **SK-10 live capture (LBC v2.13.0, k8s-monitoring annotation autodiscovery → `job="aws-load-balancer-controller"`,
> ns `kube-system`, 2026-06-14).** Series confirmed flowing with example label/value pairs:
> `awslbc_controller_cache_object_total{resource="ingress"}=1`, `{resource="service"}=60`,
> `{resource="targetgroupbinding"}=0` (one series per `resource` value, GAUGE);
> `awslbc_controller_top_talkers{controller=<c>,name=<obj>,namespace=<ns>}` — carries **`controller`/`name`/`namespace`**
> labels (e.g. `{controller="albgateway",name="tailscale",namespace="envoy-gateway-system"}=1`), NOT bare.
> `controller` uses SHORT-FORM names here (the reference cluster recon 2026-06-16): `ingress`, `albgateway`, `nlbgateway`,
> `targetgroupbinding` — distinct from the long-form `gateway.k8s.aws/{alb,nlb}` on `controller_runtime_*`.
> The `awslbc_controller_reconcile_*` families carry `controller` too: `reconcile_stage_duration` ∈
> {ingress, targetGroupBinding}, `reconcile_errors_total` = ingress only (no `service` on either).
> `controller_runtime_*` carry a `controller` label spanning the LBC sub-controllers:
> `ingress`, `service`, `targetGroupBinding`, `albgateway`, `nlbgateway`, `gateway.k8s.aws/alb`,
> `gateway.k8s.aws/nlb`, `aws-lbc-gateway-class-controller`, `aws-lbc-loadbalancerconfiguration-controller`,
> `aws-lbc-listenerruleconfiguration-controller`, `aws-lbc-targetgroupconfiguration-controller`,
> `delayed-target-group-binding`, `gateway-{route,listenerset}-status-update-reconciler`; `result` ∈ {success,error,requeue,requeue_after}.
> Plus standard `certwatcher_*`, `go_*`, `process_*`. ⚠ NOT observed under idle (no managed Ingress/LB + no AWS API
> traffic) — likely event-gated, do NOT assume removed: `awslbc_readiness_gate_ready_seconds`,
> `awslbc_controller_reconcile_errors_total`, `awslbc_controller_reconcile_stage_duration`,
> `awslbc_webhook_{validation,mutation}_failure_total`, `awslbc_quic_target_missing_server_id`, and the
> entire `aws_api_*`/`aws_target_group_info` SDK family (these may be renamed/removed in v2.13.0 — re-verify
> under real Ingress + AWS API load before asserting).

```yaml signals
family: aws_load_balancer_controller
scope: substrate
sink: promrw
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster-name>
  job: aws-load-balancer-controller
  namespace: kube-system
metrics:
  # awslbc_ series
  - {root: awslbc_readiness_gate_ready_seconds, type: histogram, unit: seconds, v: ok, note: event-gated — not observed under idle}
  - {root: awslbc_controller_reconcile_errors_total, type: counter, unit: errors, v: ok, note: "error_category ∈ {transient,terminal}; controller=ingress only (the reference cluster 2026-06-16, no service); event-gated"}
  - {root: awslbc_controller_reconcile_stage_duration, type: histogram, unit: seconds, v: ok, note: "reconcile_stage ∈ {sync,finalize}; controller ∈ {ingress,targetGroupBinding} (the reference cluster 2026-06-16, no service); event-gated"}
  - {root: awslbc_webhook_validation_failure_total, type: counter, unit: errors, v: ok, note: event-gated}
  - {root: awslbc_webhook_mutation_failure_total, type: counter, unit: errors, v: ok, note: event-gated}
  - {root: awslbc_controller_cache_object_total, type: gauge, unit: count, v: ok, note: "resource ∈ {ingress,service,targetgroupbinding}; live-confirmed"}
  - {root: awslbc_controller_top_talkers, type: gauge, unit: count, v: ok, note: "carries controller/name/namespace labels; controller (short-form) ∈ {ingress,albgateway,nlbgateway,targetgroupbinding} (the reference cluster 2026-06-16); live-confirmed"}
  - {root: awslbc_quic_target_missing_server_id, type: counter, unit: count, v: ok, note: event-gated}
  # AWS SDK series (event-gated — entire family absent under idle)
  - {root: aws_api_calls_total, type: counter, unit: calls, v: ok, note: 'service,operation,status_code labels; error_code ONLY on errored calls (I13, never error_code="")'}
  - {root: aws_api_call_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: aws_api_call_retries, type: histogram, unit: count, v: ok}
  - {root: aws_api_requests_total, type: counter, unit: requests, v: ok}
  - {root: aws_api_request_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: aws_api_call_permission_errors_total, type: counter, unit: errors, v: ok, note: "pattern: aws_api_call_{permission,service_limit_exceeded,throttled,validation}_errors_total"}
  - {root: aws_api_call_service_limit_exceeded_errors_total, type: counter, unit: errors, v: ok}
  - {root: aws_api_call_throttled_errors_total, type: counter, unit: errors, v: ok}
  - {root: aws_api_call_validation_errors_total, type: counter, unit: errors, v: ok}
  - {root: aws_target_group_info, type: gauge, unit: info, v: ok, note: event-gated}
  # controller-runtime series
  - {root: controller_runtime_reconcile_total, type: counter, unit: count, v: ok, note: "result ∈ {success,error,requeue,requeue_after} (live-confirmed); controller label spans LBC sub-controllers"}
  - {root: controller_runtime_reconcile_errors_total, type: counter, unit: errors, v: ok}
  - {root: controller_runtime_reconcile_time_seconds, type: histogram, unit: seconds, v: ok}
  - {root: controller_runtime_active_workers, type: gauge, unit: count, v: ok}
  - {root: controller_runtime_max_concurrent_reconciles, type: gauge, unit: count, v: ok}
  - {root: controller_runtime_webhook_requests_total, type: counter, unit: requests, v: ok, note: "code ∈ {200,400,500}"}
  - {root: controller_runtime_webhook_latency_seconds, type: histogram, unit: seconds, v: ok}
  # workqueue series
  - {root: workqueue_depth, type: gauge, unit: count, v: ok}
  - {root: workqueue_adds_total, type: counter, unit: count, v: ok}
  - {root: workqueue_queue_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: workqueue_work_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: workqueue_retries_total, type: counter, unit: count, v: ok}
note: "⚠ LBC does NOT emit rest_client_* (cluster-autoscaler only)"
```

---

## ExternalDNS (✅ real `job="external-dns"`, ns `external-dns`, instance `<podIP>:7979`; ~~`integrations/external-dns`~~) [slug: k8s-externaldns]

Instrument semantics below are sourced from ExternalDNS v0.22.0 [`pkg/http/http.go`](https://github.com/kubernetes-sigs/external-dns/blob/v0.22.0/pkg/http/http.go), [`provider/cached_provider.go`](https://github.com/kubernetes-sigs/external-dns/blob/v0.22.0/provider/cached_provider.go), and [`provider/webhook/webhook.go`](https://github.com/kubernetes-sigs/external-dns/blob/v0.22.0/provider/webhook/webhook.go). The documented catalogue was stale: these are enabled conditionally by the provider-cache and webhook-provider modes, while the synthetic emitter deliberately emits their family shape alongside the native Cloudflare path. The webhook names are upstream **gauges** despite their `_total` suffix.

`external_dns_controller_last_sync_timestamp_seconds`, `_last_reconcile_timestamp_seconds`,
`_consecutive_soft_errors`, `_no_op_runs_total` (C), `_verified_records` (`record_type`),
`external_dns_registry_records`, `_source_records`, `_registry_endpoints_total`, `_source_endpoints_total`,
`_source_deduplicated_endpoints` (`source_type` ∈ {service,ingress}), `_registry_errors_total` (C),
`_source_errors_total` (C), `external_dns_build_info`, `external_dns_http_request_duration_seconds_count`
(C) + `_sum`. `record_type` ∈ {A,CNAME,TXT}. Also emits logrus text logs to Loki
(`{cluster, k8s_cluster_name, job="integrations/external-dns", service_name="external-dns", level="info"}`).
⚠ no controller-runtime / no `rest_client_*`.

```yaml signals
family: external_dns
scope: substrate
sink: promrw
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster-name>
  job: external-dns
  namespace: external-dns
  instance: <podIP>:7979
metrics:
  - {root: external_dns_controller_last_sync_timestamp_seconds, type: gauge, unit: seconds, v: ok}
  - {root: external_dns_controller_last_reconcile_timestamp_seconds, type: gauge, unit: seconds, v: ok}
  - {root: external_dns_controller_consecutive_soft_errors, type: gauge, unit: count, v: ok}
  - {root: external_dns_controller_no_op_runs_total, type: counter, unit: count, v: ok}
  - {root: external_dns_controller_verified_records, type: gauge, unit: count, v: ok, note: "record_type ∈ {A,CNAME,TXT}"}
  - {root: external_dns_registry_records, type: gauge, unit: count, v: ok}
  - {root: external_dns_source_records, type: gauge, unit: count, v: ok}
  - {root: external_dns_registry_endpoints_total, type: gauge, unit: count, v: ok}
  - {root: external_dns_source_endpoints_total, type: gauge, unit: count, v: ok}
  - {root: external_dns_source_deduplicated_endpoints, type: gauge, unit: count, v: ok, note: "source_type ∈ {service,ingress}"}
  - {root: external_dns_registry_errors_total, type: counter, unit: errors, v: ok}
  - {root: external_dns_source_errors_total, type: counter, unit: errors, v: ok}
  - {root: external_dns_build_info, type: gauge, unit: info, v: ok}
  - {root: external_dns_http_request_duration_seconds, type: summary, unit: seconds, v: ok, note: "quantile series; labels handler=instrumented_http,scheme,host,path,method,status; also _sum/_count; no _bucket"}
  - {root: external_dns_http_request_duration_seconds_sum, type: counter, unit: seconds, v: ok, note: "summary _sum; labels +handler,scheme,host,path,method,status; no quantile"}
  - {root: external_dns_http_request_duration_seconds_count, type: counter, unit: requests, v: ok, note: "summary _count; labels +handler,scheme,host,path,method,status; no quantile; no _bucket"}
  - {root: external_dns_provider_cache_apply_changes_calls, type: counter, unit: count, v: ok, note: "provider-cache ApplyChanges calls; no metric-specific labels"}
  - {root: external_dns_webhook_provider_adjustendpoints_errors_total, type: gauge, unit: errors, v: ok, note: "webhook-provider method accumulator; no metric-specific labels"}
  - {root: external_dns_webhook_provider_adjustendpoints_requests_total, type: gauge, unit: requests, v: ok, note: "webhook-provider method accumulator; no metric-specific labels"}
  - {root: external_dns_webhook_provider_applychanges_errors_total, type: gauge, unit: errors, v: ok, note: "webhook-provider method accumulator; no metric-specific labels"}
  - {root: external_dns_webhook_provider_applychanges_requests_total, type: gauge, unit: requests, v: ok, note: "webhook-provider method accumulator; no metric-specific labels"}
  - {root: external_dns_webhook_provider_records_errors_total, type: gauge, unit: errors, v: ok, note: "webhook-provider method accumulator; no metric-specific labels"}
  - {root: external_dns_webhook_provider_records_requests_total, type: gauge, unit: requests, v: ok, note: "webhook-provider method accumulator; no metric-specific labels"}
loki_logs:
  job: integrations/external-dns
  service_name: external-dns
  level: info
note: "⚠ no controller-runtime / no rest_client_*"
```

---

## CoreDNS (✅ real `job="integrations/kubernetes/kube-dns"`, app=`kube-dns`, container=`coredns`, ns `kube-system`, instance `<podIP>:9153`; ~~`integrations/coredns`~~) [slug: k8s-coredns]

Instrument semantics below are sourced from CoreDNS v1.14.7 [`cache`](https://github.com/coredns/coredns/blob/v1.14.7/plugin/cache/metrics.go), [`forward`](https://github.com/coredns/coredns/blob/v1.14.7/plugin/forward/metrics.go), [`health`](https://github.com/coredns/coredns/blob/v1.14.7/plugin/health/overloaded.go), [`kubernetes`](https://github.com/coredns/coredns/blob/v1.14.7/plugin/kubernetes/metrics.go) and [`kubernetes/object`](https://github.com/coredns/coredns/blob/v1.14.7/plugin/kubernetes/object/metrics.go), [`local`](https://github.com/coredns/coredns/blob/v1.14.7/plugin/local/metrics.go), and [`reload`](https://github.com/coredns/coredns/blob/v1.14.7/plugin/reload/metrics.go).

`coredns_dns_requests_total` (C; `zone=".",view="",proto,family,type`), `coredns_dns_responses_total`
(C; `rcode,plugin="forward"`), `coredns_dns_request_duration_seconds` (H), `_request_size_bytes` (H),
`_response_size_bytes` (H), `coredns_cache_entries` (`type` ∈ {denial,success}), `_cache_hits_total`
(C), `_cache_misses_total` (C), `_cache_evictions_total` (C), `coredns_forward_healthcheck_broken_total`
(C), `coredns_proxy_request_duration_seconds` (H; `proxy_name="forward",to,rcode`),
`_proxy_healthcheck_failures_total` (C), `coredns_health_request_duration_seconds` (H),
`coredns_panics_total` (C; =0 always), `coredns_plugin_enabled` (G). Enums: `rcode` ∈ {NOERROR(93%),
NXDOMAIN(6%),SERVFAIL(1%)}, `proto` ∈ {udp(90%),tcp(10%)}, query `type` ∈ {A,AAAA,PTR,SRV,HTTPS},
`family="1"`, upstream `to` ∈ {8.8.8.8:53, 8.8.4.4:53}.

> `coredns_build_info` is startup-registered build identity: the k3d capture carries
> `goversion` and no `server`. CoreDNS's metrics plugin adds `server="dns://:53"` to
> served metrics, not to build identity (CoreDNS 1.1.3 release notes, read 2026-08-29).

> ⚠ **`coredns_hosts_*` is NOT emitted.** synthkit models a Corefile that does not load the
> `hosts` plugin, and a real CoreDNS registers that plugin's metrics only when the plugin loads.
> Emitting `coredns_hosts_reload_timestamp_seconds` pinned at 0 invented a third state matching
> neither a plugin-loaded nor a plugin-absent CoreDNS. Both `coredns_hosts_entries` and
> `coredns_hosts_reload_timestamp_seconds` are present in the k3d capture (k3s ships a NodeHosts
> hostsfile) and are accepted coverage gaps, per SKT-0010.04. SKT-0010.07.

### Coverage-audit disposition — CoreDNS hosts plugin (2026-09-01)

| Raw row | Verdict | Reason |
|---|---|---|
| `coredns_hosts_entries` | deliberately out of scope | `reality-corpus/k8s-addons/k3d-lab.json` captures the k3s NodeHosts Corefile plugin. The synthkit CoreDNS contract models no `hosts` block, so it has no entry-count state to emit. |
| `coredns_hosts_reload_timestamp_seconds` | deliberately out of scope | The same plugin-only condition applies. A synthetic zero would be a fabricated third state; the emitter intentionally omits it (SKT-0010.07). |

These are the two current k8s-addon `extra_metric` rows. They are a deliberate Corefile-model
boundary, not a request to add a synthetic hostsfile or to reuse identity from another add-on.

```yaml signals
family: coredns
scope: substrate
sink: promrw
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster-name>
  job: integrations/kubernetes/kube-dns
  source: kubernetes              # k3d_lab capture 2026-08-27; job-scoped collector label
  namespace: kube-system
  instance: <podIP>:9153
metrics:
  - {root: coredns_build_info, type: gauge, unit: info, v: ok, note: "startup build identity; goversion; no server label"}
  - {root: coredns_dns_requests_total, type: counter, unit: requests, v: ok, note: 'zone=".",view="",proto,family,type labels'}
  - {root: coredns_dns_responses_total, type: counter, unit: responses, v: ok, note: 'rcode,plugin="forward"'}
  - {root: coredns_dns_request_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: coredns_dns_request_size_bytes, type: histogram, unit: bytes, v: ok}
  - {root: coredns_dns_response_size_bytes, type: histogram, unit: bytes, v: ok}
  - {root: coredns_cache_entries, type: gauge, unit: count, v: ok, note: "type ∈ {denial,success}"}
  - {root: coredns_cache_hits_total, type: counter, unit: count, v: ok}
  - {root: coredns_cache_misses_total, type: counter, unit: count, v: ok}
  - {root: coredns_cache_requests_total, type: counter, unit: requests, v: ok, note: "+server,zones,view"}
  - {root: coredns_cache_evictions_total, type: counter, unit: count, v: ok}
  - {root: coredns_forward_healthcheck_broken_total, type: counter, unit: count, v: ok}
  - {root: coredns_forward_max_concurrent_rejects_total, type: counter, unit: requests, v: ok, note: "no metric-specific labels"}
  - {root: coredns_proxy_request_duration_seconds, type: histogram, unit: seconds, v: ok, buckets: [0.00025,0.0005,0.001,0.002,0.004,0.008,0.016,0.032,0.064,0.128,0.256,0.512,1.024,2.048,4.096,8.192], note: 'proxy_name="forward",to,rcode; buckets confirmed via reality-corpus/k8s-addons/k3d-lab.json 2026-08-27 (SKT-0010.03) — synth previously truncated at 2.048, now matches through 8.192'}
  - {root: coredns_proxy_healthcheck_failures_total, type: counter, unit: count, v: ok}
  - {root: coredns_proxy_conn_cache_hits_total, type: counter, unit: count, v: ok, note: "+proxy_name,to,proto"}
  - {root: coredns_proxy_conn_cache_misses_total, type: counter, unit: count, v: ok, note: "+proxy_name,to,proto"}
  - {root: coredns_health_request_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: coredns_health_request_failures_total, type: counter, unit: failures, v: ok, note: "no metric-specific labels"}
  - {root: coredns_kubernetes_dns_programming_duration_seconds, type: histogram, unit: seconds, v: ok, note: "+service_kind; leaf _bucket,_count,_sum"}
  - {root: coredns_kubernetes_dns_programming_duration_seconds_bucket, type: histogram, unit: seconds, v: ok, note: "+service_kind,le; histogram leaf"}
  - {root: coredns_kubernetes_dns_programming_duration_seconds_count, type: counter, unit: observations, v: ok, note: "+service_kind; histogram leaf"}
  - {root: coredns_kubernetes_dns_programming_duration_seconds_sum, type: counter, unit: seconds, v: ok, note: "+service_kind; histogram leaf"}
  - {root: coredns_kubernetes_rest_client_requests_total, type: counter, unit: requests, v: ok, note: "+method,code,host"}
  - {root: coredns_local_localhost_requests_total, type: counter, unit: requests, v: ok, note: "no metric-specific labels"}
  - {root: coredns_panics_total, type: counter, unit: count, v: ok, note: "=0 always"}
  - {root: coredns_reload_failed_total, type: counter, unit: failures, v: ok, note: "no metric-specific labels"}
  - {root: coredns_plugin_enabled, type: gauge, unit: bool, v: ok}
enums:
  rcode: [NOERROR(93%), NXDOMAIN(6%), SERVFAIL(1%)]
  proto: [udp(90%), tcp(10%)]
  type: [A, AAAA, PTR, SRV, HTTPS]
  family: "1"
  upstream_to: ["8.8.8.8:53", "8.8.4.4:53"]
```

---

## AWS VPC CNI (`job="integrations/aws-vpc-cni"` — deployment-defined, SK-10; prefix `awscni_`, no namespace prefix) [slug: k8s-vpc-cni]

`awscni_eni_allocated`, `_total_ip_addresses`, `_assigned_ip_addresses`, `_eni_max`, `_ip_max`,
`_ipamd_action_inprogress` (`fn`), `_ipamd_error_count` (C), `_add_ip_req_count` (C),
`_del_ip_req_count` (C; `reason` ∈ {pod_deleted,failed_node}), `_aws_api_latency_ms_count` (C;
`api,error,status`) + `_sum`, `_aws_api_error_count` (C), `_ec2api_req_count` (C), `_ec2api_error_count`
(C), `_reconcile_count` (C), `_total_ipv4_prefixes`(=0), `_no_available_ip_addresses`(=0),
`awscni_build_info`. IPAMD `fn` ∈ {nodeIPPoolReconcile,eniIPPoolReconcile,decreaseIPPool,increaseIPPool}.
⚠ `awscni_aws_api_latency_ms` is a Prometheus **summary** emitting ONLY `_count`+`_sum` (NO `{quantile}`
series) — ✅ live-confirmed (ipamd `:61678/metrics`, 2026-06-13, SK-11 resolved): labels `api`, `error`
(string bool), `status` (HTTP code string). k8s-monitoring does NOT scrape vpc-cni by default; instance=`<podIP>:61678` (SK-10).

```yaml signals
family: awscni
scope: substrate
sink: promrw
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster-name>
  job: integrations/aws-vpc-cni    # Ⓐ deployment-defined (SK-72); not falsifiable on capture stack
  instance: <podIP>:61678
metrics:
  - {root: awscni_eni_allocated, type: gauge, unit: count, v: ok}
  - {root: awscni_total_ip_addresses, type: gauge, unit: count, v: ok}
  - {root: awscni_assigned_ip_addresses, type: gauge, unit: count, v: ok}
  - {root: awscni_eni_max, type: gauge, unit: count, v: ok}
  - {root: awscni_ip_max, type: gauge, unit: count, v: ok}
  - {root: awscni_ipamd_action_inprogress, type: gauge, unit: count, v: ok, note: "fn ∈ {nodeIPPoolReconcile,eniIPPoolReconcile,decreaseIPPool,increaseIPPool}"}
  - {root: awscni_ipamd_error_count, type: counter, unit: errors, v: ok}
  - {root: awscni_add_ip_req_count, type: counter, unit: count, v: ok}
  - {root: awscni_del_ip_req_count, type: counter, unit: count, v: ok, note: "reason ∈ {pod_deleted,failed_node}"}
  - {root: awscni_aws_api_latency_ms_count, type: counter, unit: count, v: ok, note: "summary: ONLY _count+_sum; NO {quantile}; api,error(string bool),status(HTTP code string) — SK-11 live-confirmed"}
  - {root: awscni_aws_api_latency_ms_sum, type: counter, unit: ms, v: ok, note: "summary _sum counterpart"}
  - {root: awscni_aws_api_error_count, type: counter, unit: errors, v: ok}
  - {root: awscni_ec2api_req_count, type: counter, unit: count, v: ok}
  - {root: awscni_ec2api_error_count, type: counter, unit: errors, v: ok}
  - {root: awscni_reconcile_count, type: counter, unit: count, v: ok}
  - {root: awscni_total_ipv4_prefixes, type: gauge, unit: count, v: ok, note: "=0"}
  - {root: awscni_no_available_ip_addresses, type: gauge, unit: count, v: ok, note: "=0"}
  - {root: awscni_build_info, type: gauge, unit: info, v: ok}
note: "⚠ k8s-monitoring does NOT scrape vpc-cni by default; job label Ⓐ"
```

---

## cert-manager (✅ real `job="cert-manager"` annotation-autodiscovery default OR `job="integrations/cert-manager"` when `job_mode: integration`; ns `cert-manager`, container `cert-manager-controller`, instance `<podIP>:9402`) [slug: k8s-cert-manager]

*Provenance: live capture 2026-06-15.*

`certmanager_certificate_ready_status` (G 0/1; per-cert labels carry `namespace="cert-manager"` AND
`exported_namespace`=cert's real ns; `name,condition,issuer_name,issuer_kind,issuer_group="cert-manager.io"`),
`_expiration_timestamp_seconds`, `_renewal_timestamp_seconds`, `_not_after_timestamp_seconds`,
`_not_before_timestamp_seconds`. **`certmanager_certificate_challenge_status`** is event-gated (NOT emitted
at idle — only appears when ACME challenges are active; omit from idle baseline). `certmanager_issuer_ready_status`
(G 0/1; Issuer), `_clusterissuer_ready_status` (G 0/1; ClusterIssuer),
`certmanager_http_acme_client_request_count` (C; `scheme,host,action,method,status`),
`_request_duration_seconds_count` (C) + `_sum`, `certmanager_controller_sync_call_count` (C; `controller`),
`_sync_error_count` (C; =0; `controller`), `certmanager_clock_time_seconds` (G), `certmanager_clock_time_seconds_gauge` (G;
BOTH emitted simultaneously — live-confirmed). Enums: `condition` ∈ {True,False,Unknown} (all three emitted
per cert/issuer), `issuer_kind` ∈ {ClusterIssuer,Issuer}.

```yaml signals
family: certmanager
scope: substrate
sink: promrw
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster-name>
  job: cert-manager                  # annotation-autodiscovery default; "integrations/cert-manager" when job_mode=integration
  namespace: cert-manager
  instance: <podIP>:9402
metrics:
  # Per-cert series — namespace="cert-manager"; exported_namespace=cert's real ns
  - {root: certmanager_certificate_ready_status, type: gauge, unit: bool, v: ok, note: "0/1; namespace=cert-manager AND exported_namespace=cert-real-ns; name,condition,issuer_name,issuer_kind,issuer_group=cert-manager.io"}
  - {root: certmanager_certificate_expiration_timestamp_seconds, type: gauge, unit: seconds, v: ok}
  - {root: certmanager_certificate_renewal_timestamp_seconds, type: gauge, unit: seconds, v: ok}
  - {root: certmanager_certificate_not_after_timestamp_seconds, type: gauge, unit: seconds, v: ok}
  - {root: certmanager_certificate_not_before_timestamp_seconds, type: gauge, unit: seconds, v: ok}
  # certmanager_certificate_challenge_status: event-gated — NOT emitted at idle (ACME challenges only)
  - {root: certmanager_issuer_ready_status, type: gauge, unit: bool, v: ok, note: "0/1; Issuer"}
  - {root: certmanager_clusterissuer_ready_status, type: gauge, unit: bool, v: ok, note: "0/1; ClusterIssuer"}
  - {root: certmanager_http_acme_client_request_count, type: counter, unit: requests, v: ok, note: "scheme,host,action,method,status"}
  - {root: certmanager_http_acme_client_request_duration_seconds, type: summary, unit: seconds, v: ok, note: "Prometheus summary — quantile{0.5,0.9,0.99} + _sum + _count; NO _bucket"}
  - {root: certmanager_controller_sync_call_count, type: counter, unit: calls, v: ok, note: "controller label"}
  - {root: certmanager_controller_sync_error_count, type: counter, unit: errors, v: ok, note: "=0; controller label"}
  - {root: certmanager_clock_time_seconds, type: gauge, unit: seconds, v: ok, note: "BOTH this AND certmanager_clock_time_seconds_gauge emitted simultaneously (live-confirmed 2026-06-15)"}
  - {root: certmanager_clock_time_seconds_gauge, type: gauge, unit: seconds, v: ok}
enums:
  condition: [True, False, Unknown]   # all three emitted per cert/issuer
  issuer_kind: [ClusterIssuer, Issuer]
note: "certmanager_certificate_challenge_status is event-gated (not emitted at idle)"
```

---

## etcd (`job="integrations/etcd"`, instance `<nodeIP>:2381`, one per quorum node, capped at 3) [slug: k8s-etcd]

*Provenance: RKE2 2026-09 observed the ten emitted roots below. Managed EKS does not expose etcd
directly. The two disk-histogram bounds are live-observed; the remaining typed emitter contracts
retain their existing types where capture metadata reported `instrument_types=unknown`. Other rows
remain `v: PENDING` (see cantfind.md SK-49).
Scope: substrate; no blueprint label. One Construct instance per cluster covers all quorum nodes.*

```yaml signals
family: etcd
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
  job: integrations/etcd
  instance: <nodeIP>:2381    # one per control-plane node (capped at 3 quorum members)
metrics:
  # etcd_server_* — per instance
  - {root: etcd_server_has_leader, type: gauge, unit: bool, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,namespace,pod,source,workload; instrument type unknown in capture"}
  - {root: etcd_server_leader_changes_seen_total, type: counter, unit: count, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,namespace,pod,source,workload; instrument type unknown in capture"}
  - {root: etcd_server_proposals_failed_total, type: counter, unit: count, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,namespace,pod,source,workload; instrument type unknown in capture"}
  - {root: etcd_server_quota_backend_bytes, type: gauge, unit: bytes, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,namespace,pod,source,workload; instrument type unknown in capture"}
  # etcd_disk_* — per instance
  - {root: etcd_disk_wal_fsync_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,workload; buckets [0.001,0.002,0.004,0.008,0.016,0.032,0.064,0.128,0.256,0.512,1.024,2.048,4.096,8.192]"}
  - {root: etcd_disk_backend_commit_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,workload; buckets [0.001,0.002,0.004,0.008,0.016,0.032,0.064,0.128,0.256,0.512,1.024,2.048,4.096,8.192]"}
  - {root: etcd_disk_backend_defrag_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,workload; buckets [0.1,0.2,0.4,0.8,1.6,3.2,6.4,12.8,25.6,51.2,102.4,204.8,409.6]"}
  - {root: etcd_disk_backend_snapshot_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,workload; buckets [0.01,0.02,0.04,0.08,0.16,0.32,0.64,1.28,2.56,5.12,10.24,20.48,40.96,81.92,163.84,327.68,655.36]"}
  - {root: etcd_disk_wal_write_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,workload; buckets [0.001,0.002,0.004,0.008,0.016,0.032,0.064,0.128,0.256,0.512,1.024,2.048,4.096,8.192]"}
  # etcd_mvcc_db_* — per instance
  - {root: etcd_mvcc_db_total_size_in_bytes, type: gauge, unit: bytes, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,namespace,pod,source,workload; instrument type unknown in capture"}
  - {root: etcd_mvcc_db_total_size_in_use_in_bytes, type: gauge, unit: bytes, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,namespace,pod,source,workload; instrument type unknown in capture"}
  - {root: etcd_mvcc_hash_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,workload; buckets [0.01,0.02,0.04,0.08,0.16,0.32,0.64,1.28,2.56,5.12,10.24,20.48,40.96,81.92,163.84]"}
  - {root: etcd_mvcc_hash_rev_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,workload; buckets [0.01,0.02,0.04,0.08,0.16,0.32,0.64,1.28,2.56,5.12,10.24,20.48,40.96,81.92,163.84]"}
  # etcd_network_client_* — per instance
  - {root: etcd_network_client_grpc_received_bytes_total, type: counter, unit: bytes, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,namespace,pod,source,workload; instrument type unknown in capture"}
  - {root: etcd_network_client_grpc_sent_bytes_total, type: counter, unit: bytes, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,namespace,pod,source,workload; instrument type unknown in capture"}
  - {root: etcd_lease_object_counts, type: histogram, unit: count, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,instance,job,k8s_cluster_name,le,namespace,service,source; buckets [10,50,100,500,1000,2500,5000]"}
  - {root: etcd_server_apply_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,op,pod,source,success,version,workload; buckets [0.0001,0.0002,0.0004,0.0008,0.0016,0.0032,0.0064,0.0128,0.0256,0.0512,0.1024,0.2048,0.4096,0.8192,1.6384,3.2768,6.5536,13.1072,26.2144,52.4288]"}
  - {root: etcd_server_range_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,success,workload; buckets [0.0001,0.0002,0.0004,0.0008,0.0016,0.0032,0.0064,0.0128,0.0256,0.0512,0.1024,0.2048,0.4096,0.8192,1.6384,3.2768,6.5536,13.1072,26.2144,52.4288]"}
  - {root: etcd_snap_db_fsync_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,workload; buckets [0.001,0.002,0.004,0.008,0.016,0.032,0.064,0.128,0.256,0.512,1.024,2.048,4.096,8.192]"}
  - {root: etcd_snap_db_save_total_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,workload; buckets [0.1,0.2,0.4,0.8,1.6,3.2,6.4,12.8,25.6,51.2]"}
  - {root: etcd_snap_fsync_duration_seconds, type: histogram, unit: seconds, v: observed, note: "observed RKE2 2026-09; labels cloud,cluster,component,container,instance,job,k8s_cluster_name,le,namespace,pod,source,workload; buckets [0.001,0.002,0.004,0.008,0.016,0.032,0.064,0.128,0.256,0.512,1.024,2.048,4.096,8.192]"}
  # etcd_network_peer_* — per instance × peer (To label = peer ID)
  - {root: etcd_network_peer_received_bytes_total, type: counter, unit: bytes, v: PENDING, note: "To label = peer ID"}
  - {root: etcd_network_peer_sent_bytes_total, type: counter, unit: bytes, v: PENDING}
  - {root: etcd_network_peer_sent_failures_total, type: counter, unit: count, v: PENDING, note: "=0 (healthy)"}
  - {root: etcd_network_peer_round_trip_time_seconds, type: histogram, unit: seconds, v: PENDING, note: "per instance×peer; To label; buckets doc-sourced — see SK-49"}
  # gRPC server — per instance × (grpc_type, grpc_service, grpc_method, grpc_code)
  - {root: grpc_server_handled_total, type: counter, unit: count, v: PENDING, note: "grpc_type,grpc_service,grpc_method,grpc_code labels"}
  - {root: grpc_server_started_total, type: counter, unit: count, v: PENDING}
  - {root: grpc_server_handling_seconds, type: histogram, unit: seconds, v: PENDING, note: "grpc_type,grpc_service,grpc_method (no grpc_code); buckets doc-sourced — see SK-49"}
  # process self-metrics — per instance
  - {root: process_resident_memory_bytes, type: gauge, unit: bytes, v: PENDING, note: "~100MB representative"}
enums:
  grpc_type: [unary]
  grpc_service: ["etcdserverpb.KV", "etcdserverpb.Watch", "etcdserverpb.Lease"]
  grpc_method: [Range, Put, Watch]
  grpc_code: [OK]
note: "RKE2-observed rows are marked observed; managed EKS does not expose etcd. Unobserved rows stay PENDING. See cantfind.md SK-49"
```

### Coverage-audit disposition - RKE2 etcd 2026-09

| Raw row | Verdict | Evidence |
|---|---|---|
| `etcd_bookmark_counts` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_cluster_version` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_debugging_auth_revision` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_disk_backend_commit_rebalance_duration_seconds` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_disk_backend_commit_spill_duration_seconds` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_disk_backend_commit_write_duration_seconds` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_lease_granted_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_lease_renewed_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_lease_revoked_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_lease_ttl_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_compact_revision` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_current_revision` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_db_compaction_keys_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_db_compaction_last` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_db_compaction_pause_duration_milliseconds` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_db_compaction_total_duration_milliseconds` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_events_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_index_compaction_pause_duration_milliseconds` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_keys_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_pending_events_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_slow_watcher_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_total_put_size_in_bytes` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_watch_stream_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_mvcc_watcher_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_server_lease_expired_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_snap_save_marshalling_duration_seconds` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_snap_save_total_duration_seconds` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_store_expires_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_store_reads_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_store_watch_requests_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_store_watchers` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_debugging_store_writes_total` | debug-only | observed RKE2 2026-09; debugging namespace is excluded from the baseline contract |
| `etcd_disk_defrag_inflight` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_disk_wal_write_bytes_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_grpc_proxy_cache_hits_total` | proxy-only | observed RKE2 2026-09; grpc-proxy-only family is excluded from the direct etcd baseline |
| `etcd_grpc_proxy_cache_keys_total` | proxy-only | observed RKE2 2026-09; grpc-proxy-only family is excluded from the direct etcd baseline |
| `etcd_grpc_proxy_cache_misses_total` | proxy-only | observed RKE2 2026-09; grpc-proxy-only family is excluded from the direct etcd baseline |
| `etcd_grpc_proxy_events_coalescing_total` | proxy-only | observed RKE2 2026-09; grpc-proxy-only family is excluded from the direct etcd baseline |
| `etcd_grpc_proxy_watchers_coalescing_total` | proxy-only | observed RKE2 2026-09; grpc-proxy-only family is excluded from the direct etcd baseline |
| `etcd_mvcc_db_open_read_transactions` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_mvcc_delete_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_mvcc_put_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_mvcc_range_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_mvcc_txn_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_network_known_peers` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_requests_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_client_requests_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_feature_enabled` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_go_version` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_health_failures` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_health_success` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_heartbeat_send_failures_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_id` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_is_leader` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_is_learner` | learner-only | observed RKE2 2026-09; learner topology is excluded from the quorum baseline |
| `etcd_server_learner_promote_successes` | learner-only | observed RKE2 2026-09; learner topology is excluded from the quorum baseline |
| `etcd_server_proposals_applied_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_proposals_committed_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_proposals_pending` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_read_indexes_failed_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_slow_apply_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_slow_read_indexes_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_snapshot_apply_in_progress_total` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |
| `etcd_server_version` | untyped | observed RKE2 2026-09 name and labels, but capture metadata records instrument_types=unknown |

---

## Cluster Autoscaler (`job="integrations/cluster-autoscaler"` Ⓐ; emits `rest_client_*`) [slug: k8s-cluster-autoscaler]

> ⚠ Note (live capture): EKS+Karpenter stacks run **Karpenter, not cluster-autoscaler** — real `job="karpenter"`, ns `kube-system`, `karpenter_build_info` version `1.13.0`. A future `karpenter` add-on construct is the realistic EKS equivalent; cluster-autoscaler remains valid for non-Karpenter clusters.

`cluster_autoscaler_cluster_safe_to_autoscale` (G 0/1; =1), `_nodes_count` (`state`),
`_node_groups_count` (`node_group_type`), `_node_group_target_count`, `_unschedulable_pods_count`
(`type` ∈ {unschedulable,timeout}), `_cluster_cpu_current_cores`, `_cluster_memory_current_bytes`,
`_cpu_limits_cores` (`direction` ∈ {up,down}), `_memory_limits_bytes`, `_last_activity` (`activity`),
`_function_duration_seconds` (H; `function`), `_errors_total` (C), `_scaled_up_nodes_total` (C),
`_failed_scale_ups_total` (C; `reason`), `_scaled_down_nodes_total` (C; `reason`),
`_evicted_pods_total` (C; `eviction_result`), `_unneeded_nodes_count`, `_unremovable_nodes_count`
(`reason`), `_scale_down_in_cooldown` (G 0/1), `_aws_request_duration_seconds` (H; `endpoint,status`),
`rest_client_requests_total` (C; `code,method,host`). ⚠ Three metrics intentionally NOT emitted:
`binpacking_heterogeneity`, `max_node_skip_eval_duration_seconds`, `inconsistent_instances_migs_count`.

```yaml signals
family: cluster_autoscaler
scope: substrate
sink: promrw
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster-name>
  job: integrations/cluster-autoscaler    # Ⓐ assumed — absent on EKS-Karpenter stacks
metrics:
  - {root: cluster_autoscaler_cluster_safe_to_autoscale, type: gauge, unit: bool, v: ok, note: "0/1; =1"}
  - {root: cluster_autoscaler_nodes_count, type: gauge, unit: count, v: ok, note: state label}
  - {root: cluster_autoscaler_node_groups_count, type: gauge, unit: count, v: ok, note: node_group_type label}
  - {root: cluster_autoscaler_node_group_target_count, type: gauge, unit: count, v: ok}
  - {root: cluster_autoscaler_unschedulable_pods_count, type: gauge, unit: count, v: ok, note: "type ∈ {unschedulable,timeout}"}
  - {root: cluster_autoscaler_cluster_cpu_current_cores, type: gauge, unit: cores, v: ok}
  - {root: cluster_autoscaler_cluster_memory_current_bytes, type: gauge, unit: bytes, v: ok}
  - {root: cluster_autoscaler_cpu_limits_cores, type: gauge, unit: cores, v: ok, note: "direction ∈ {up,down}"}
  - {root: cluster_autoscaler_memory_limits_bytes, type: gauge, unit: bytes, v: ok}
  - {root: cluster_autoscaler_last_activity, type: gauge, unit: seconds, v: ok, note: activity label}
  - {root: cluster_autoscaler_function_duration_seconds, type: histogram, unit: seconds, v: ok, note: function label}
  - {root: cluster_autoscaler_errors_total, type: counter, unit: errors, v: ok}
  - {root: cluster_autoscaler_scaled_up_nodes_total, type: counter, unit: count, v: ok}
  - {root: cluster_autoscaler_failed_scale_ups_total, type: counter, unit: count, v: ok, note: reason label}
  - {root: cluster_autoscaler_scaled_down_nodes_total, type: counter, unit: count, v: ok, note: reason label}
  - {root: cluster_autoscaler_evicted_pods_total, type: counter, unit: count, v: ok, note: eviction_result label}
  - {root: cluster_autoscaler_unneeded_nodes_count, type: gauge, unit: count, v: ok}
  - {root: cluster_autoscaler_unremovable_nodes_count, type: gauge, unit: count, v: ok, note: reason label}
  - {root: cluster_autoscaler_scale_down_in_cooldown, type: gauge, unit: bool, v: ok, note: "0/1"}
  - {root: cluster_autoscaler_aws_request_duration_seconds, type: histogram, unit: seconds, v: ok, note: "endpoint,status labels"}
  - {root: rest_client_requests_total, type: counter, unit: requests, v: ok, note: "code,method,host labels"}
not_emitted: [binpacking_heterogeneity, max_node_skip_eval_duration_seconds, inconsistent_instances_migs_count]
```

---

## AWS EBS CSI Driver (`job="integrations/aws-ebs-csi-driver"` — deployment-defined, SK-10) [slug: k8s-ebs-csi]

> ✅ **Live-verified (staff stack, aws-ebs-csi-driver controller `:3301` metrics endpoint, 2026-06-13 —
> SK-12 resolved w/ correction).** The driver controller endpoint emits ONLY these three families:

`aws_ebs_csi_api_request_duration_seconds` (H; `request` = EC2 API request type),
`aws_ebs_csi_ec2_collector_duration_seconds` (H; controller-level, no per-volume label),
`aws_ebs_csi_ec2_collector_scrapes_total` (C; controller-level, no per-volume label).
⚠ **The driver emits NO `volume_id`-labelled series at all** — synthkit's former
`aws_ebs_csi_{read,write}_*`/`_volume_queue_length`/`_*_io_latency_seconds`/`_exceeded_*` volume series
are DROPPED. Per-volume identity lives in CloudWatch `AWS/EBS dimension_VolumeId` (§2.1.5, SK-6) and
kubelet `kubelet_volume_stats_*` (labelled by `persistentvolumeclaim`, §2.2). `_api_request_errors_total`/
`_api_request_throttles_total`/`csi_sidecar_operations_seconds` are NOT emitted (errors/throttles series
only exist under actual errors — reproduce the absence; sidecar metrics are a separate endpoint).
⚠ Deprecated `cloudprovider_aws_*` NOT emitted. The `job` label is deployment-defined: k8s-monitoring does
NOT scrape EBS-CSI by default (EKS-managed addon); instance=`<podIP>:3301` (SK-10).

```yaml signals
family: aws_ebs_csi
scope: substrate
sink: promrw
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster-name>
  job: integrations/aws-ebs-csi-driver    # Ⓐ deployment-defined (SK-72); not falsifiable on capture stack
  instance: <podIP>:3301
metrics:
  - {root: aws_ebs_csi_api_request_duration_seconds, type: histogram, unit: seconds, v: ok, note: "request label = EC2 API request type; controller-level, NO volume_id"}
  - {root: aws_ebs_csi_ec2_collector_duration_seconds, type: histogram, unit: seconds, v: ok, note: "controller-level, no per-volume label"}
  - {root: aws_ebs_csi_ec2_collector_scrapes_total, type: counter, unit: count, v: ok, note: "controller-level, no per-volume label"}
not_emitted: [aws_ebs_csi_api_request_errors_total, aws_ebs_csi_api_request_throttles_total, csi_sidecar_operations_seconds, "cloudprovider_aws_* (deprecated)"]
dropped_from_synthkit: ["aws_ebs_csi_{read,write}_*", "aws_ebs_csi_volume_queue_length", "aws_ebs_csi_*_io_latency_seconds", "aws_ebs_csi_exceeded_*"]
note: "⚠ NO volume_id-labelled series; per-volume lives in aws_ebs_* (CW) + kubelet_volume_stats_* (kubelet)"
```

---

## KSM Ingress (`job="integrations/kubernetes/kube-state-metrics"` — reuses KSM job) [slug: k8s-ksm-ingress]

`kube_ingress_info` (`ingressclass`), `kube_ingress_path` (`host,path,path_type,service_name,
service_port`), `kube_ingress_tls` (`tls_host,secret`), `kube_ingress_created`, `kube_ingress_labels`,
`kube_ingress_annotations` (ALPHA), `kube_ingress_metadata_resource_version` (ALPHA). ⚠ **`cluster`
injection MANDATORY (I16):** KSM's default `kube_ingress_*` labels are only `{namespace,ingress}`, so
two clusters with same namespace+name collide — the emitter explicitly injects `cluster`+
`k8s_cluster_name`. This is the only KSM family where the emitter adds `cluster` beyond the base.

```yaml signals
family: kube_ingress
scope: substrate
sink: promrw
labels:
  cluster: <cluster>                      # MANDATORY injection (I16) — default KSM labels omit it
  k8s_cluster_name: <cluster-name>
  job: integrations/kubernetes/kube-state-metrics
metrics:
  - {root: kube_ingress_info, type: gauge, unit: info, v: ok, note: ingressclass label}
  - {root: kube_ingress_path, type: gauge, unit: info, v: ok, note: "host,path,path_type,service_name,service_port labels"}
  - {root: kube_ingress_tls, type: gauge, unit: info, v: ok, note: "tls_host,secret labels"}
  - {root: kube_ingress_created, type: gauge, unit: seconds, v: ok}
  - {root: kube_ingress_labels, type: gauge, unit: info, v: ok}
  - {root: kube_ingress_annotations, type: gauge, unit: info, v: assumed, note: ALPHA}
  - {root: kube_ingress_metadata_resource_version, type: gauge, unit: count, v: assumed, note: ALPHA}
note: "⚠ cluster injection MANDATORY (I16): default kube_ingress_* only carries {namespace,ingress}; emitter explicitly adds cluster+k8s_cluster_name — the only KSM family requiring this"
```

---

## Karpenter (`job="karpenter"`, ns `kube-system`, container `controller`, port 8080; v1.13.0 — SK-72 resolved 2026-06-16) [slug: k8s-karpenter]

*Provenance: live a live reference EKS cluster capture 2026-06-16 (svc-group-b.md §1.A). Container name `controller` (not `karpenter`) — live-confirmed via `kube_pod_container_info`. EKS-Karpenter replaces cluster-autoscaler on this stack.*

> ⚠ **Cardinality cap — offering price.** `karpenter_cloudprovider_instance_type_offering_price_estimate` is ~9261 series live (1034 instance types × ~3 AZs × 3 capacity types). Synthkit emits a BOUNDED representative subset: 10 instance types × 3 AZs × 3 capacity types = 90 series. `capacity_type` ∈ {on-demand, spot, reserved} (the reference cluster recon 2026-06-16 — Karpenter v1.x always emits all three; `reserved` carries `offering_available=0` when no capacity reservation is configured). Dashboards that topk-filter on this metric still work.

> ⚠ **Two SUMMARY metrics** (not histograms): `karpenter_nodes_termination_duration_seconds` and `karpenter_pods_startup_duration_seconds` emit quantile series (quantile ∈ {0.0,0.5,0.9,0.99,1.0} as STORED — the exporter prints 0 and 1; Prometheus v3 normalises them) + _count/_sum with NO _bucket. All other duration/scheduling families are histograms.

> ⚠ **`nodepools_allowed_disruptions` reason is PascalCase** (Empty|Underutilized) — ALL other karpenter reason labels are lowercase. Live-confirmed quirk.

> ⚠ **Per-pod correlation:** leader-elected domain metrics (`karpenter_*` families) stamp the leader pod only. `go_*` / `process_*` / `controller_runtime_*` stamp both replicas. `kube_pod_container_info.container="controller"` (NOT "karpenter" — that is the deployment name).

Key families (leader-only unless noted): `karpenter_build_info` (G=1; BOTH replicas — carries `version,goversion,goarch,commit`), `karpenter_cluster_state_node_count` (G), `karpenter_cluster_state_synced` (G=1), `karpenter_cluster_utilization_percent` (G; `resource_type` ∈ {cpu,memory,pods,ephemeral_storage}), `karpenter_cloudprovider_duration_seconds` (H; `controller,method,provider=aws`; buckets 0.005…10+Inf), `karpenter_cloudprovider_batcher_batch_size` (H; custom int buckets 1,2,4,5,10…1000+Inf), `karpenter_cloudprovider_batcher_batch_time_seconds` (H), `karpenter_cloudprovider_errors_total` (C; `controller,error,method,provider`), `karpenter_cloudprovider_instance_type_{cpu_cores,memory_bytes,offering_available,offering_price_estimate}` (G; `instance_type[,zone,capacity_type]`), `karpenter_nodeclaims_{created,disrupted,terminated,instance_termination_duration_seconds,termination_duration_seconds}_*` (C/H/SUMMARY), `karpenter_nodepools_{usage,limit,cost_total,allowed_disruptions,nodes_consuming_budgets}` (G), `karpenter_nodes_{allocatable,created_total,current_lifetime_seconds,drained_total,lifetime_duration_seconds,system_overhead,terminated_total,termination_duration_seconds,total_daemon_limits,total_daemon_requests,total_pod_limits,total_pod_requests}`, `karpenter_pods_{bound_duration_seconds,drained_total,eviction_requests_total,provisioning_{bound,startup}_duration_seconds,scheduling_decision_duration_seconds,startup_duration_seconds,state}` (C/G/H/SUMMARY), `karpenter_scheduler_{ignored_pods_count,queue_depth,scheduling_duration_seconds,unschedulable_pods_count}`, `karpenter_interruption_{deleted_messages_total,message_queue_duration_seconds,received_messages_total}`, `karpenter_voluntary_disruption_{consolidation_timeouts_total,decision_evaluation_duration_seconds,decisions_by_nodepool_total,decisions_total,eligible_nodes}`.

Rich `karpenter_nodes_allocatable` labels (live recon): `arch,capacity_type,instance_category,instance_cpu,instance_cpu_manufacturer,instance_ebs_bandwidth,instance_family,instance_generation,instance_hypervisor,instance_memory,instance_network_bandwidth,instance_size,instance_tenancy,instance_type,node_name,nodepool,os,region,resource_type,zone,zone_id` (plus `instance_capability_flex,instance_cpu_sustained_clock_speed_mhz,instance_encryption_in_transit_supported`).

All-pods families: `controller_runtime_reconcile_total` (C; `controller,result`; controllers: node.termination,node.drift,nodeclaim.disruption,nodeclaim.lifecycle,disruption,provisioner), `controller_runtime_active_workers` (G), `controller_runtime_max_concurrent_reconciles` (G), `go_goroutines`, `go_threads`, `go_gc_duration_seconds` (SUMMARY quantile 0.0/0.25/0.5/0.75/1.0 as STORED), `go_memstats_{alloc_bytes,heap_alloc_bytes,heap_inuse_bytes}`, `process_{cpu_seconds_total,resident_memory_bytes,open_fds,max_fds}`.

Scheduling histogram bucket sets (live recon svc-group-b.md §1.A):
- `cloudprovider_duration_seconds` / `batcher_batch_time_seconds`: le = `0.005,0.01,0.025,0.05,0.1,0.25,0.5,1.0,2.5,5.0,10.0,+Inf` (12 buckets)
- `scheduler_scheduling_duration_seconds` / `pods_scheduling_decision_duration_seconds` / `interruption_message_queue_duration_seconds` / `voluntary_disruption_decision_evaluation_duration_seconds` / `pods_bound_duration_seconds` / `pods_provisioning_bound_duration_seconds` / `pods_provisioning_startup_duration_seconds` / `nodeclaims_instance_termination_duration_seconds` / `nodeclaims_termination_duration_seconds` (histogram variant): le = `0.005,0.01,0.025,0.05,0.1,0.15,0.2,0.25,0.3,0.35,0.4,0.45,0.5,0.6,0.7,0.8,0.9,1.0,1.25,1.5,1.75,2.0,2.5,3.0,3.5,4.0,4.5,5.0,6.0,7.0,8.0,9.0,10.0,15.0,20.0,25.0,30.0,40.0,50.0,60.0,120.0,150.0,300.0,450.0,600.0,+Inf` (46 buckets)
- `batcher_batch_size`: le (STORED form) = `1.0,2.0,4.0,5.0,10.0,15.0,20.0,25.0,30.0,40.0,50.0,60.0,70.0,80.0,90.0,100.0,125.0,150.0,175.0,200.0,225.0,250.0,275.0,300.0,350.0,400.0,450.0,500.0,550.0,600.0,700.0,800.0,900.0,1000.0,+Inf` (35 buckets) (35 buckets)
- `nodes_lifetime_duration_seconds`: le (STORED form) = `900.0,1800.0,2700.0,3600.0,7200.0,14400.0,21600.0,28800.0,36000.0,43200.0,57600.0,72000.0,86400.0,172800.0,259200.0,432000.0,864000.0,1.296e+06,1.728e+06,2.16e+06,2.592e+06,+Inf` (22 buckets — ⚠ the four largest cross general notation's exponent-6 switch point and are STORED in scientific form, not as `1296000.0`)

```yaml signals
family: karpenter
scope: substrate
sink: promrw
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster-name>
  job: karpenter
  namespace: kube-system
  container: controller          # NOT "karpenter" — kube_pod_container_info.container=controller
  instance: <podIP>:8080
  endpoint: http-metrics
metrics:
  # Info / state (leader)
  - {root: karpenter_build_info, type: gauge, unit: info, v: ok, note: "BOTH replicas; version=1.13.0 goversion=go1.26.4 goarch=arm64 commit=2be9554"}
  - {root: karpenter_cluster_state_node_count, type: gauge, unit: count, v: ok}
  - {root: karpenter_cluster_state_synced, type: gauge, unit: bool, v: ok, note: "=1"}
  - {root: karpenter_cluster_state_unsynced_time_seconds, type: gauge, unit: seconds, v: ok, note: "=0 healthy"}
  - {root: karpenter_cluster_utilization_percent, type: gauge, unit: percent, v: ok, note: "resource_type ∈ {cpu,memory,pods,ephemeral_storage}"}
  # Cloudprovider (leader)
  - {root: karpenter_cloudprovider_duration_seconds, type: histogram, unit: seconds, v: ok, note: "controller,method,provider=aws; le 0.005…10+Inf"}
  - {root: karpenter_cloudprovider_batcher_batch_size, type: histogram, unit: count, v: ok, note: "le 1,2,4,5,10…1000,+Inf"}
  - {root: karpenter_cloudprovider_batcher_batch_time_seconds, type: histogram, unit: seconds, v: ok}
  - {root: karpenter_cloudprovider_errors_total, type: counter, unit: errors, v: ok, note: "controller,error(InsufficientCapacityError|NodeClaimNotFoundError),method,provider"}
  - {root: karpenter_cloudprovider_instance_type_cpu_cores, type: gauge, unit: cores, v: ok, note: instance_type label}
  - {root: karpenter_cloudprovider_instance_type_memory_bytes, type: gauge, unit: bytes, v: ok, note: instance_type label}
  - {root: karpenter_cloudprovider_instance_type_offering_available, type: gauge, unit: bool, v: ok, note: "instance_type,zone,capacity_type∈{on-demand,spot,reserved}; reserved=0 (no reservation configured); bounded subset — see cardinality cap note"}
  - {root: karpenter_cloudprovider_instance_type_offering_price_estimate, type: gauge, unit: usd_per_hour, v: ok, note: "instance_type,zone,capacity_type∈{on-demand,spot,reserved}; ~9261 live; synthkit emits 90 (cardinality cap)"}
  # NodeClaims (leader)
  - {root: karpenter_nodeclaims_created_total, type: counter, unit: count, v: ok, note: "min_values_relaxed,nodepool,reason=provisioned"}
  - {root: karpenter_nodeclaims_disrupted_total, type: counter, unit: count, v: ok, note: "nodepool,reason(empty|spot_interrupted|underutilized|insufficient_capacity); capacity_type ABSENT when reason=insufficient_capacity (I13)"}
  - {root: karpenter_nodeclaims_instance_termination_duration_seconds, type: histogram, unit: seconds, v: ok, note: "nodepool; scheduling buckets 46"}
  - {root: karpenter_nodeclaims_terminated_total, type: counter, unit: count, v: ok, note: "nodepool,reason"}
  - {root: karpenter_nodeclaims_termination_duration_seconds, type: histogram, unit: seconds, v: ok, note: "nodepool; scheduling buckets 46"}
  # NodePools (leader)
  - {root: karpenter_nodepools_allowed_disruptions, type: gauge, unit: count, v: ok, note: "nodepool,reason PascalCase ∈ {Empty,Underutilized} — exception to lowercase-reason rule"}
  - {root: karpenter_nodepools_cost_total, type: gauge, unit: usd_per_hour, v: ok, note: nodepool label}
  - {root: karpenter_nodepools_limit, type: gauge, unit: various, v: ok, note: "nodepool,resource_type ∈ {cpu,memory}"}
  - {root: karpenter_nodepools_nodes_consuming_budgets, type: gauge, unit: count, v: ok, note: nodepool label}
  - {root: karpenter_nodepools_usage, type: gauge, unit: various, v: ok, note: "nodepool,resource_type ∈ {cpu,memory,ephemeral_storage,hugepages_*,nodes,pods,vpc.amazonaws.com/pod_eni}"}
  # Nodes (leader)
  - {root: karpenter_nodes_allocatable, type: gauge, unit: various, v: ok, note: "rich topology labels: arch,capacity_type,instance_*,node_name,nodepool,os,region,resource_type,zone,zone_id"}
  - {root: karpenter_nodes_created_total, type: counter, unit: count, v: ok, note: "nodepool,capacity_type,arch,os,instance_type"}
  - {root: karpenter_nodes_current_lifetime_seconds, type: gauge, unit: seconds, v: ok, note: "arch,capacity_type,instance_type,node_name,nodepool,os,region,zone,zone_id"}
  - {root: karpenter_nodes_drained_total, type: counter, unit: count, v: ok, note: "nodepool,reason"}
  - {root: karpenter_nodes_lifetime_duration_seconds, type: histogram, unit: seconds, v: ok, note: "nodepool; lifetime buckets 900s…2.592e6s,+Inf"}
  - {root: karpenter_nodes_system_overhead, type: gauge, unit: various, v: ok, note: "same topology labels as nodes_allocatable"}
  - {root: karpenter_nodes_terminated_total, type: counter, unit: count, v: ok, note: "nodepool,capacity_type,arch,os,instance_type"}
  - {root: karpenter_nodes_termination_duration_seconds, type: summary, unit: seconds, v: ok, note: "SUMMARY — quantile ∈ {0,0.5,0.9,0.99,1} + _count/_sum; NO _bucket; nodepool label"}
  - {root: karpenter_nodes_total_daemon_limits, type: gauge, unit: various, v: ok, note: "same topology as nodes_allocatable"}
  - {root: karpenter_nodes_total_daemon_requests, type: gauge, unit: various, v: ok}
  - {root: karpenter_nodes_total_pod_limits, type: gauge, unit: various, v: ok}
  - {root: karpenter_nodes_total_pod_requests, type: gauge, unit: various, v: ok}
  # Pods (leader)
  - {root: karpenter_pods_bound_duration_seconds, type: histogram, unit: seconds, v: ok, note: "scheduling buckets 46"}
  - {root: karpenter_pods_drained_total, type: counter, unit: count, v: ok, note: nodepool label}
  - {root: karpenter_pods_eviction_requests_total, type: counter, unit: count, v: ok, note: nodepool label}
  - {root: karpenter_pods_provisioning_bound_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: karpenter_pods_provisioning_startup_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: karpenter_pods_scheduling_decision_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: karpenter_pods_startup_duration_seconds, type: summary, unit: seconds, v: ok, note: "SUMMARY — quantile ∈ {0,0.5,0.9,0.99,1} + _count/_sum; NO _bucket"}
  - {root: karpenter_pods_state, type: gauge, unit: count, v: ok, note: "arch,capacity_type,exported_namespace,instance_type,nodepool,phase(Running|Pending|Failed),ready,scheduled,zone"}
  # Scheduler (leader)
  - {root: karpenter_scheduler_ignored_pods_count, type: gauge, unit: count, v: ok}
  - {root: karpenter_scheduler_queue_depth, type: gauge, unit: count, v: ok}
  - {root: karpenter_scheduler_scheduling_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: karpenter_scheduler_unschedulable_pods_count, type: gauge, unit: count, v: ok}
  # Interruption (leader)
  - {root: karpenter_interruption_deleted_messages_total, type: counter, unit: count, v: ok}
  - {root: karpenter_interruption_message_queue_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: karpenter_interruption_received_messages_total, type: counter, unit: count, v: ok, note: "message_type ∈ {instance_terminated,no_op,rebalance_recommendation,scheduled_change,spot_interrupted}"}
  # Voluntary disruption (leader)
  - {root: karpenter_voluntary_disruption_consolidation_timeouts_total, type: counter, unit: count, v: ok}
  - {root: karpenter_voluntary_disruption_decision_evaluation_duration_seconds, type: histogram, unit: seconds, v: ok, note: "consolidation_type ∈ {empty,single,multi}; scheduling buckets 46"}
  - {root: karpenter_voluntary_disruption_decisions_by_nodepool_total, type: counter, unit: count, v: ok, note: "consolidation_type,decision,nodepool,reason"}
  - {root: karpenter_voluntary_disruption_decisions_total, type: counter, unit: count, v: ok, note: "consolidation_type,decision,reason"}
  - {root: karpenter_voluntary_disruption_eligible_nodes, type: gauge, unit: count, v: ok, note: "reason ∈ {drifted,empty,underutilized}"}
  # All-pods shared
  - {root: controller_runtime_reconcile_total, type: counter, unit: count, v: ok, note: "controller ∈ {node.termination,node.drift,nodeclaim.disruption,nodeclaim.lifecycle,disruption,provisioner}; result ∈ {error,requeue,requeue_after,success}"}
  - {root: controller_runtime_active_workers, type: gauge, unit: count, v: ok}
  - {root: controller_runtime_max_concurrent_reconciles, type: gauge, unit: count, v: ok}
  - {root: go_goroutines, type: gauge, unit: count, v: ok}
  - {root: go_gc_duration_seconds, type: summary, unit: seconds, v: ok, note: "SUMMARY quantile ∈ {0,0.25,0.5,0.75,1}"}
  - {root: process_cpu_seconds_total, type: counter, unit: seconds, v: ok}
  - {root: process_resident_memory_bytes, type: gauge, unit: bytes, v: ok}
note: "container='controller' (NOT 'karpenter'); offering_price capped at 90 series (3 capacity_types incl reserved); 2 SUMMARYs (termination+startup); nodepools_allowed_disruptions reason PascalCase"
```

---

## Argo CD (`job="argocd-metrics"` / `"argocd-server-metrics"` / `"argocd-repo-server-metrics"`, ns `argocd` — v3.4.3, 2026-06-16) [slug: k8s-argocd]

*Provenance: live a live reference EKS cluster capture 2026-06-16 (svc-group-b.md §2.A). 49 metric names. Version v3.4.3 (Helm chart argo-cd-9.5.21).*

> ⚠ **Four distinct scrape jobs / ports** — all substrate-scoped but each component has its own job label:
> `job=argocd-metrics` → app-controller (port 8082) + applicationset-controller (port 8080)
> `job=argocd-server-metrics` → server (port 8083)
> `job=argocd-repo-server-metrics` → repo-server (port 8084)
> `job=argocd-metrics` also used for redis_exporter sidecar (port 9121) scraped from argocd-redis pod.

> ⚠ **Two redis histogram families (version artifact):** app-controller emits `argocd_redis_request_duration_{bucket,count,sum}` (le 0.01,0.05,0.1,0.25,0.5,1.0,2.0,+Inf; has `hostname` label); repo-server emits `argocd_redis_request_duration_seconds_{bucket,count,sum}` (le 0.1,0.25,0.5,1.0,2.0,+Inf; no hostname). Both are emitted.

> ⚠ **NOT present on this stack:** `controller_runtime_*` (argocd does not emit it), `argocd_notifications_*` (not scraped).

> ⚠ **Per-pod correlation:** app-controller is a StatefulSet (pod `argocd-application-controller-0`) — stream label carries `k8s_statefulset_name`; all others have `k8s_deployment_name`. `kube_pod_container_info` containers: `application-controller`, `applicationset-controller`, `server`, `repo-server`, `redis` (the Redis process), `metrics` (redis_exporter sidecar).

Metric families: `argocd_app_info` (G; `autosync_enabled,dest_namespace,dest_server,health_status,name,project,repo,sync_status`), `argocd_app_k8s_request_total` (C), `argocd_app_orphaned_resources_count` (G), `argocd_app_reconcile` (H; le 0.25,0.5,1,2,4,8,16,+Inf; `dest_server` only), `argocd_app_sync_duration_seconds_total` (C), `argocd_app_sync_total` (C; `dry_run,name,phase,project`), `argocd_cluster_{api_resource_objects,api_resources,cache_age_seconds,connection_status,events_total,info}` (G/C), `argocd_git_request_total` / `argocd_git_request_duration_seconds` (C+H; `repo,request_type ∈ {fetch,ls-remote}`; le 0.1,0.25,0.5,1,2,4,10,20,+Inf), `argocd_info` (G; `version=v3.4.3`), `argocd_kubectl_exec_{pending,total}` (G/C), `argocd_kubectl_{rate_limiter,request,request_size_bytes,response_size_bytes}_duration_seconds`/`_bytes` (H; le 0.005,0.1,0.5,2,8,30,+Inf), `argocd_kubectl_{request_retries_total,requests_total,transport_cache_entries,transport_create_calls_total}`, `argocd_redis_request_{duration,total}`, `argocd_redis_request_duration_seconds_*`, `argocd_repo_pending_request_total`, `argocd_resource_events_{processed_in_batch,processing}`. `workqueue_*` family (per controller ∈ {app_hydration_queue,app_operation_processing_queue,app_reconciliation_queue,manifest_hydration_queue,project_reconciliation_queue,applicationset}).

```yaml signals
family: argocd
scope: substrate
sink: promrw
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster-name>
  namespace: argocd
  # job varies per component — see notes
metrics:
  # app-controller (job=argocd-metrics, port 8082)
  - {root: argocd_app_info, type: gauge, unit: info, v: ok, note: "autosync_enabled,dest_namespace,dest_server,health_status(Healthy|Degraded|Missing|Unknown|Suspended|Progressing),name,project,repo,sync_status(Synced|OutOfSync)"}
  - {root: argocd_app_k8s_request_total, type: counter, unit: requests, v: ok, note: "server,verb ∈ {list,watch,get}"}
  - {root: argocd_app_orphaned_resources_count, type: gauge, unit: count, v: ok, note: "project,name labels"}
  - {root: argocd_app_reconcile, type: histogram, unit: seconds, v: ok, note: "dest_server only; le 0.25,0.5,1,2,4,8,16,+Inf"}
  - {root: argocd_app_sync_duration_seconds_total, type: counter, unit: seconds, v: ok}
  - {root: argocd_app_sync_total, type: counter, unit: count, v: ok, note: "dry_run,name,phase(Succeeded|Failed),project"}
  - {root: argocd_cluster_api_resource_objects, type: gauge, unit: count, v: ok, note: server label}
  - {root: argocd_cluster_api_resources, type: gauge, unit: count, v: ok, note: server label}
  - {root: argocd_cluster_cache_age_seconds, type: gauge, unit: seconds, v: ok, note: server label}
  - {root: argocd_cluster_connection_status, type: gauge, unit: bool, v: ok, note: "server,k8s_version labels"}
  - {root: argocd_cluster_events_total, type: counter, unit: count, v: ok, note: server label}
  - {root: argocd_cluster_info, type: gauge, unit: info, v: ok, note: "k8s_version=v1.35.5,name=in-cluster,server labels"}
  - {root: argocd_kubectl_exec_pending, type: gauge, unit: count, v: ok}
  - {root: argocd_kubectl_exec_total, type: counter, unit: count, v: ok, note: "command ∈ {apply,auth,create,replace},hostname labels"}
  - {root: argocd_kubectl_rate_limiter_duration_seconds, type: histogram, unit: seconds, v: ok, note: "le 0.005,0.1,0.5,2,8,30,+Inf"}
  - {root: argocd_kubectl_request_duration_seconds, type: histogram, unit: seconds, v: ok, note: "host,verb(Create|Delete|Get|List|Patch|Update) labels"}
  - {root: argocd_kubectl_request_retries_total, type: counter, unit: count, v: ok, note: host label}
  - {root: argocd_kubectl_request_size_bytes, type: histogram, unit: bytes, v: ok, note: "host,verb labels"}
  - {root: argocd_kubectl_requests_total, type: counter, unit: requests, v: ok, note: "code(200,201,404,429),host,method labels"}
  - {root: argocd_kubectl_response_size_bytes, type: histogram, unit: bytes, v: ok, note: "host,verb labels"}
  - {root: argocd_kubectl_transport_cache_entries, type: gauge, unit: count, v: ok}
  - {root: argocd_kubectl_transport_create_calls_total, type: counter, unit: count, v: ok, note: "result ∈ {hit,miss}"}
  # redis request (app-controller emitter — has hostname label; no _seconds suffix)
  - {root: argocd_redis_request_duration, type: histogram, unit: seconds, v: ok, note: "app-controller; has hostname label; le 0.01,0.05,0.1,0.25,0.5,1.0,2.0,+Inf"}
  # redis request (repo-server emitter — no hostname; has _seconds suffix)
  - {root: argocd_redis_request_duration_seconds, type: histogram, unit: seconds, v: ok, note: "repo-server; NO hostname; le 0.1,0.25,0.5,1.0,2.0,+Inf"}
  - {root: argocd_redis_request_total, type: counter, unit: requests, v: ok, note: "initiator(argocd-application-controller|argocd-repo-server|argocd-server),failed labels"}
  - {root: argocd_repo_pending_request_total, type: gauge, unit: count, v: ok}
  - {root: argocd_resource_events_processed_in_batch, type: counter, unit: count, v: ok}
  - {root: argocd_resource_events_processing, type: histogram, unit: seconds, v: ok}
  # server (job=argocd-server-metrics, port 8083)
  - {root: argocd_info, type: gauge, unit: info, v: ok, note: "version=v3.4.3"}
  # repo-server (job=argocd-repo-server-metrics, port 8084)
  - {root: argocd_git_request_total, type: counter, unit: requests, v: ok, note: "repo,request_type ∈ {fetch,ls-remote}"}
  - {root: argocd_git_request_duration_seconds, type: histogram, unit: seconds, v: ok, note: "le 0.1,0.25,0.5,1,2,4,10,20,+Inf"}
  # workqueue (all controllers — carries asserts_env label on this stack)
  - {root: workqueue_adds_total, type: counter, unit: count, v: ok, note: "controller/name ∈ {app_hydration_queue,app_operation_processing_queue,app_reconciliation_queue,manifest_hydration_queue,project_reconciliation_queue,applicationset}"}
  - {root: workqueue_depth, type: gauge, unit: count, v: ok}
  - {root: workqueue_longest_running_processor_seconds, type: gauge, unit: seconds, v: ok}
  - {root: workqueue_queue_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: workqueue_retries_total, type: counter, unit: count, v: ok}
  - {root: workqueue_unfinished_work_seconds, type: gauge, unit: seconds, v: ok}
  - {root: workqueue_work_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: redis_uptime_in_seconds, type: gauge, unit: seconds, v: ok, note: "redis_exporter v1.91.1 INFO Server uptime; no metric-specific labels; source https://github.com/oliver006/redis_exporter/blob/v1.91.1/exporter/exporter.go"}
not_emitted: ["controller_runtime_* (argocd does not emit it)", "argocd_notifications_* (not scraped on this stack)"]
note: "two redis histogram families (version artifact: _duration vs _duration_seconds); app-controller is StatefulSet (pod argocd-application-controller-0); redis_exporter sidecar container='metrics'"
```

---

## Envoy Gateway — TWO surfaces (control plane + data plane, ns `envoy-gateway-system`, port 19001, v1.8.1 — 2026-06-16) [slug: k8s-envoy-gateway]

### Native OTLP — full current contract capture

The 2026-09-05 full capture is the implementation contract for both native metrics sinks:
`e2e/lab/captures/envoy-gateway-otlp-a5b65705f1b85dee.json` is the normative per-family machine
record and `e2e/lab/captures/envoy-gateway-otlp-full-a5b65705f1b85dee.md` is its readable record.
It supersedes the contract completeness of the two 2026-09-04 records below without changing their
historical observations. Their PENDING statements for SK-110, SK-111, and SK-112 are resolved by
this capture.

The current control plane emitted 16 families: 2 Gauge, 9 Sum, and 5 Histogram. Its resource is
`service.name=unknown_service:envoy-gateway`, `telemetry.sdk.language=go`,
`telemetry.sdk.name=opentelemetry`, and `telemetry.sdk.version=1.45.0`, under schema URL
`https://opentelemetry.io/schemas/1.43.0`. The instrumentation scope name is `envoy-gateway` and
its version is empty. Every family has unit `1`; Sum and Histogram temporality is cumulative.

The current data plane emitted 206 families: 75 Gauge, 113 Sum, and 18 Histogram. Its resource is
`telemetry.sdk.language=cpp`, `telemetry.sdk.name=envoy`, and the captured Envoy build version; the
build identifier is deliberately elided in the retained contract. Resource schema URL, scope name,
scope version, and every metric unit are empty. Sum and Histogram temporality is cumulative.

The JSON attaches each observed datapoint attribute key and its observed value set to the exact
family. Deployment names, namespaces, addresses, certificate/resource names, worker/node/stream
IDs, and route or cluster names are retained as typed elision markers rather than copied values.
Protocol enums and low-cardinality values remain verbatim. A generator must not move an attribute
between families or replace an elision marker with an inferred identity.

Histogram bounds are exact and stable across the retained batches:

- `resource_apply_duration_seconds`, `resource_delete_duration_seconds`,
  `status_update_duration_seconds`, and `watchable_subscribe_duration_seconds`:
  `0.001,0.01,0.1,1,5,10`.
- `xds_stream_duration_seconds`: `0.1,10,50,100,1000,10000`.
- All 18 captured data-plane histograms:
  `0.5,1,5,10,25,50,100,250,500,1000,2500,5000,10000,30000,60000,300000,600000,1800000,3600000`.

The retained retry window contains 713.242 seconds of continuous debug-exporter batches from both
planes. Afterward both temporary sinks were absent on live API read-back and the disposable
receiver resources were absent. The raw evidence hash and the complete 23-family bounds table are
in the readable record.

Implementation status: the Envoy Gateway construct emits the complete 16-family control-plane and
206-family data-plane contracts from this JSON when their respective `otel_sink` gates are enabled.
No current family is withheld: every retained family has complete instrument, resource, scope,
unit, temporality, monotonicity, datapoint-attribute, and (where applicable) histogram-bound metadata.
The construct carries the exact resource attributes, scopes, and resource schema URL values onto
the wire, including the data plane's captured empty schema URL.

The following name inventories are copied from the normative current JSON above. They make
its complete name surface readable here; per-family attributes and envelopes remain in that
record and name resolution alone does not validate them.

Control plane:

```text
Sum (9), Unit 1:
resource_apply_total, resource_delete_total, status_update_total, topology_injector_webhook_events_total, watchable_event_total, watchable_publish_total, watchable_subscribe_total, xds_snapshot_create_total, xds_snapshot_update_total
Gauge (2), Unit 1:
wasm_cache_entries, watchable_depth
Histogram (5), Unit 1:
resource_apply_duration_seconds, resource_delete_duration_seconds, status_update_duration_seconds, watchable_subscribe_duration_seconds, xds_stream_duration_seconds
```

Data plane:

```text
Sum (113), Unit (empty):
cluster.client_ssl_socket_factory.ssl_context_update_by_sds, cluster.external.upstream_rq, cluster.external.upstream_rq_completed, cluster.external.upstream_rq_xx, cluster.http2.rx_reset, cluster.http2.tx_reset, cluster.internal.upstream_rq, cluster.internal.upstream_rq_completed, cluster.internal.upstream_rq_xx, cluster.lb_recalculate_zone_structures, cluster.membership_change, cluster.ssl.ciphers, cluster.ssl.curves, cluster.ssl.handshake, cluster.ssl.sigalgs, cluster.ssl.versions, cluster.total_match_count, cluster.update_attempt, cluster.update_failure, cluster.update_no_rebuild, cluster.update_success, cluster.upstream_cx_destroy, cluster.upstream_cx_destroy_remote, cluster.upstream_cx_destroy_remote_with_active_rq, cluster.upstream_cx_destroy_with_active_rq, cluster.upstream_cx_http1_total, cluster.upstream_cx_http2_total, cluster.upstream_cx_rx_bytes_total, cluster.upstream_cx_total, cluster.upstream_cx_tx_bytes_total, cluster.upstream_rq, cluster.upstream_rq_completed, cluster.upstream_rq_pending_failure_eject, cluster.upstream_rq_pending_total, cluster.upstream_rq_total, cluster.upstream_rq_tx_reset, cluster.upstream_rq_xx, cluster_manager.cds.config_reload, cluster_manager.cds.update_attempt, cluster_manager.cds.update_failure, cluster_manager.cds.update_success, cluster_manager.cluster_added, cluster_manager.cluster_updated, cluster_manager.cluster_updated_via_merge, cluster_manager.update_merge_cancelled, cluster_manager.update_out_of_merge_window, dns.cares.not_found, dns.cares.resolve_total, filesystem.flushed_by_timer, filesystem.write_buffered, filesystem.write_completed, http.downstream_cx_destroy, http.downstream_cx_destroy_local, http.downstream_cx_destroy_remote, http.downstream_cx_http1_total, http.downstream_cx_http2_total, http.downstream_cx_rx_bytes_total, http.downstream_cx_ssl_total, http.downstream_cx_total, http.downstream_cx_tx_bytes_total, http.downstream_rq_completed, http.downstream_rq_http1_total, http.downstream_rq_http2_total, http.downstream_rq_total, http.downstream_rq_xx, http.health_check.ok, http.health_check.request_total, http.rds.config_reload, http.rds.update_attempt, http.rds.update_failure, http.rds.update_success, http.rq_reset_after_downstream_response_started, http.rq_total, http.tracing.health_check, http.tracing.random_sampling, listener.admin.downstream_cx_total, listener.admin.http.downstream_rq_completed, listener.admin.http.downstream_rq_xx, listener.admin.main_thread.downstream_cx_total, listener.downstream_cx_destroy, listener.downstream_cx_total, listener.http.downstream_rq_completed, listener.http.downstream_rq_xx, listener.server_ssl_socket_factory.ssl_context_update_by_sds, listener.ssl.ciphers, listener.ssl.curves, listener.ssl.handshake, listener.ssl.no_certificate, listener.ssl.versions, listener.worker_downstream_cx_total, listener_manager.lds.update_attempt, listener_manager.lds.update_failure, listener_manager.lds.update_success, listener_manager.listener_added, listener_manager.listener_create_success, main_thread.watchdog_miss, runtime.load_success, runtime.override_dir_not_exists, sds.update_attempt, sds.update_failure, sds.update_success, server.dynamic_unknown_fields, server.main_thread.watchdog_miss, server.static_unknown_fields, server.wip_protos, server.worker_watchdog_miss, tls_inspector.alpn_found, tls_inspector.alpn_not_found, tls_inspector.sni_found, tls_inspector.tls_found, tracing.opentelemetry.spans_sent, tracing.opentelemetry.timer_flushed, workers.watchdog_miss
Gauge (75), Unit (empty):
cluster.circuit_breakers.cx_open, cluster.circuit_breakers.cx_pool_open, cluster.circuit_breakers.rq_open, cluster.circuit_breakers.rq_pending_open, cluster.http2.outbound_control_frames_active, cluster.http2.outbound_frames_active, cluster.http2.pending_send_bytes, cluster.http2.streams_active, cluster.max_host_weight, cluster.membership_degraded, cluster.membership_excluded, cluster.membership_healthy, cluster.membership_total, cluster.ssl.certificate.expiration_unix_time_seconds, cluster.update_time, cluster.upstream_cx_active, cluster.upstream_cx_rx_bytes_buffered, cluster.upstream_rq_active, cluster.upstream_rq_pending_active, cluster.version, cluster.warming_state, cluster_manager.active_clusters, cluster_manager.cds.config_reload_time_ms, cluster_manager.cds.update_time, cluster_manager.cds.version, cluster_manager.warming_clusters, control_plane.connected_state, dns.cares.pending_resolutions, filesystem.write_total_buffered, http.downstream_cx_active, http.downstream_cx_http1_active, http.downstream_cx_http2_active, http.downstream_cx_rx_bytes_buffered, http.downstream_cx_ssl_active, http.downstream_rq_active, http.rds.config_reload_time_ms, http.rds.update_time, http.rds.version, http2.outbound_control_frames_active, http2.outbound_frames_active, http2.pending_send_bytes, http2.streams_active, listener.admin.downstream_cx_active, listener.admin.downstream_pre_cx_active, listener.admin.main_thread.downstream_cx_active, listener.downstream_cx_active, listener.downstream_pre_cx_active, listener.ssl.certificate.expiration_unix_time_seconds, listener.worker_downstream_cx_active, listener_manager.lds.update_time, listener_manager.lds.version, listener_manager.total_listeners_active, listener_manager.total_listeners_warming, listener_manager.workers_started, runtime.num_keys, runtime.num_layers, sds.update_time, sds.version, server.compilation_settings.fips_mode, server.concurrency, server.days_until_first_cert_expiring, server.hot_restart_epoch, server.hot_restart_generation, server.live, server.memory_allocated, server.memory_heap_size, server.memory_physical_size, server.parent_connections, server.state, server.stats_recent_lookups, server.total_connections, server.uptime, server.version, thread_local_cluster_manager.main_thread.clusters_inflated, thread_local_cluster_manager.worker_clusters_inflated
Histogram (18), Unit (empty):
cluster.external.upstream_rq_time, cluster.internal.upstream_rq_time, cluster.update_duration, cluster.upstream_cx_connect_ms, cluster.upstream_cx_length_ms, cluster.upstream_rq_per_cx, cluster.upstream_rq_time, cluster_manager.cds.update_duration, http.downstream_cx_length_ms, http.downstream_rq_time, http.rds.update_duration, listener.admin.connections_accepted_per_socket_event, listener.connections_accepted_per_socket_event, listener.downstream_cx_length_ms, listener_manager.lds.update_duration, sds.update_duration, server.initialization_time_ms, tls_inspector.bytes_processed
```

### Native OTLP — EnvoyProxy data plane (historical 2026-09-04 observation)

`proxy_telemetry.otel_sink: true` models the `telemetry.metrics.sinks[].openTelemetry` sink on the
`EnvoyProxy` CR. It is an additive sink: `prometheus_disable: false` keeps the existing `envoy_*`
scrape families, while `prometheus_disable: true` removes only the data-plane scrape families.
The native sink capture contains Envoy's dotted stat tree, which is a separate name contract from
the scrape surface. The captured set contains no `envoy_*`, `xds_*`, `watchable_*`, or
`controller_runtime_*` name.

The live EKS capture on 2026-09-04 (record
`e2e/lab/captures/envoy-gateway-otlp-fc9ca6cd2ec0eba6.md`, SHA-256
`fc9ca6cd2ec0eba6df29e6e9add36b5019981a3d5453892d132c113721f83f91`) observed 162 names: 78 Sum, 69 Gauge, and 15 Histogram. Every
observed metric has an empty OTLP Unit and the InstrumentationScope has an empty name and version.
The resource attribute key set is exactly `telemetry.sdk.name`, `telemetry.sdk.language`, and
`telemetry.sdk.version`; no identity attributes were recorded. At that observation, Synthkit declared the switch but
withheld this native data-plane lane pending resource values, per-family attribute mapping,
and histogram bounds. The full current contract above supersedes that limitation.

The complete captured name and instrument inventory is below. The Unit column is `(empty)` for
all three groups.

```text
Sum (78), Unit (empty):
cluster.client_ssl_socket_factory.ssl_context_update_by_sds, cluster.external.upstream_rq, cluster.external.upstream_rq_completed, cluster.external.upstream_rq_xx, cluster.internal.upstream_rq, cluster.internal.upstream_rq_completed, cluster.internal.upstream_rq_xx, cluster.lb_recalculate_zone_structures, cluster.membership_change, cluster.ssl.ciphers, cluster.ssl.curves, cluster.ssl.handshake, cluster.ssl.sigalgs, cluster.ssl.versions, cluster.total_match_count, cluster.update_attempt, cluster.update_no_rebuild, cluster.update_success, cluster.upstream_cx_http1_total, cluster.upstream_cx_http2_total, cluster.upstream_cx_rx_bytes_total, cluster.upstream_cx_total, cluster.upstream_cx_tx_bytes_total, cluster.upstream_rq, cluster.upstream_rq_completed, cluster.upstream_rq_pending_total, cluster.upstream_rq_total, cluster.upstream_rq_xx, cluster_manager.cds.config_reload, cluster_manager.cds.update_attempt, cluster_manager.cds.update_success, cluster_manager.cluster_added, cluster_manager.cluster_updated, cluster_manager.update_out_of_merge_window, dns.cares.not_found, dns.cares.resolve_total, filesystem.flushed_by_timer, filesystem.write_buffered, filesystem.write_completed, http.downstream_cx_destroy, http.downstream_cx_destroy_remote, http.downstream_cx_http1_total, http.downstream_cx_rx_bytes_total, http.downstream_cx_total, http.downstream_cx_tx_bytes_total, http.downstream_rq_completed, http.downstream_rq_http1_total, http.downstream_rq_total, http.downstream_rq_xx, http.health_check.ok, http.health_check.request_total, http.rds.config_reload, http.rds.update_attempt, http.rds.update_success, http.rq_total, http.tracing.health_check, listener.admin.downstream_cx_total, listener.admin.http.downstream_rq_completed, listener.admin.http.downstream_rq_xx, listener.admin.main_thread.downstream_cx_total, listener.downstream_cx_destroy, listener.downstream_cx_total, listener.http.downstream_rq_completed, listener.http.downstream_rq_xx, listener.server_ssl_socket_factory.ssl_context_update_by_sds, listener.worker_downstream_cx_total, listener_manager.lds.update_attempt, listener_manager.lds.update_success, listener_manager.listener_added, listener_manager.listener_create_success, runtime.load_success, runtime.override_dir_not_exists, sds.update_attempt, sds.update_success, server.dynamic_unknown_fields, server.static_unknown_fields, server.wip_protos, tracing.opentelemetry.timer_flushed
Gauge (69), Unit (empty):
cluster.circuit_breakers.cx_open, cluster.circuit_breakers.cx_pool_open, cluster.circuit_breakers.rq_open, cluster.circuit_breakers.rq_pending_open, cluster.http2.outbound_control_frames_active, cluster.http2.outbound_frames_active, cluster.http2.pending_send_bytes, cluster.http2.streams_active, cluster.max_host_weight, cluster.membership_degraded, cluster.membership_excluded, cluster.membership_healthy, cluster.membership_total, cluster.ssl.certificate.expiration_unix_time_seconds, cluster.update_time, cluster.upstream_cx_active, cluster.upstream_cx_rx_bytes_buffered, cluster.upstream_rq_active, cluster.upstream_rq_pending_active, cluster.version, cluster.warming_state, cluster_manager.active_clusters, cluster_manager.cds.config_reload_time_ms, cluster_manager.cds.update_time, cluster_manager.cds.version, cluster_manager.warming_clusters, control_plane.connected_state, dns.cares.pending_resolutions, filesystem.write_total_buffered, http.downstream_cx_active, http.downstream_cx_http1_active, http.downstream_cx_rx_bytes_buffered, http.downstream_rq_active, http.rds.config_reload_time_ms, http.rds.update_time, http.rds.version, listener.admin.downstream_cx_active, listener.admin.downstream_pre_cx_active, listener.admin.main_thread.downstream_cx_active, listener.downstream_cx_active, listener.downstream_pre_cx_active, listener.ssl.certificate.expiration_unix_time_seconds, listener.worker_downstream_cx_active, listener_manager.lds.update_time, listener_manager.lds.version, listener_manager.total_listeners_active, listener_manager.total_listeners_warming, listener_manager.workers_started, runtime.num_keys, runtime.num_layers, sds.update_time, sds.version, server.compilation_settings.fips_mode, server.concurrency, server.days_until_first_cert_expiring, server.hot_restart_epoch, server.hot_restart_generation, server.live, server.memory_allocated, server.memory_heap_size, server.memory_physical_size, server.parent_connections, server.state, server.stats_recent_lookups, server.total_connections, server.uptime, server.version, thread_local_cluster_manager.main_thread.clusters_inflated, thread_local_cluster_manager.worker_clusters_inflated
Histogram (15), Unit (empty):
cluster.external.upstream_rq_time, cluster.internal.upstream_rq_time, cluster.update_duration, cluster.upstream_cx_connect_ms, cluster.upstream_rq_time, cluster_manager.cds.update_duration, http.downstream_cx_length_ms, http.downstream_rq_time, http.rds.update_duration, listener.admin.connections_accepted_per_socket_event, listener.connections_accepted_per_socket_event, listener.downstream_cx_length_ms, listener_manager.lds.update_duration, sds.update_duration, server.initialization_time_ms
```

Captured datapoint attribute keys are `envoy.cluster_name`, `envoy.http_conn_manager_prefix`,
`envoy.listener_address`, `envoy.xds_resource_name`, `envoy.response_code_class`,
`envoy.response_code`, `envoy.rds_route_config`, `envoy.worker_id`, `envoy.tls_certificate`,
`socket_match_name`, and `priority`. The capture retained the key inventory but not the
per-family join table. **PENDING:** capture the per-family attribute mapping before treating an
emitter mapping as a vendor contract. **PENDING:** the capture retained no histogram bounds, so
the native Histogram datapoints remain withheld; an empty descriptor is not counted as emission
parity. The resource key set is proven, but the captured record did not retain the resource
attribute values; those values remain **PENDING SK-110** as well.

### Native OTLP — EnvoyGateway control plane (historical 2026-09-04 observation)

`gateway_telemetry.otel_sink: true` models the `telemetry.metrics.sinks[].openTelemetry` sink on
the `EnvoyGateway` controller. It is also additive: `prometheus_disable: false` keeps the control
plane scrape families, while `prometheus_disable: true` removes only those control-plane scrape
families. The control-plane capture carries none of the scrape-only `controller_runtime_*`, `workqueue_*`,
`rest_client_*`, or `certwatcher_*` families.

The live EKS capture on 2026-09-04 (record
`e2e/lab/captures/beyla-envoygateway-otlp-588571dc6a53c4e4.md`, SHA-256
`588571dc6a53c4e4717de43171399a99646cfed98641fcad0ce8b6f60b69ff35`) observed 12 underscore names,
identical to the controller's Prometheus spelling: 7 Sum, 1 Gauge, and 4 Histogram. Every observed metric has Unit `1`. At that observation, Synthkit
declared the switch but withheld this native control-plane lane pending resource, scope,
per-family attribute, and histogram-bound details. The full current contract above supersedes
that limitation.

```text
Sum (7), Unit 1:
resource_apply_total, resource_delete_total, status_update_total, watchable_event_total, watchable_publish_total, watchable_subscribe_total, xds_snapshot_create_total
Gauge (1), Unit 1:
watchable_depth
Histogram (4), Unit 1:
resource_apply_duration_seconds, resource_delete_duration_seconds, status_update_duration_seconds, watchable_subscribe_duration_seconds
```

**PENDING SK-112:** the control-plane capture retained names, instruments, and units but did not retain
the resource attribute map, InstrumentationScope name/version, or per-family datapoint attribute
mapping. Synthkit emits no control-plane resource, scope, or datapoint until those details are
captured. **PENDING:** the capture also retained no histogram bounds for these four descriptors;
empty Histogram descriptors are not counted as emission parity.

The EnvoyProxy `openTelemetry` sink accepts `host` and `port`; it does not accept `protocol` in
Envoy Gateway v1alpha1. An unknown field is a strict-decoding error even when ArgoCD reports the
application as Synced. Validate that CR shape with `kubectl apply --dry-run=server`.

*Provenance: live reference EKS cluster capture 2026-06-16 (svc-group-b.md §3.A). Two scrape jobs, both on :19001.*

> ⚠ **CRITICAL: NO `envoy_gateway_*` prefix on the control plane.** The query `{__name__=~"envoy_gateway_.+"}` is EMPTY in Mimir. The control plane emits `xds_*`, `watchable_*`, `resource_*`, `status_update_*`, `topology_*`, `wasm_*` (plus `controller_runtime_*` / `rest_client_*` / `workqueue_*` / `certwatcher_*`). The `envoy_gateway_*` family is a vendor doc artifact — it does NOT appear in the real scrape.

> ⚠ **Data-plane histograms are MILLISECONDS.** `envoy_http_downstream_rq_time` and `envoy_cluster_upstream_rq_time` le values are in ms (0.5,1,5,10,25,50,100,250,500,1000,2500,5000,10000,30000,60000,300000,600000,1.8e6,3.6e6,+Inf), NOT seconds. Controller-runtime histograms are in seconds.

> ⚠ **Data-plane proxy pods have TWO containers** (`envoy` + `shutdown-manager`) — BOTH scraped on :19001. Some metrics appear twice per pod (once per container) including `envoy_control_plane_connected_state`, `envoy_server_uptime`, `envoy_tracing_opentelemetry_spans_sent`.

> ⚠ **Proxy deployment naming:** `envoy-<gw-ns>-<gw-name>-<hash>` (e.g. `envoy-envoy-gateway-system-tailscale-899d26d2`). The specific hash is deployment-specific — synthkit models this as the `envoy-default-eg-proxy` workload (representative form).

> ⚠ **Data-plane extra node-topology labels:** `architecture,availability_zone,instance_type,nodepool,os,region` — stamped from the node the proxy pod runs on.

**Surface 1 — Control Plane (`job="gateway-helm"`, pod `envoy-gateway-*`, container `envoy-gateway`, 1 pod):**
`xds_snapshot_create_total` (C; `status=success`), `xds_snapshot_update_total` (C), `xds_stream_duration_seconds` (H), `watchable_{depth,event_total,publish_total,subscribe_total}` (G/C; `runner ∈ {gateway-api,infrastructure,xds}`, `event_type=update`), `resource_{apply,delete}_total` (C; `kind ∈ {ConfigMap,Deployment,PDB,Service,ServiceAccount}`, `name,status`), `resource_apply_duration_seconds` (H), `status_update_total` (C), `topology_injector_webhook_events_total` (C), `wasm_cache_entries` (G), `controller_runtime_reconcile_total` (C; `controller=gatewayapi-<hash>,result`), `controller_runtime_reconcile_time_seconds` (H), `controller_runtime_{active_workers,max_concurrent_reconciles}` (G), `controller_runtime_webhook_{requests_total,requests_in_flight}` (C/G), `rest_client_requests_total` (C; `code,host=172.20.0.1:443,method`), `workqueue_{adds_total,depth,longest_running_processor_seconds,retries_total,unfinished_work_seconds}` (C/G), `certwatcher_read_certificate_total` (C), `leader_election_master_status` (G; `name=envoy-gateway-leader`).

**Surface 2 — Data Plane (`job="envoy"`, pods `envoy-*-proxy-*`, container `envoy`, 2 pods per Gateway):**
`envoy_cluster_upstream_rq_total` (C; `envoy_cluster_name ∈ {httproute/<ns>/<name>/rule/<N>,prometheus_stats,tracing,xds_cluster,<ns>/<svc>}`), `envoy_cluster_upstream_rq_time` (H; ms), `envoy_cluster_upstream_{cx_active,cx_total,rq_pending_active,membership_total}` (G/C), `envoy_http_downstream_rq_xx` (C; `envoy_http_conn_manager_prefix,envoy_response_code_class ∈ {"1","2","3","4","5"}`), `envoy_http_downstream_rq_time` (H; ms), `envoy_listener_downstream_cx_active` (G; `envoy_listener_address ∈ {0.0.0.0_10443,0.0.0.0_19001,0.0.0.0_19003}`), `envoy_control_plane_connected_state` (G=1), `envoy_server_{uptime,live,concurrency,days_until_first_cert_expiring,memory_allocated,memory_heap_size}` (G), `envoy_tracing_opentelemetry_spans_sent` (C).

```yaml signals
family: envoy_gateway
scope: substrate
sink: promrw
labels:
  cluster: <cluster>
  k8s_cluster_name: <cluster-name>
  namespace: envoy-gateway-system
  instance: <podIP>:19001    # both surfaces scrape port 19001
metrics:
  # --- Control plane (job=gateway-helm, container=envoy-gateway) ---
  - {root: xds_snapshot_create_total, type: counter, unit: count, v: ok, note: "status=success"}
  - {root: xds_snapshot_update_total, type: counter, unit: count, v: ok}
  - {root: xds_stream_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: watchable_depth, type: gauge, unit: count, v: ok, note: "runner ∈ {gateway-api,infrastructure,xds}"}
  - {root: watchable_event_total, type: counter, unit: count, v: ok, note: "event_type=update,runner"}
  - {root: watchable_publish_total, type: counter, unit: count, v: ok}
  - {root: watchable_subscribe_total, type: counter, unit: count, v: ok}
  - {root: resource_apply_total, type: counter, unit: count, v: ok, note: "kind ∈ {ConfigMap,Deployment,PDB,Service,ServiceAccount},name,status"}
  - {root: resource_apply_duration_seconds, type: histogram, unit: seconds, v: ok}
  - {root: resource_delete_total, type: counter, unit: count, v: ok, note: "kind,name labels"}
  - {root: status_update_total, type: counter, unit: count, v: ok}
  - {root: topology_injector_webhook_events_total, type: counter, unit: count, v: ok}
  - {root: wasm_cache_entries, type: gauge, unit: count, v: ok}
  - {root: controller_runtime_reconcile_total, type: counter, unit: count, v: ok, note: "controller=gatewayapi-<hash>,result ∈ {error,requeue,requeue_after,success}"}
  - {root: controller_runtime_reconcile_time_seconds, type: histogram, unit: seconds, v: ok}
  - {root: controller_runtime_active_workers, type: gauge, unit: count, v: ok}
  - {root: controller_runtime_max_concurrent_reconciles, type: gauge, unit: count, v: ok}
  - {root: controller_runtime_webhook_requests_total, type: counter, unit: requests, v: ok}
  - {root: controller_runtime_webhook_requests_in_flight, type: gauge, unit: count, v: ok}
  - {root: rest_client_requests_total, type: counter, unit: requests, v: ok, note: "code,host=172.20.0.1:443,method ∈ {GET,POST,PUT,PATCH}"}
  - {root: workqueue_adds_total, type: counter, unit: count, v: ok}
  - {root: workqueue_depth, type: gauge, unit: count, v: ok}
  - {root: workqueue_longest_running_processor_seconds, type: gauge, unit: seconds, v: ok}
  - {root: workqueue_retries_total, type: counter, unit: count, v: ok}
  - {root: workqueue_unfinished_work_seconds, type: gauge, unit: seconds, v: ok}
  - {root: certwatcher_read_certificate_total, type: counter, unit: count, v: ok}
  - {root: leader_election_master_status, type: gauge, unit: bool, v: ok, note: "name=envoy-gateway-leader"}
  # --- Data plane (job=envoy, container=envoy, 2 pods per Gateway) ---
  - {root: envoy_cluster_upstream_rq_total, type: counter, unit: requests, v: ok, note: "envoy_cluster_name ∈ {httproute/<ns>/<name>/rule/<N>,prometheus_stats,tracing,xds_cluster,<ns>/<svc>}"}
  - {root: envoy_cluster_upstream_rq_time, type: histogram, unit: milliseconds, v: ok, note: "MILLISECONDS le 0.5,1,5,10,25,50,100,250,500,1000,2500,5000,10000,30000,60000,300000,600000,1.8e6,3.6e6,+Inf"}
  - {root: envoy_cluster_upstream_cx_active, type: gauge, unit: count, v: ok}
  - {root: envoy_cluster_upstream_cx_total, type: counter, unit: count, v: ok}
  - {root: envoy_cluster_upstream_rq_pending_active, type: gauge, unit: count, v: ok}
  - {root: envoy_cluster_membership_total, type: gauge, unit: count, v: ok}
  - {root: envoy_http_downstream_rq_xx, type: counter, unit: requests, v: ok, note: "envoy_http_conn_manager_prefix,envoy_response_code_class ∈ {\"1\",\"2\",\"3\",\"4\",\"5\"} — STRING values"}
  - {root: envoy_http_downstream_rq_time, type: histogram, unit: milliseconds, v: ok, note: "MILLISECONDS — same bucket set as upstream_rq_time"}
  - {root: envoy_listener_downstream_cx_active, type: gauge, unit: count, v: ok, note: "envoy_listener_address ∈ {0.0.0.0_10443,0.0.0.0_19001,0.0.0.0_19003}"}
  - {root: envoy_control_plane_connected_state, type: gauge, unit: bool, v: ok, note: "=1; emitted by BOTH containers (envoy + shutdown-manager)"}
  - {root: envoy_server_uptime, type: gauge, unit: seconds, v: ok}
  - {root: envoy_server_live, type: gauge, unit: bool, v: ok, note: "=1"}
  - {root: envoy_server_concurrency, type: gauge, unit: count, v: ok}
  - {root: envoy_server_days_until_first_cert_expiring, type: gauge, unit: days, v: ok}
  - {root: envoy_server_memory_allocated, type: gauge, unit: bytes, v: ok}
  - {root: envoy_server_memory_heap_size, type: gauge, unit: bytes, v: ok}
  - {root: envoy_tracing_opentelemetry_spans_sent, type: counter, unit: count, v: ok, note: "emitted by BOTH containers"}
not_emitted: ["envoy_gateway_* (prefix is EMPTY in Mimir — NO such control-plane family; vendor-doc artifact)"]
note: "data-plane: job=envoy; extra topology labels: architecture,availability_zone,instance_type,nodepool,os,region; _time histograms in MILLISECONDS; TWO containers per data-plane pod (envoy+shutdown-manager)"
```

---

## Cert-manager — updated per-pod correlation [slug: k8s-cert-manager]

(Already documented above — see the existing section. Additional per-pod correlation details added 2026-06-16.)

> ✅ **Per-pod correlation labels now emitted (2026-06-16, svc-cert-manager.md):** All cert-manager metric families carry `pod`, `namespace`, `container`, and `instance` (podIP:port). This is the standard per-pod stamp from `k8saddon.StampPods/StampPodsContainer`; `node` is not an addon scrape label. Container names per scrape job: controller=`cert-manager-controller`, cainjector=`cert-manager-cainjector`, webhook=`cert-manager-webhook`. `kube_pod_container_info.container` matches these values exactly.
>
> **Capture correction (k3d_lab 2026-08-27):** `source="kubernetes"` is a collector-side label on the `integrations/kubernetes/kube-dns` job (all 23 captured CoreDNS families), not an addon-wide default. `k8saddon.StampSourceForJob` applies this job rule while preserving the no-`node` addon shape.

---

## Cluster Autoscaler — UNVERIFIED on EKS-Karpenter stacks [slug: k8s-cluster-autoscaler]

(Already documented above. See cantfind.md SK-72 — the `job` label is Ⓐ assumed; the entire `cluster_autoscaler_*` family has NEVER been live-captured on the reference cluster because EKS+Karpenter does not run cluster-autoscaler.)

### Direct CoreDNS scrape envelope correction, 2026-09-08

The preserved RKE2 direct capture observes the per-pod CoreDNS job with `app`, `workload`,
`pod`, `namespace`, `container` and `instance`, and no `service` key on its 23 comparable
families. The default synthetic envelope follows that direct scrape. Older service-discovery
observations remain in the corpus; their additional `service` key remains coverage evidence.
Raw capture SHA-256: `bb88dfc3ab8c1f8a11f2baa80619df5e37a3dba17dc61f68c659b829bdbcd317`.

## NVIDIA GPU Operator [slug: k8s-gpu-operator]

`cluster.addons: [gpu_operator]` selects the cluster's bound HGX H100 nodes.
The [v26.7.3 controller registry](https://github.com/NVIDIA/gpu-operator/blob/v26.7.3/controllers/operator_metrics.go)
defines two unlabelled gauges in this subset. Synthkit adds the two substrate cluster labels.
`gpu_operator_gpu_nodes_total` counts GPU nodes, including nodes whose driver is down.
`gpu_operator_reconciliation_status` is 1 for success and 0 while a driver is unavailable.
The example assumes the controller has reconciled at each observation.

```yaml signals
family: gpu_operator
scope: substrate
sink: promrw
labels:
  cluster: <cluster-name>
  k8s_cluster_name: <cluster-name>
metrics:
  - {root: gpu_operator_gpu_nodes_total, type: gauge, unit: count, v: ok}
  - {root: gpu_operator_reconciliation_status, type: gauge, unit: bool, v: ok}
```

The fixture models one primary container per selected node in the `gpu-operator` namespace.
Each v26.7.3 manifest supplies the DaemonSet, container name and GPU deployment selector.

| DaemonSet | Primary container |
|---|---|
| [nvidia-driver-daemonset](https://github.com/NVIDIA/gpu-operator/blob/v26.7.3/assets/state-driver/0500_daemonset.yaml) | `nvidia-driver-ctr` |
| [nvidia-device-plugin-daemonset](https://github.com/NVIDIA/gpu-operator/blob/v26.7.3/assets/state-device-plugin/0500_daemonset.yaml) | `nvidia-device-plugin` |
| [nvidia-dcgm-exporter](https://github.com/NVIDIA/gpu-operator/blob/v26.7.3/assets/state-dcgm-exporter/0800_daemonset.yaml) | `nvidia-dcgm-exporter` |
| [gpu-feature-discovery](https://github.com/NVIDIA/gpu-operator/blob/v26.7.3/assets/gpu-feature-discovery/0500_daemonset.yaml) | `gpu-feature-discovery` |

The [KSM projection](k8s.md#gpu-extended-resources) assumes these selectors match every
bound GPU node and no CPU-only nodes. It emits no operand logs or vendor scrape metadata.
DCGM collection remains a separate integration. Network Operator and MIG are outside this profile.

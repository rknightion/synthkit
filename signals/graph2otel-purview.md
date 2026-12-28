# Graph2otel Purview [slug: graph2otel-purview]

Enable `purview.enabled` to model a small records programme in the shared tenant.
Five Graph collectors poll immediately and then hourly. They repeat their inventory logs
on each poll. Metrics exports between polls observe the last gauge values, including
the age at the last poll. Only scheduled polls contribute [collector health](graph2otel-selfobs-collectors.md).

## Source and signal inventory

Paths below are relative to
[graph2otel at 752c2ae, internal/collectors/purview](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/purview).
Each package's `testdata/signals.json` records its instrument and event keys.
All metrics are gauges. The exporter adds `tenant_id` to points and logs and
`ingest_transport=graph` to logs in the `purview` event domain. Collection time is
the observation timestamp. Dates on entities remain attributes.

| Collector | Source |
| --- | --- |
| `purview.dlp_policies` | `dlppolicies/dlppolicies.go` and `dlppolicies/testdata/policyFiles.json` |
| `purview.ediscovery_cases` | `ediscoverycases/ediscoverycases.go` |
| `purview.ediscovery_case_health` | `ediscoveryhealth/ediscoveryhealth.go` and `ediscoveryhealth/ediscoveryhealth_test.go` |
| `purview.retention_labels` | `retentionlabels/retentionlabels.go` |
| `purview.sensitivity_labels` | `sensitivitylabels/sensitivitylabels.go` |

| Gauge | Unit | Grouping or value | Source package |
| --- | --- | --- | --- |
| `purview.dlp.policies` | `{policy}` | `enforcement_mode` | `dlppolicies` |
| `purview.dlp.rules` | `{rule}` | `workload`, `action` | `dlppolicies` |
| `purview.dlp.policy_bindings` | `{binding}` | `workload`, `binding_type` | `dlppolicies` |
| `purview.dlp.policy.last_changed_age` | `s` | Seconds since the latest known policy change | `dlppolicies` |
| `purview.ediscovery.cases` | `{case}` | `status` | `ediscoverycases` |
| `purview.ediscovery.case_health.cases_total` | `{case}` | Full case count | `ediscoveryhealth` |
| `purview.ediscovery.case_health.cases_covered` | `{case}` | Cases polled for detail, up to 50 | `ediscoveryhealth` |
| `purview.ediscovery.legal_holds` | `{hold}` | `enabled`, `has_errors` | `ediscoveryhealth` |
| `purview.ediscovery.hold_sources` | `{source}` | `source_type`, `hold_status` | `ediscoveryhealth` |
| `purview.ediscovery.case_operations` | `{operation}` | `action`, `status` | `ediscoveryhealth` |
| `purview.ediscovery.custodians` | `{custodian}` | Observed custodians | `ediscoveryhealth` |
| `purview.ediscovery.noncustodial_data_sources` | `{source}` | Observed noncustodial sources | `ediscoveryhealth` |
| `purview.retention.labels.count` | `{label}` | `action_after_retention`, `behavior_during_retention`, `retention_trigger` | `retentionlabels` |
| `purview.retention.event_types.count` | `{event_type}` | Event type definitions | `retentionlabels` |
| `purview.labels.count` | `{label}` | `applicable_to`, once per distinct target | `sensitivitylabels` |

| Log event | Entity and joins | Source package |
| --- | --- | --- |
| `purview.dlp_policy` | Policy with `policy_id` and bound workloads. Modes other than `Enforce` produce a warning. | `dlppolicies` |
| `purview.dlp_rule` | One rule per `rule_id`, joined by `policy_id`. Disabled rules produce a warning. | `dlppolicies` |
| `purview.ediscovery_case` | Case with `id`, status and known dates | `ediscoverycases` |
| `purview.ediscovery_legal_hold` | Hold with `id`, `case_id` and error count | `ediscoveryhealth` |
| `purview.ediscovery_hold_source` | Source with `case_id`, `hold_id` and either the tenant user's `user_principal_name` or a personal `site_web_url` | `ediscoveryhealth` |
| `purview.ediscovery_case_operation` | Action and status for `case_id`, with progress when known | `ediscoveryhealth` |
| `purview.retention_label` | Retention schedule definition | `retentionlabels` |
| `purview.retention_event_type` | Event type definition | `retentionlabels` |
| `purview.sensitivity_label` | Label definition with its original target list | `sensitivitylabels` |

The fictional policy has one rule with two actions across two workloads. This yields
four rule gauge points and one rule log. The active case holds a mailbox and personal
site. The closed case contributes to the census. Both report zero custodians and
noncustodial sources, consistent with the pinned case examples. When no case was
polled, those two measurements are absent. An empty inventory still reports the two
case coverage gauges and the observed retention event type count as zero.

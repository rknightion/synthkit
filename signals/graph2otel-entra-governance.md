# Graph2otel Entra governance [slug: graph2otel-entra-governance]

Set `integrations.graph2otel.entra_governance.enabled` to `true` to emit
native OTLP governance snapshots. Each collector takes a snapshot on the
first tick and refreshes it at the interval below.
A late tick takes one current snapshot. Each tick reports the collectors'
[expected intervals](graph2otel-selfobs-collectors.md) over the Graph transport.

On each advancing metrics tick, the reader exports the latest gauge values
with the current timestamp. Each collector replaces its own snapshot on poll,
dropping series that have disappeared. Only a source poll emits log records.
See the [pinned gauge reader](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/emitter.go).

## Reading a snapshot

The tenant's reporting service is a standing Security Reader. Its
`entra.role_member` record joins the shared application inventory by
`principal_id` (service principal object) and `principal_app_id` (logical app).
Only standing members contribute to `entra.roles.members.total`. The same
event name carries active and eligible Privileged Identity Management (PIM)
assignments, distinguished by `assignment_type`. Access review decisions
cover users only.

Service activity covers the latest complete 30-minute bucket. The directory
retains seven daily recovery snapshots. Until the quarter's recovery preview
finishes, the job total is zero and the job log and status breakdown are absent.

## Signal reference

The source links point to graph2otel at
`752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`. Each package's
`testdata/signals.json` gives sample attribute keys. The mapper supplies
optional fields when available.

All metrics are gauges, including names ending in `.total`. Each point and
record also carries `tenant_id`. Logs use `ingest_transport=graph` and the
resource attribute `graph2otel.event_domain=entra`. The observation time is
the poll time. Historical dates stay in the attributes.

| Signal | Gauge unit or log | Gauge dimensions or log severity | Collector and source | Poll |
| --- | --- | --- | --- | --- |
| `entra.pim.assignments.total` | `{assignment}` | `assignment_type`, `role_name` | [`entra.roles`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/roles/roles.go) | 10 min |
| `entra.pim.permanent_assignments.total` | `{assignment}` | `role_name` | [`entra.roles`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/roles/roles.go) | 10 min |
| `entra.roles.members.total` | `{member}` | `role_name` | [`entra.roles`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/roles/roles.go) | 10 min |
| `entra.role_member` | Log | INFO | [`entra.roles`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/roles/roles.go) | 10 min |
| `entra.recommendations.impacted_resources.total` | `{resource}` | `recommendation` | [`entra.recommendations`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/recommendations/recommendations.go) | 30 min |
| `entra.recommendations.total` | `{recommendation}` | `priority`, `status` | [`entra.recommendations`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/recommendations/recommendations.go) | 30 min |
| `entra.recommendation` | Log | INFO | [`entra.recommendations`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/recommendations/recommendations.go) | 30 min |
| `entra.service_activity.network_access_apps` | `{app}` | `activity`, `aggregation_interval_minutes` | [`entra.service_activity`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/serviceactivity/serviceactivity.go) | 30 min |
| `entra.service_activity.network_access_branches` | `{branch}` | `activity`, `aggregation_interval_minutes` | [`entra.service_activity`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/serviceactivity/serviceactivity.go) | 30 min |
| `entra.service_activity.network_access_users` | `{user}` | `activity`, `aggregation_interval_minutes` | [`entra.service_activity`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/serviceactivity/serviceactivity.go) | 30 min |
| `entra.service_activity.signins` | `{signin}` | `activity`, `aggregation_interval_minutes` | [`entra.service_activity`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/serviceactivity/serviceactivity.go) | 30 min |
| `entra.access_reviews.decisions` | `{decision}` | `applied_result`, `decision` | [`entra.access_reviews`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/accessreviews/accessreviews.go) | 60 min |
| `entra.access_reviews.instances` | `{instance}` | `status` | [`entra.access_reviews`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/accessreviews/accessreviews.go) | 60 min |
| `entra.access_reviews.total` | `{review}` | `status` | [`entra.access_reviews`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/accessreviews/accessreviews.go) | 60 min |
| `entra.access_review` | Log | INFO | [`entra.access_reviews`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/accessreviews/accessreviews.go) | 60 min |
| `entra.access_review_decision` | Log | INFO | [`entra.access_reviews`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/accessreviews/accessreviews.go) | 60 min |
| `entra.access_review_instance` | Log | INFO | [`entra.access_reviews`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/accessreviews/accessreviews.go) | 60 min |
| `entra.directory_recovery.jobs` | `{job}` | None | [`entra.directory_recovery`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/directoryrecovery/directoryrecovery.go) | 60 min |
| `entra.directory_recovery.jobs_by_status` | `{job}` | `status` | [`entra.directory_recovery`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/directoryrecovery/directoryrecovery.go) | 60 min |
| `entra.directory_recovery.newest_snapshot_age` | `s` | None | [`entra.directory_recovery`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/directoryrecovery/directoryrecovery.go) | 60 min |
| `entra.directory_recovery.snapshots` | `{snapshot}` | None | [`entra.directory_recovery`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/directoryrecovery/directoryrecovery.go) | 60 min |
| `entra.directory_recovery_job` | Log | INFO | [`entra.directory_recovery`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/directoryrecovery/directoryrecovery.go) | 60 min |
| `entra.directory_recovery_snapshot` | Log | INFO | [`entra.directory_recovery`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/directoryrecovery/directoryrecovery.go) | 60 min |
| `entra.role_definitions.definitions` | `{definition}` | `is_built_in`, `is_enabled` | [`entra.role_definitions`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/roledefinitions/roledefinitions.go) | 60 min |
| `entra.role_definition` | Log | INFO | [`entra.role_definitions`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/roledefinitions/roledefinitions.go) | 60 min |
| `entra.secure_score.by_category` | `{score}` | `category` | [`entra.secure_score`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/securescore/securescore.go) | 60 min |
| `entra.secure_score.control_profiles.by_category` | `{control}` | `category` | [`entra.secure_score`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/securescore/securescore.go) | 60 min |
| `entra.secure_score.control_profiles.by_status` | `{control}` | `status` | [`entra.secure_score`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/securescore/securescore.go) | 60 min |
| `entra.secure_score.current` | `{score}` | None | [`entra.secure_score`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/securescore/securescore.go) | 60 min |
| `entra.secure_score.max` | `{score}` | None | [`entra.secure_score`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/securescore/securescore.go) | 60 min |
| `entra.secure_score.max_by_category` | `{score}` | `category` | [`entra.secure_score`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/securescore/securescore.go) | 60 min |
| `entra.secure_score.peer_average` | `{score}` | `basis` | [`entra.secure_score`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/securescore/securescore.go) | 60 min |
| `entra.secure_score.percentage` | `%` | None | [`entra.secure_score`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/securescore/securescore.go) | 60 min |
| `entra.secure_score_control` | Log | INFO or WARN | [`entra.secure_score`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/securescore/securescore.go) | 60 min |
| `entra.secure_score_control_profile` | Log | INFO | [`entra.secure_score`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/securescore/securescore.go) | 60 min |
| `entra.pim.alert.configurations` | `{configuration}` | `alert_type`, `is_enabled` | [`entra.pim_alerts`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/pimalerts/pimalerts.go) | 360 min |
| `entra.pim.alert.count` | `{alert}` | `alert_type`, `is_active`, `severity` | [`entra.pim_alerts`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/pimalerts/pimalerts.go) | 360 min |
| `entra.pim.alert.incidents` | `{incident}` | `alert_type`, `severity` | [`entra.pim_alerts`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/pimalerts/pimalerts.go) | 360 min |
| `entra.pim_alert` | Log | INFO or WARN | [`entra.pim_alerts`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/pimalerts/pimalerts.go) | 360 min |
| `entra.pim.role_policy.requirement` | `{policy}` | `caller`, `enabled`, `requirement` | [`entra.pim_role_policies`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/pimrolepolicies/pimrolepolicies.go) | 360 min |
| `entra.pim_role_policy` | Log | INFO | [`entra.pim_role_policies`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/pimrolepolicies/pimrolepolicies.go) | 360 min |

## Catalogue field still pending

The tenant emits `entra.access_review_instance` for the current and previous
quarterly reviews. Each review covers a small group of role members. In
[accessreviews.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/accessreviews/accessreviews.go),
`instanceTwin` sets `arrays_truncated` only when the collector trims a definition's
list of instances to 50 or an instance's list of decisions to 5,000. Both lists
fit within those limits, so the field is absent and the catalogue entry remains
pending.

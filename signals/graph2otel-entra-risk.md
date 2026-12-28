# Graph2otel Entra risk [slug: graph2otel-entra-risk]

Enable `integrations.graph2otel.entra_risk.enabled` to model passive Identity Protection
observations in a fictional tenant. The runner builds one application inventory for the
enabled Entra consumers. Risk works independently of directory and application exports.
It makes no Graph requests. Native OTLP uses the
[shared exporter envelope](graph2otel-selfobs-exporter.md).
`entra` is the log resource domain, and `tenant_id` and `ingest_transport` are record metadata.
The family does not attach user, workload, agent or event identities to metric points or stream labels.

## Pinned inventory

Names below are native names before receiver translation. Provenance is graph2otel at
[`752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra).

| Signal | Shape | Pinned source path | Graph poll interval |
| --- | --- | --- | --- |
| `entra.risky_users.total` | Gauge, `{user}`, `risk_level` and `risk_state` | `internal/collectors/entra/risk/risk.go` | 15 minutes |
| `entra.risky_user` | Snapshot log twin | `internal/collectors/entra/risk/risk.go` | 15 minutes |
| `entra.risk_detection` | Source-timed detection log | `internal/collectors/entra/riskdetections/riskdetections.go` | 30 minutes |
| `entra.security_alert` | Creation-timed alert log | `internal/collectors/entra/securityalerts/securityalerts.go` | 10 minutes |
| `entra.security_incident` | Last-update-timed incident log | `internal/collectors/entra/securityincidents/securityincidents.go` | 12 minutes |
| `entra.risky_service_principals.total` | Gauge, `{service_principal}`, `risk_level` and `risk_state` | `internal/collectors/entra/risk/risk.go` | 15 minutes |
| `entra.risky_service_principal` | Snapshot log twin | `internal/collectors/entra/risk/risk.go` | 15 minutes |
| `entra.service_principal_risk_detection` | Source-timed detection log | `internal/collectors/entra/spriskdetections/spriskdetections.go` | 30 minutes |
| `entra.risky_agents.total` | Gauge, `{agent}`, `risk_level` and `risk_state` | `internal/collectors/entra/riskyagents/riskyagents.go` | 15 minutes |
| `entra.risky_agent` | Snapshot log twin | `internal/collectors/entra/riskyagents/riskyagents.go` | 15 minutes |
| `entra.agent_risk_detection` | Source-timed detection log | `internal/collectors/entra/agentriskdetections/agentriskdetections.go` | 30 minutes |

## Modelled polling and omission

- The `entra.risk` collector refreshes the risky user subset every 15 minutes. The twin retains the
  assessment time as `risk_last_updated`, not as the native source timestamp. The Graph mapper
  does not supply that timestamp. Known false flags are retained as booleans; empty populations
  emit no bucket. The bucket counts describe risky users, not the whole directory. Detection and
  snapshot records use the same shared directory user ID and UPN. This model has no tombstones.
- `entra.risk_detections` (30 minutes), `entra.security_alerts` (10 minutes) and
  `entra.security_incidents` (12 minutes) select the current Graph poll window with a 15-minute
  publication lag. Logs carry source time independently of the actual collection time. An alert's
  `incident_id` is the ID on the corresponding first incident update. Nothing replays missed
  windows after a pause. The schedule is a rare-event modelling assumption, not calibrated
  prevalence or a description of an attack.
- Collector registration supplies expected intervals, not availability, delivery or a successful
  poll observation. API drift instrumentation is outside this family.

## Catalogue fields still pending

All five stream events are emitted. The pinned mappers in the table above omit fields absent
from their source records. The catalogue records the union across upstream examples, so these
events remain pending for the following fields.

- `entra.risk_detection` has no linked sign-in request. The mapper omits `request_id` and
  `correlation_id`. The fictional finding has no location object, so `location_city`,
  `location_state`, `location_country_or_region`, `location_latitude` and `location_longitude`
  are absent. It has no additional information for `user_agent` or `mitre_techniques`.
- `entra.service_principal_risk_detection` and `entra.agent_risk_detection` have no technique
  list in their additional information. Both omit `mitre_techniques`. The synthetic agent
  record also lacks `risk_evidence`.
- `entra.security_alert` is a new finding awaiting review. Its source supplies no `category`,
  `classification`, `detection_source`, `determination` or evidence array. The mapper only
  sets `evidence_count` when it has an array.
- `entra.security_incident` models the first update. It has no assignee, score or tags.
  The mapper therefore omits `assigned_to`, `priority_score` and `system_tags`.

The Graph logs cover the same catalogue names as the optional blob routes in
`internal/collectors/entra/risk/blob.go` and `internal/collectors/entra/riskdetections/blob.go`.
The model does not emit duplicate blob records or later incident revisions.

## Workload and agent joins

The runner supplies the same read-only tenant inventory to each consumer. A mismatched tenant
is rejected before any projection. The model selects ordinary local service principals, not external
resources or agent blueprint principals. For agents it selects the agent identity, not its blueprint
or a principal.

The service principal twin's `id` and the detection's `service_principal_id` use the same directory
principal object ID. The twin's `app_id` uses the logical application ID, never the registration or
principal object ID. Enriched detections carry that same `app_id` and the selected principal name;
sparse detections leave both absent, as well as `source` and `detection_timing_type`. The agent twin's
`id` joins the detection's `agent_id`. The pinned agent risk records do not supply `blueprint_id`,
so the shared directory lineage does not fill it. Detection record IDs are fresh and independent of
subject IDs. No request, correlation or attack detail is inferred.

Principal snapshots share the user-risk poll. Agent snapshots have a separate 15-minute poll.
Each poll replaces its standing gauge buckets. Metrics exports between polls repeat the latest
counts with the current export time, and snapshot twins are emitted only on polls. A bucket
that becomes empty is omitted from that poll onwards. Both detections use 30-minute windows
and the pinned 15-minute publication lag. The simulated workload snapshot can show remediation after an earlier
confirmed detection; it does not describe how remediation happened. These are passive model
outcomes, not calibrated prevalence or evidence of live collection.

# Graph2otel Entra risk [slug: graph2otel-entra-risk]

The registered family still exposes only the `entra.risk` [expected interval](graph2otel-selfobs-collectors.md)
when explicitly enabled. It does not publish product signals or report a completed poll.

The offline projection models passive Identity Protection observations in a fictional tenant. It
makes no Graph requests and is not connected to the runner. If wired later, native OTLP would use
the [shared exporter envelope](graph2otel-selfobs-exporter.md):
`entra` is the log resource domain, and `tenant_id` and `ingest_transport` are record metadata.
The family does not attach user, workload, agent or event identities to metric points or stream labels.

## Pinned inventory

Names below are native names before receiver translation. Provenance is graph2otel at
[`752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra).

| Signal | Shape | Pinned source path | Offline projection |
| --- | --- | --- | --- |
| `entra.risky_users.total` | Gauge, `{user}`, `risk_level` and `risk_state` | `internal/collectors/entra/risk/risk.go` | Projected offline |
| `entra.risky_user` | Snapshot log twin | `internal/collectors/entra/risk/risk.go`, `internal/collectors/entra/risk/blob.go` | Graph projected offline; blob twin ownership pending |
| `entra.risk_detection` | Source-timed detection log | `internal/collectors/entra/riskdetections/riskdetections.go`, `internal/collectors/entra/riskdetections/blob.go` | Graph projected offline; blob route pending |
| `entra.security_alert` | Creation-timed alert log | `internal/collectors/entra/securityalerts/securityalerts.go` | Projected offline |
| `entra.security_incident` | Last-update-timed incident log | `internal/collectors/entra/securityincidents/securityincidents.go` | First update projected offline; later incident revisions pending |
| `entra.risky_service_principals.total` | Gauge, `{service_principal}`, `risk_level` and `risk_state` | `internal/collectors/entra/risk/risk.go` | Requires inventory injection |
| `entra.risky_service_principal` | Snapshot log twin | `internal/collectors/entra/risk/risk.go` | Requires inventory injection |
| `entra.service_principal_risk_detection` | Source-timed detection log | `internal/collectors/entra/spriskdetections/spriskdetections.go` | Requires inventory injection |
| `entra.risky_agents.total` | Gauge, `{agent}`, `risk_level` and `risk_state` | `internal/collectors/entra/riskyagents/riskyagents.go` | Requires inventory injection |
| `entra.risky_agent` | Snapshot log twin | `internal/collectors/entra/riskyagents/riskyagents.go` | Requires inventory injection |
| `entra.agent_risk_detection` | Source-timed detection log | `internal/collectors/entra/agentriskdetections/agentriskdetections.go` | Requires inventory injection |

## Modelled polling and omission

- The offline `entra.risk` model projects the risky user subset and its gauge every 15 minutes. The twin retains the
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
- The model does not generate request or correlation IDs without shared sign-in facts. It also
  leaves location, technique tags and user agent absent on detections, and does not add
  `risk_type`, which the pinned mapper explicitly excludes. Alerts omit category, detection
  source, classification, determination and evidence count when not modelled. Incidents omit
  assignee, priority, tags and expanded-alert attributes. Omission is not an empty placeholder.
- Collector registration supplies expected intervals, not availability, delivery or a successful
  poll observation. API drift instrumentation is outside this family.

## Workload and agent joins

The workload and agent projections need one read-only application inventory from the same admitted
synthetic tenant. Without it, the offline projector covers only users and cases. A mismatched tenant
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

Principal snapshots share the modelled 15-minute risk cadence; agent snapshots have their own
15-minute cadence. Both detections use 30-minute windows and the pinned 15-minute publication lag. The gauges count
only the matching twins. The simulated workload snapshot can show remediation after an earlier
confirmed detection; it does not describe how remediation happened. These are passive model
outcomes, not calibrated prevalence or evidence of live collection.

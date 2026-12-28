# Graph2otel Intune platform [slug: graph2otel-intune-platform]

Enable `integrations.graph2otel.intune_platform.enabled` to project the tenant's Intune integrations,
certificates, elevation reports, roles and audit trail. The runner binds the shared endpoint roster
through `BuildWithRoster`. The standalone `Build` has no tenant and reports only the expected
`intune.connectors` interval.

## Polls and sources

Source paths below are relative to
[graph2otel 752c2ae, internal/collectors/intune/](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune).
The same collector names, transports and intervals feed [collector health](graph2otel-selfobs-collectors.md).
The metric table uses the same source names.

| Collector | Transport | Interval | Source | OTLP event and volume |
| --- | --- | --- | --- | --- |
| `intune.apple_tokens` | `graph` | 6 h | `appletokens/appletokens.go` | Metrics only, one APNS, VPP and DEP integration each |
| `intune.connectors` | `graph` | 15 min | `connectors/connectors.go` | `intune.connector` for the Android managed store only |
| `intune.certificates` | `graph` | 30 min | `certificates/certificates.go` | `intune.device_certificate` per user device plus one delegated mailbox |
| `intune.cert_inventory` | `report_export` | 6 h | `certinventoryreport/certinventoryreport.go` | `intune.device_certificate` per device |
| `intune.cloud_pki` | `graph` | 12 h | `cloudpki/cloudpki.go` | `intune.cloud_pki_authority` per root and issuer, `intune.cloud_pki_leaf_certificate` per issued device certificate |
| `intune.epm_denied` | `report_export` | 6 h | `epmdenied/epmdenied.go` | `intune.epm_denied` per affected user and device |
| `intune.epm_elevation_events` | `report_export` | 6 h | `epmelevationevents/epmelevationevents.go` | `intune.epm_elevation_events` per new elevation |
| `intune.epm_elevations` | `report_export` | 6 h | `epmelevations/epmelevations.go` | `intune.epm_elevations` per application and elevation type |
| `intune.epm_elevations_by_publisher` | `report_export` | 6 h | `epmelevationsbypublisher/epmelevationsbypublisher.go` | `intune.epm_elevations_by_publisher` per publisher and type |
| `intune.epm_elevations_by_user` | `report_export` | 6 h | `epmelevationsbyuser/epmelevationsbyuser.go` | `intune.epm_elevations_by_user` per user with activity |
| `intune.rbac` | `graph` | 6 h | `rbac/rbac.go` | `intune.role_definition` for one built-in role and `intune.role_assignment` for the tenant operator |
| `intune.audit_events` | `graph` | 15 min | `auditevents/auditevents.go` | `intune.audit_event` for one to four policy assignments per weekday |
| `intune.cloud_pc_audit` | `blob` | 15 min | `cloudpcaudit/cloudpcaudit.go` | `intune.cloud_pc_audit` for one settings change on Mondays |

Snapshot polls repeat unchanged rows. Records use the `intune` event domain, `tenant_id` and
`ingest_transport`. Observation time is the collection tick. Only the two audit streams and
individual elevation events set source time. Audit polls allow 15 minutes for delivery. Graph
starts with an hour of history and Cloud PC with a day. Later polls recover up to a day.
The UTC weekday schedule models a small admin team with occasional maintenance.

## Native metrics

Between polls, each advancing metrics tick publishes the latest gauges with the current timestamp. Each collector replaces its own snapshot on its next poll. For example, token expiry stays fixed until the six-hour refresh. Reading gauges does not repeat logs or the EPM event sum.

All points include `tenant_id` and use collection time. Each instrument is a gauge except
`intune.epm_elevation_events.count`, a monotonic cumulative sum. The `enabled` label is boolean.
Other labels are strings, including the RBAC flags.

| Metric | Unit | Labels beyond tenant | Source |
| --- | --- | --- | --- |
| `intune.apple_token.days_until_expiry` | `d` | `type`, `state`, `token_name` for VPP and DEP | `appletokens` |
| `intune.apple_token.synced_device_count` | `{device}` | `token_name` | `appletokens` |
| `intune.connector.state` | `{connector}` | `connector_type`, `state` | `connectors` |
| `intune.connector.heartbeat_age_seconds` | `s` | `connector_type` | `connectors` |
| `intune.connector.mtd_platform.total` | `{connector}` | `platform`, `enabled` | `connectors` |
| `intune.certificate.days_until_expiry` | `{certificate}` | `expiry_bucket`, `state`, `cert_profile_name` | `certificates` |
| `intune.certificate.state.count` | `{certificate}` | `state` | `certificates` |
| `intune.cert_inventory.days_until_expiry` | `{certificate}` | `bucket`, `issuer` | `certinventoryreport` |
| `intune.cert_inventory.state` | `{certificate}` | `state` | `certinventoryreport` |
| `intune.cloud_pki.authorities` | `{authority}` | `certification_authority_type`, `certification_authority_status` | `cloudpki` |
| `intune.cloud_pki.days_until_expiry` | `d` | `certification_authority_type`, `display_name` | `cloudpki` |
| `intune.cloud_pki.leaf_certificates` | `{certificate}` | `certificate_status`, `display_name` | `cloudpki` |
| `intune.epm_denied.denials` | `{denial}` | `elevation_type` | `epmdenied` |
| `intune.epm_elevation_events.count` | `{event}` | `elevation_type`, `result` | `epmelevationevents` |
| `intune.epm_elevations.count` | `{elevation}` | `elevation_type` | `epmelevations` |
| `intune.epm_elevations_by_publisher.count` | `{elevation}` | `elevation_type` | `epmelevationsbypublisher` |
| `intune.epm_elevations_by_user.count` | `{elevation}` | `elevation_governance` | `epmelevationsbyuser` |
| `intune.rbac.role_assignments` | `{assignment}` | `is_built_in`, `scope_type` | `rbac` |
| `intune.rbac.role_definitions` | `{role}` | `is_built_in`, `is_built_in_role_definition`, `role_definition_type` | `rbac` |

## Reconciling records

Graph distinguishes `managed_device` and `user_pfx` by `source`. Use `ingest_transport=report_export`
to select the inventory view. Issued device rows share `serial_number` and `thumbprint` across Graph,
inventory and Cloud PKI. Every fiftieth device awaits issuance and has no dates or leaf.
The third device models one revoked certificate. Only its leaf has `revocation_date_time`.
The inventory warns on revocation, while the leaf warns only for an active certificate within
seven days of expiry. Cloud PKI includes the exact seven-day boundary. The Graph and inventory
buckets exclude it. The issuing authority warns when `declared_valid_to` differs from the
certificate's `valid_to`. The latter drives the expiry gauge. The root uses declared validity.

Roster matches supply the Intune `device_id` and name to inventory, leaves and managed elevations.
Outside that cohort, inventory and managed elevations share a local ID and leaves omit `device_id`.
Unmanaged elevations and denials use separate endpoint IDs. Audit actors and the role member
reference tenant users. The two audit streams share the admin application ID and expose only
modified property names. RBAC lists use comma-separated text, and `members_count` and
`assignment_count` are integers.

Endpoint Privilege Management (EPM) reports group the same 30 days of weekday maintenance
by application, publisher and user. Two to eight elevations per weekday represent occasional
staff activity across the estate. The event counter starts with those 30 days, then counts only
new activity. The [event horizon](graph2otel-selfobs-exporter.md) limits the individual
elevation logs to the last 165 hours. The application and event share `file_hash`. `UnmanagedElevation` records warn,
as do user reports with unmanaged activity. One blocked attempt each Tuesday uses a separate
`hash`. The denial gauge counts report rows, while `month_elevation_count` is the number of
attempts in each row. EPM log counts are decimal strings.

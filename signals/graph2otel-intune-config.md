# Graph2otel Intune config [slug: graph2otel-intune-config]

Enable `integrations.graph2otel.intune_config.enabled` for the tenant's configuration,
app and script snapshots. The [runner](../internal/runner/catalog_graph2otel.go) binds
the [family](../internal/construct/graph2otel/intune-config/projection.go) to the same
managed-device roster as Intune inventory. By default each user has a workstation.
An explicit `device_count` selects a census prefix for joins. Other workstations still
contribute to reports and gauges but omit `device_id`.

## Collectors and sources

Each source path is relative to
[graph2otel at 752c2ae](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune)
under `internal/collectors/intune/`. Each package also has `testdata/signals.json`.
The source column in the signal tables identifies the package.

| Collector | Transport | Interval | Source path |
| --- | --- | --- | --- |
| `intune.app_install_status` | `report_export` | 6h | `appinstallreport/appinstallreport.go` |
| `intune.app_protection` | `graph` | 30m | `appprotection/appprotection.go` |
| `intune.config_assignment_status` | `report_export` | 6h | `configassignments/configassignments.go` |
| `intune.config_profile_device_status` | `report_export` | 6h | `configprofiledevicestatus/configprofiledevicestatus.go` |
| `intune.config_profiles` | `graph` | 30m | `configprofiles/configprofiles.go` |
| `intune.config_setting_status` | `report_export` | 6h | `configsettingstatus/configsettingstatus.go` |
| `intune.gpo_analytics` | `graph` | 24h | `gpoanalytics/gpoanalytics.go` |
| `intune.mobile_apps` | `graph` | 30m | `mobileapps/mobileapps.go` |
| `intune.remediation_run_states` | `graph` | 1h | `remediationrunstates/remediationrunstates.go` |
| `intune.scripts` | `graph` | 30m | `scripts/scripts.go` |
| `intune.settings_catalog` | `graph` | 30m | `settingscatalog/settingscatalog.go` |

Each collector refreshes its gauges and emits eligible logs on the first tick of each poll
window. Each advancing tick reports the latest gauge values with the current timestamp.
Missing series disappear when that collector replaces its snapshot.
The exporter sets `service.name=graph2otel`,
uses scope `github.com/rknightion/graph2otel` and adds `tenant_id` to points and logs.
The [interval registry](graph2otel-selfobs-collectors.md) uses the same schedules.

## Native OTLP gauges

Points carry collection time. Dimensions are strings except the booleans `assigned`
and `migrating`. Zero counts represent measured empty buckets.

| Metric | Unit | Dimensions | Source |
| --- | --- | --- | --- |
| `intune.app_install_status.installations` | `{installation}` | `install_state`, `platform` | appinstallreport |
| `intune.app_protection.flagged_registrations` | `{registration}` | `flagged_reason`, `platform` | appprotection |
| `intune.app_protection.policy.count` | `{policy}` | `assigned`, `platform` | appprotection |
| `intune.wip.policy.count` | `{policy}` | `assigned` | appprotection |
| `intune.config_assignment_status.assignments` | `{assignment}` | `policy_platform`, `report_status` | configassignments |
| `intune.config_profile_device_status.devices` | `{device}` | `report_status` | configprofiledevicestatus |
| `intune.config_profile.count` | `{profile}` | `odata_type` | configprofiles |
| `intune.config_profile.status` | `{profile}` | `profile_name`, `state` | configprofiles |
| `intune.config_profile.version` | `1` | `profile_name` | configprofiles |
| `intune.config_setting_status.devices` | `{device}` | `setting_device_status` | configsettingstatus |
| `intune.gpo.config.count` | `{config}` | `ingestion_type` | gpoanalytics |
| `intune.gpo.migration_readiness` | `{report}` | `readiness`, `report_name` | gpoanalytics |
| `intune.gpo.supported_settings_percent` | `%` | `report_name` | gpoanalytics |
| `intune.mobile_app_config.status` | `{device}` | `policy_name`, `status` | mobileapps |
| `intune.mobile_apps.count` | `{app}` | `app_type`, `publishing_state` | mobileapps |
| `intune.remediation_run_states.devices` | `{device}` | `detection_state`, `remediation_name`, `remediation_state` | remediationrunstates |
| `intune.remediation.overview.remediated_device_count` | `{device}` | None | scripts |
| `intune.remediation.overview.script_count` | `{script}` | None | scripts |
| `intune.remediation.remediated_cumulative_devices` | `{device}` | `script_name` | scripts |
| `intune.remediation.summary` | `{device}` | `phase`, `script_name`, `state` | scripts |
| `intune.script.run_summary` | `{run}` | `os`, `run_state`, `script_name`, `target` | scripts |
| `intune.intent.count` | `{intent}` | `migrating` | settingscatalog |
| `intune.intent.devices` | `{device}` | `compliance_status`, `intent_name` | settingscatalog |
| `intune.security_baseline.devices` | `{device}` | `baseline_name`, `state` | settingscatalog |
| `intune.settings_catalog.policy.count` | `{policy}` | `platform`, `technology`, `template_family` | settingscatalog |

## Snapshot logs

Each event uses `graph2otel.event_domain=intune` and carries `ingest_transport`.
The mappers supply no event time. The exporter sets observed time to collection time.
All fields below are strings, including decimal counts and codes. A question mark
marks a field omitted when unavailable. Severity defaults to INFO.

| Event | Fields | WARN condition | Source |
| --- | --- | --- | --- |
| `intune.app_install_status` | `app_id`, `app_name`, `publisher`, `platform`, `platform_code`, `installed_device_count`, `failed_device_count`, `not_applicable_device_count`, `not_installed_device_count`, `pending_install_device_count` | Any failed install | appinstallreport |
| `intune.app_registration` | `user_id`?, `device_tag`, `app_identifier`, `platform`, `flagged_reasons` | `rooted_device` | appprotection |
| `intune.config_assignment_status` | `policy_id`, `policy_name`, `device_id`?, `device_name`, `upn`?, `report_status`, `assignment_status_code`, `policy_platform`, `policy_type` | `Conflict` or `Error` | configassignments |
| `intune.config_profile_device_status` | `policy_id`, `policy_name`, `device_id`?, `device_name`, `upn`?, `report_status`, `policy_status`?, `unified_policy_type` | `Conflict` or `Error` | configprofiledevicestatus |
| `intune.config_setting_status` | `policy_id`, `setting_id`, `setting_name`, `compliant_device_count`, `conflict_device_count`, `error_device_count` | Any conflict or error | configsettingstatus |
| `intune.remediation_run_states` | `remediation_id`, `remediation_name`, `publisher`, `device_id`?, `device_name`, `os`, `os_version`, `ownership`, `detection_state`, `remediation_state`, `detection_output`?, `detection_script_error`?, `remediation_script_error`?, `last_state_update`?, `last_sync_date_time`? | Detection `fail` or `scriptError`, or either script error field present | remediationrunstates |

## Population and joins

Each workstation receives one platform profile. Both device reports use its policy ID
and the managed device ID. Pending enrolments omit the UPN. A setting summary appears
once per profile with evaluated devices, excluding pending and inapplicable assignments.
Two legacy policy reports measure supported settings at 8 of 8 and 6 of 8.

Every 100 workstations include 80 Windows and 20 Macs. Inventory scripts count only
devices that checked in. Windows devices each have one remediation run state, including
pending checks. Completed check-ins carry RFC 3339 sync and update fields. Only detections
of an issue enter remediation outcome totals. The cumulative gauge counts distinct repairs
over 30 days. Both Windows intents have device summaries, but only the legacy intent
contributes to `intune.intent.count`. The migrated one counts as a Settings Catalog policy.

The four install rows cover three Windows apps and one iOS app assigned to every tenth
user. The office suite shares its app ID with Autopilot preparation. Every fifth user
has a protected mobile app registration with its own device tag. Ordinary registrations
count in the `none` bucket. The source logs only flagged registrations, so a small
tenant such as the eight-user coverage fixture has no `intune.app_registration` event.
The synthetic flagged cohort starts at census index 120 and repeats every 400 users.

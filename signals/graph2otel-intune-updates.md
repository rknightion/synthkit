# Graph2otel Intune updates [slug: graph2otel-intune-updates]

With `intune_updates.enabled`, the runner binds the tenant and managed-device roster to the following collectors. Each link points to the collector and mapper at graph2otel commit `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`. The adjacent `testdata/signals.json` files supply the signal inventories. The standalone builder without a world registers only the Autopilot interval.

| Collector and source | Transport | Poll interval |
|---|---|---|
| [`intune.autopilot`][autopilot] | `graph` | 30 min |
| [`intune.updates`][updates] | `graph` | 30 min |
| [`intune.windows_updates`][windowsupdates] | `graph` | 1 h |
| [`intune.autopilot_events`][autopilotevents] | `graph` | 20 min |
| [`intune.autopilot_deployment`][autopilotdeployment] | `report_export` | 6 h |
| [`intune.autopilot_deployment_apps`][autopilotdeploymentapps] | `report_export` | 6 h |
| [`intune.autopilot_deployment_scripts`][autopilotdeploymentscripts] | `report_export` | 6 h |
| [`intune.feature_update_devices`][featureupdatedevices] | `report_export` | 6 h |
| [`intune.feature_update_summary`][featureupdatesummary] | `report_export` | 6 h |
| [`intune.quality_update_summary`][qualityupdatesummary] | `report_export` | 6 h |
| [`intune.driver_update_summary`][driverupdatesummary] | `report_export` | 6 h |

Snapshots run on the first tick and repeat in each new poll slot, with one observation after a gap. The parent stamps `tenant_id` on points and records, adds `ingest_transport` on records and sets the `intune` log domain. Snapshot logs carry collection time in `ObservedTimeUnixNano` and leave `TimeUnixNano` unset, even when an attribute describes an older enrolment or release. The event stream sets `TimeUnixNano` to the time of preparation.

## Native OTLP gauges

Each advancing metrics tick publishes the last gauge values with the current timestamp. The 30-minute, hourly and six-hour polls replace their own values independently. A pause expiry disappears on the first poll after the pause ends. Reading gauges does not repeat snapshot logs or trigger the 20-minute Autopilot event stream.

The table gives the point attributes in addition to `tenant_id`. All dimensions are strings. Each count reflects the current snapshot.

| Gauge | Unit | Point attributes | Source |
|---|---|---|---|
| `intune.autopilot.devices` | `{device}` | `enrollment_state`, `group_tag` | [autopilot][autopilot] |
| `intune.autopilot.profile.assignments` | `{assignment}` | `profile_name` | [autopilot][autopilot] |
| `intune.autopilot.profile.count` | `{profile}` | `device_type`, `preprovisioning_allowed` | [autopilot][autopilot] |
| `intune.autopilot.profile.esp_timeout_minutes` | `min` | `profile_name` | [autopilot][autopilot] |
| `intune.autopilot.profile.setting` | `1` | `profile_name`, `setting` | [autopilot][autopilot] |
| `intune.autopilot.stale_contact.count` | `{device}` | `group_tag` | [autopilot][autopilot] |
| `intune.autopilot.sync_age_seconds` | `s` | None | [autopilot][autopilot] |
| `intune.autopilot.sync_status` | `1` | `sync_status` | [autopilot][autopilot] |
| `intune.driver_update.pending_approval` | `{update}` | `profile_name` | [updates][updates] |
| `intune.driver_update.sync_staleness_seconds` | `s` | `profile_name` | [updates][updates] |
| `intune.feature_update_profile.eol_target` | `s` | `feature_update_version`, `profile_name` | [updates][updates] |
| `intune.quality_update_config.count` | `{resource}` | `resource_type` | [updates][updates] |
| `intune.update_ring.pause_expiry_seconds` | `s` | `ring_name`, `update_type` | [updates][updates] |
| `intune.update_ring.pause_state` | `1` | `ring_name`, `update_type` | [updates][updates] |
| `intune.update_ring.rollback_active` | `1` | `ring_name`, `update_type` | [updates][updates] |
| `intune.update_ring.status` | `{device}` | `ring_name`, `state` | [updates][updates] |
| `intune.windows_updates.deployments` | `{deployment}` | `catalog_entry_type`, `deployment_effective_state`, `deployment_requested_state` | [windowsupdates][windowsupdates] |
| `intune.windows_updates.update_policies` | `{policy}` | `update_category` | [windowsupdates][windowsupdates] |
| `intune.autopilot_deployment.deployments` | `{device}` | `deployment_status` | [autopilotdeployment][autopilotdeployment] |
| `intune.autopilot_deployment_apps.installs` | `{app}` | `policy_install_status` | [autopilotdeploymentapps][autopilotdeploymentapps] |
| `intune.autopilot_deployment_scripts.executions` | `{script}` | `policy_install_status` | [autopilotdeploymentscripts][autopilotdeploymentscripts] |
| `intune.feature_update_devices.alerts` | `{device}` | `latest_alert_message`, `policy_name` | [featureupdatedevices][featureupdatedevices] |
| `intune.feature_update_devices.states` | `{device}` | `aggregate_state`, `policy_name` | [featureupdatedevices][featureupdatedevices] |
| `intune.feature_update_devices.update_status` | `{device}` | `device_update_status`, `policy_name` | [featureupdatedevices][featureupdatedevices] |
| `intune.feature_update_summary.devices` | `{device}` | `feature_update_version`, `policy_id`, `policy_name`, `update_deployment_state` | [featureupdatesummary][featureupdatesummary] |
| `intune.quality_update_summary.devices` | `{device}` | `expedite_release_date`, `policy_id`, `policy_name`, `update_deployment_state` | [qualityupdatesummary][qualityupdatesummary] |
| `intune.driver_update_summary.devices` | `{device}` | `policy_id`, `policy_name`, `update_deployment_state` | [driverupdatesummary][driverupdatesummary] |

## Native OTLP logs

Attributes below are strings unless specified otherwise. Keys are the union across rows. The mapper omits absent values.

| Event | Record attributes | Source |
|---|---|---|
| `intune.autopilot.sync` | `id`, `last_manual_sync_trigger_date_time`, `last_sync_date_time`, `sync_status` | [autopilot][autopilot] |
| `intune.windows_update_deployment` | `audience_id`, `catalog_entry_id`, `catalog_entry_type`, `created_date_time`, `days_until_forced_reboot`, `deployment_effective_state`, `deployment_id`, `deployment_requested_state`, `deployment_state_matches_request`, `deployment_state_reasons`, `display_name`, `is_expeditable`, `is_expedited`, `is_readiness_test`, `last_modified_date_time`, `update_cadence`, `update_classification`, `update_content_type`, `update_release_date_time` | [windowsupdates][windowsupdates] |
| `intune.windows_update_policy` | `audience_id`, `auto_enrollment_update_categories`, `compliance_change_rule_types`, `content_filter_cadences`, `content_filter_classifications`, `content_filter_types`, `created_date_time`, `deployment_start_delays`, `is_hotpatch_enabled`, `offer_as_optional`, `offer_while_recommended_by`, `policy_id`, `rule_last_evaluated_date_times`, `rules_never_evaluated` | [windowsupdates][windowsupdates] |
| `intune.autopilot_event` | `account_setup_duration_seconds`, `account_setup_status`, `deployment_duration_seconds`, `deployment_state`, `device_id`, `device_serial_number`, `device_setup_duration_seconds`, `device_setup_status`, `enrollment_failure_details`, `enrollment_type`, `id` | [autopilotevents][autopilotevents] |
| `intune.autopilot_deployment` | `current_provisioning_phase`, `deployment_duration_seconds`, `deployment_status`, `device_id`, `device_name`, `enrollment_time`, `phase`, `result_code`, `serial_number`, `upn` | [autopilotdeployment][autopilotdeployment] |
| `intune.autopilot_deployment_apps` | `app_name`, `app_type`, `application_id`, `device_id`, `is_admin_selected`, `policy_install_status` | [autopilotdeploymentapps][autopilotdeploymentapps] |
| `intune.autopilot_deployment_scripts` | `device_id`, `display_name`, `policy_id`, `policy_install_status` | [autopilotdeploymentscripts][autopilotdeploymentscripts] |
| `intune.feature_update_device` | `aggregate_state`, `aggregate_state_localized`, `device_id`, `device_name`, `device_update_status`, `device_update_status_localized`, `feature_update_version`, `latest_alert_message`, `latest_alert_message_localized`, `policy_name`, `upn` | [featureupdatedevices][featureupdatedevices] |

## Population and timing

The model assigns one work machine per user. The shared Windows partition covers four in five users per complete hundred. macOS devices contribute to none of these reports. A selected managed device supplies `device_id`, with `device_name` and `upn` on the deployment and feature reports. Outside the roster the observations remain, with those references omitted. Registration counts do not depend on a successful join.

* **Registration.** The `Pilot` and `Standard` groups share one preparation profile with one assignment and a 60-minute timeout. The stale gauge counts only contacts older than 30 days and can be absent in a small fleet. The daily 03:00 UTC sync normally reports `completed`. One run in 28 reports `failed`, with one WARN per poll until recovery. The manual trigger timestamp appears after a two-hour retry.
* **Preparation.** A three-year laptop replacement cycle produces about one event per 1,095 Windows machines per day. Each 20-minute window includes its upper boundary and excludes its lower boundary. Quiet windows have no events. Events carry double-precision durations in seconds. Successful events are INFO with account setup duration. About 3% fail at account setup with ERROR and `enrollment_failure_details`. Reports repeat the preceding 90 days of preparations, one deployment, one app and one script per device. Deployment status `2` is INFO and status `3` with non-zero result is WARN. The app and script finish before account setup and both report `2` at INFO. Report durations and status codes remain strings.
* **Servicing.** Two rings divide the estate into `Pilot` and `Broad`. The pilot pauses quality updates for two days per 28-day cycle. Only that pause has an expiry. One feature policy has one device twin per Windows machine. `Success` with alert `0` is INFO. `InProgress` and `Failed` are WARN. Each summary partitions the same fleet into `success`, `in_progress` and `error`, plus `cancelled` for drivers. Summary reports emit gauges only.
* **Deployment service.** From 1 October 2025 the tenant has one policy and one deployment each for quality and driver updates. Policies and the offering quality deployment are INFO. The paused driver deployment is WARN because the requested state is `offering`. The mapper emits `rules_never_evaluated` and `days_until_forced_reboot` as integers. Flags remain strings and lists become comma-separated strings.

[autopilot]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/autopilot/autopilot.go
[updates]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/updates/updates.go
[windowsupdates]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/windowsupdates/windowsupdates.go
[autopilotevents]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/autopilotevents/autopilotevents.go
[autopilotdeployment]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/autopilotdeployment/autopilotdeployment.go
[autopilotdeploymentapps]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/autopilotdeploymentapps/autopilotdeploymentapps.go
[autopilotdeploymentscripts]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/autopilotdeploymentscripts/autopilotdeploymentscripts.go
[featureupdatedevices]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/featureupdatedevices/featureupdatedevices.go
[featureupdatesummary]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/featureupdatesummary/featureupdatesummary.go
[qualityupdatesummary]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/qualityupdatesummary/qualityupdatesummary.go
[driverupdatesummary]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/driverupdatesummary/driverupdatesummary.go

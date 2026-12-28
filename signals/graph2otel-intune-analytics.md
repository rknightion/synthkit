# Graph2otel Intune analytics [slug: graph2otel-intune-analytics]

Source: graph2otel commit `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`. Every row below maps to a function in [`internal/collectors/intune/endpointanalytics/endpointanalytics.go`][collector]. Read the [mapper tests][tests] and [signal fixture][fixture] alongside it. The fixture is a lower bound; the mapper also reads optional fields that do not appear in the fixture. Attribute names come from [the pinned semantic conventions][attrs].

With `intune_analytics.enabled`, the runner binds the shared roster and registers `intune.endpoint_analytics` on `graph` at a one-hour [expected interval](graph2otel-selfobs-collectors.md). The standalone builder without a tenant registers only that interval. The first poll runs immediately. The collector is a snapshot, including its startup history fetch. Each poll repeats the current report without adding hourly reboots or backfilling missed polls. A synthetic daily publication delay models complete UTC days becoming available six hours after midnight. This delay and the seven-day lookback are simulation choices, not Graph service guarantees. Startup twins retain the original boot time across polls. Other twins have no source event time. The parent construct stamps observation time, `tenant_id` and `ingest_transport`, with an `intune` log resource domain and the graph2otel OTLP scope.

Product reports require composition to supply the canonical typed device roster for the same tenant. Matching user, site and device name alone does not establish tenant identity. Binding rejects any selected managed-device ID that differs from the shared census for that tenant and user, even if the device would not enter the pilot. A valid selection keeps its supplied keys. The pilot takes up to the first 1,024 selected Windows devices in tenant census order. This models a staged rollout to one office-sized group, independent of tenant size. An empty selection retains the tenant baseline and four anomaly counts with no device observations. The pinned source confirms that device scores and work-from-anywhere use a managed-device `id`, and that startup processes are filtered by that same key and report it as `device_id`. Other device twins carry `device_id` when the synthetic row represents that selected managed endpoint. This models an exact Intune join for those rows, not a claim that every source report covers the same population or that other product IDs are interchangeable.

Device score, battery, resource and readiness censuses include the pilot's unassessed devices, without inventing readings for them. Only assessed devices contribute startup history, startup processes and per-device app health. Reboots are based on two working-day restarts per assessed laptop per week, with occasional updates and rare faults. Each assessed device has one startup process, one app-health twin and two active applications out of three. Each active application has one tenant-wide twin. The fleet count includes each device once even when it runs multiple applications. App usage, failures and their rollups come from the same reporting window. The model uses a small fictional application roster and does not read machines, paths or endpoint data.

## Native OTLP metrics

Between hourly polls, each advancing metrics tick publishes the latest gauges with a fresh timestamp. Only a source poll replaces those values, emits log records and adds observations to the cumulative histograms.

Boot histograms include the full seven-day report. The [event horizon](graph2otel-selfobs-exporter.md) withholds individual startup logs older than 165 hours at each collection, including hourly reads of the same report.

All metrics have the parent `tenant_id` attribute. The table lists only the additional point attributes. Devices, users, serials, processes and fault buckets are not metric dimensions. In particular, `app_name` on the crash gauge is the normalised, lower-case executable name, while `app_name` on the twin is not normalised. Histograms accumulate observations across polls, including repeated observations from a report that has not refreshed. Startup explicit bounds are 5,000, 10,000, 15,000, 20,000, 30,000, 45,000, 60,000, 90,000, 120,000, 180,000 and 300,000 ms. Score bounds are 10 to 100 by tens.

| Instrument | Kind | Unit | Point attributes | [Source mapper][collector] |
|---|---|---|---|---|
| `intune.uxa.device_score` | histogram | `{score}` | `category` | `collectDeviceScores` |
| `intune.uxa.device_count` | gauge | `{device}` | `health_state` | `collectDeviceScores` |
| `intune.uxa.boot_time_ms` | histogram | `ms` | `restart_category` | `collectStartupHistories` |
| `intune.uxa.login_time_ms` | histogram | `ms` | `restart_category` | `collectStartupHistories` |
| `intune.uxa.app_crash_count` | gauge | `{crash}` | `app_name` | `collectAppHealth` |
| `intune.uxa.app_health.os_version_score` | gauge | `{score}` | `os_version`, `health_state` | `collectAppHealthOSVersion` |
| `intune.uxa.app_health.active_device_count` | gauge | `{device}` | `os_version` | `collectAppHealthOSVersion` |
| `intune.uxa.app_health.mean_time_to_failure_minutes` | gauge | `min` | `os_version` | `collectAppHealthOSVersion` |
| `intune.uxa.app_health.device_count` | gauge | `{device}` | `health_state` | `collectAppHealthDevicePerformance` |
| `intune.uxa.battery_health.device_count` | gauge | `{device}` | `health_state` | `collectBatteryHealth` |
| `intune.uxa.battery_health_score` | histogram | `{score}` | `health_state` | `collectBatteryHealth` |
| `intune.uxa.resource_performance.device_count` | gauge | `{device}` | `health_state` | `collectResourcePerformance` |
| `intune.uxa.resource_performance_score` | histogram | `{score}` | `health_state` | `collectResourcePerformance` |
| `intune.uxa.baseline_score` | gauge | `{score}` | `baseline_name`, `is_built_in` | `collectBaselines` |
| `intune.uxa.anomaly_count` | gauge | `{anomaly}` | `anomaly_severity` | `collectAnomalySeverityOverview` |
| `intune.uxa.work_from_anywhere.device_count` | gauge | `{device}` | `upgrade_eligibility`, `health_state` | `collectWorkFromAnywhere` |
| `intune.uxa.model_score` | gauge | `{score}` | `category`, `model`, `manufacturer`, `health_state` | `collectModelScores` |
| `intune.uxa.model_device_count` | gauge | `{device}` | `model`, `manufacturer`, `health_state` | `collectModelScores` |

Score categories are `endpoint_analytics`, `startup_performance`, `app_reliability`, `work_from_anywhere`, `battery_health` and `mean_resource_spike_time`. The model emits `meeting_goals`, `needs_attention` and `insufficient_data` where the report applies, and uses `other` for application and OS app-health status `TBD` as the mapper does. Anomaly severities are `low`, `medium`, `high` and `informational`, including reported zero counts. `is_built_in` is a string. Insufficient-data rows can still count as devices without contributing score samples. App mean time to failure is absent when no failure was observed; neither `2147483647` nor a fabricated zero is emitted.

## Native OTLP log twins

The columns list source attributes, including conditionals, before parent stamping. Numeric readings and boolean flags in these records are strings, not native numbers or booleans. `battery_ids` is a comma-delimited string on the wire, per the [pinned log conversion][emitter].

| Event | Record attributes | [Source mapper][collector] |
|---|---|---|
| `intune.device_endpoint_analytics` | `id`, `device_name`, `model`, `manufacturer`, `health_state`, `endpoint_analytics_score`, `startup_performance_score`, `app_reliability_score`, `work_from_anywhere_score`, `battery_health_score`, `mean_resource_spike_time_score` | `collectDeviceScores` |
| `intune.device_startup` | `device_id`, `os_version`, `restart_category`, `restart_stop_code`, `restart_fault_bucket`, `is_first_login`, `is_feature_update`, `core_boot_time_ms`, `group_policy_boot_time_ms`, `feature_update_boot_time_ms`, `total_boot_time_ms`, `core_login_time_ms`, `group_policy_login_time_ms`, `responsive_desktop_time_ms`, `total_login_time_ms` | `collectStartupHistories` |
| `intune.device_startup_process` | `device_id`, `process_name`, `product_name`, `publisher`, `startup_impact_ms` | `emitStartupProcesses` |
| `intune.app_health` | `app_name`, `app_display_name`, `publisher`, `health_state`, `app_crash_count`, `app_hang_count`, `active_device_count`, `app_usage_duration`, `app_health_score`, `mean_time_to_failure_minutes` | `collectAppHealth` |
| `intune.device_app_health` | `device_id`, `device_name`, `model`, `manufacturer`, `health_state`, `app_crash_count`, `app_hang_count`, `crashed_app_count`, `device_app_health_score`, `mean_time_to_failure_minutes` | `collectAppHealthDevicePerformance` |
| `intune.device_battery_health` | `device_id`, `device_name`, `model`, `manufacturer`, `health_state`, `battery_count`, `battery_ids`, `battery_health_score`, `max_capacity_percentage`, `estimated_runtime_minutes`, `battery_age_days`, `full_battery_drain_count` | `collectBatteryHealth` |
| `intune.device_resource_performance` | `device_id`, `device_name`, `model`, `manufacturer`, `health_state`, `cpu_display_name`, `disk_type`, `machine_type`, `processor_core_count`, `total_ram_mb`, `cpu_clock_speed_mhz`, `resource_performance_score`, `cpu_spike_time_percentage`, `ram_spike_time_percentage`, `cpu_spike_time_score`, `ram_spike_time_score`, `average_spike_time_score`, `cpu_spike_time_percentage_threshold`, `ram_spike_time_percentage_threshold` | `collectResourcePerformance` |
| `intune.device_work_from_anywhere` | `id`, `device_name`, `serial_number`, `manufacturer`, `model`, `ownership`, `os`, `os_version`, `upgrade_eligibility`, `health_state`, `work_from_anywhere_score`, `windows_score`, `cloud_management_score`, `cloud_identity_score`, `cloud_provisioning_score`; conditional failed-check fields below | `collectWorkFromAnywhere` |

Startup restart categories are normalised in attributes (`restart_without_update`, `restart_with_update`, `blue_screen` in the model) but not in the body. Failed boots are WARN when crash evidence is present; they do not contribute absent login phases to the twin or the login-time histogram. App failures are WARN when at least one crash or hang is reported. Battery and resource twins are WARN outside `meeting_goals`. Device score and startup process twins are INFO.

The Windows 11 cohort has `upgrade_eligibility=upgraded` where assessed and `unknown` otherwise. The source warns for `notCapable` and only puts a check on the wire when it failed, as `"true"`. The in-scope fleet has no failed readiness checks, so `ram_check_failed`, `storage_check_failed`, `processor_core_count_check_failed`, `processor_speed_check_failed`, `tpm_check_failed`, `secure_boot_check_failed`, `processor_family_check_failed`, `processor_64bit_check_failed` and `os_check_failed` are absent, not `"false"`. The [signal fixture][fixture] specifically includes `processor_family_check_failed`, `secure_boot_check_failed` and `tpm_check_failed` for `intune.device_work_from_anywhere`. These three keys remain absent from the catalogue witness because [`collectWorkFromAnywhere`][collector] checks each failure before setting it. An unassessed laptop has no readiness scores either.

[collector]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/endpointanalytics/endpointanalytics.go
[tests]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/endpointanalytics/endpointanalytics_test.go
[fixture]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/endpointanalytics/testdata/signals.json
[attrs]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/semconv/attrs_intune.go
[emitter]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/emitter.go

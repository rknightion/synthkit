# Graph2otel Intune devices [slug: graph2otel-intune-devices]

Enable `integrations.graph2otel.intune_devices.enabled` to register 16 collectors on the shared tenant roster. By default each user has one managed laptop. Set `integrations.graph2otel.device_count` to select the first users in census order. Zero keeps the tenant summaries and enrolment configuration without creating any endpoints. The standalone `Config.Build()` has no roster and registers only the hourly inventory interval.

The inventory twin carries the Intune managed-device ID in `id`. Other device records use the same key in `device_id`, including the Graph protection lookup and DefenderAgents report. The roster keeps Entra registration and Defender machine IDs separate. The tenant supplies user identity. Census position determines the platform and report eligibility. Site placement adds no location observation.

## Collector reference

Each collector replaces its gauges on its own poll schedule. Between polls each advancing tick reports the latest values with a fresh timestamp, including the daily hardware inventory. A replacement drops missing series. Logs appear only on source polls.

Each collector name links to its source at graph2otel `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`. All instruments are native OTLP gauges with numeric points at observation time. Parentheses list string dimensions in addition to `tenant_id`. The upstream `sync_staleness_seconds` gauge counts devices by bucket despite the suffix. Explicit zero counts are measurements. Absent readings have no point.

Logs use the `intune` event domain, string attributes including `tenant_id` and `ingest_transport`, and the collection tick as observed time. See the [shared wire contract](graph2otel-selfobs-exporter.md) for resource and scope. Graph and report-export snapshots omit source time and carry reported dates as attributes. Blob inventory and both event streams set source time.

| Collector and source | Poll and transport | Gauge, unit and dimensions | Log event |
|---|---|---|---|
| [`intune.devices`][devices] | 1 h, `graph` | `intune.devices.count` `{device}` (`compliance_state`, `operating_system`), `intune.devices.encrypted.count` `{device}` (`operating_system`), `intune.devices.os_version.count` `{device}` (`operating_system`, `os_version`), `intune.devices.sync_staleness_seconds` `{device}` (`staleness_bucket`), `intune.devices.overview.total` `{device}` (`os`), `intune.devices.overview.enrolled_device_count` `{device}`, `intune.devices.overview.mdm_enrolled_device_count` `{device}`, `intune.devices.overview.dual_enrolled_device_count` `{device}` | None |
| [`intune.devices_blob`][devices-blob] | 15 min, `blob` | None | `intune.managed_device` |
| [`intune.compliance`][compliance] | 15 min, `graph` | `intune.compliance.devices` `{device}` (`state`), `intune.compliance.policy.devices` `{device}` (`policy_name`, `state`), `intune.compliance.policy.users` `{user}` (`policy_name`, `state`), `intune.compliance.policy.version` `1` (`policy_name`), `intune.compliance.setting.devices` `{device}` (`platform`, `setting_name`, `state`) | None |
| [`intune.compliance_alerts`][alerts] | 15 min, `blob` | None | `intune.compliance_alert` |
| [`intune.devices_without_compliance_policy`][without] | 6 h, `report_export` | `intune.devices_without_compliance_policy.devices` `{device}` (`os`) | `intune.devices_without_compliance_policy` |
| [`intune.noncompliant_settings`][settings] | 6 h, `report_export` | `intune.noncompliant_settings.count` `{setting}` (`os`, `setting_status`) | `intune.noncompliant_setting` |
| [`intune.enrollment`][enrolment] | 15 min, `graph` | `intune.enrollment_config.count` `{config}` (`config_type`), `intune.enrollment_config.priority` `1` (`config_name`, `config_type`), `intune.enrollment_config.version` `1` (`config_name`) | None |
| [`intune.enrollment_events`][enrolment-events] | 20 min, `graph` | None | `intune.enrollment_event` |
| [`intune.detected_apps`][apps] | 1 h, `graph` | `intune.detected_apps.catalog_size` `{app}`, `intune.detected_apps.device_count` `{device}` (`app_name`, `platform`) | None |
| [`intune.device_boot_security`][boot] | 6 h, `report_export` | `intune.device_boot_security.devices` `{device}` (`os`, `posture`, `status`) | `intune.device_boot_security` |
| [`intune.device_attestation`][attestation] | 6 h, `report_export` | `intune.device_attestation.devices` `{device}` (`attestation_status`, `os`) | `intune.device_attestation` |
| [`intune.device_encryption`][encryption] | 1 h, `graph` | `intune.device_encryption.devices` `{device}` (`device_type`, `encryption_readiness_state`, `encryption_state`), `intune.device_encryption.policy_state` `{device}` (`encryption_policy_setting_state`) | `intune.device_encryption` |
| [`intune.defender_agents`][defender] | 6 h, `report_export` | `intune.defender_agents.count` `{device}` (`signal`), `intune.defender_agents.product_status` `{device}` (`status`) | `intune.defender_agent` |
| [`intune.firewall_status`][firewall] | 6 h, `report_export` | `intune.firewall_status.devices` `{device}` (`firewall_status`) | `intune.firewall_status` |
| [`intune.hardware_inventory`][hardware] | 24 h, `graph` | `intune.hardware_inventory.devices` `{device}` (`manufacturer`, `operating_system`), `intune.hardware_inventory.tpm_devices` `{device}` (`tpm_specification_version`), `intune.hardware_inventory.device_guard_devices` `{device}` (`credential_guard_state`, `vbs_state`), `intune.hardware_inventory.storage_bytes` `By` (`operating_system`, `storage_state`) | `intune.device_hardware` |
| [`intune.malware`][malware] | 30 min, `graph` | `intune.defender.product_status` `{device}` (`status`), `intune.defender.protection_state` `{device}` (`signal`), `intune.malware.overview.by_category` `{device}` (`category`), `intune.malware.overview.by_severity` `{detection}` (`severity`), `intune.malware.overview.detected_devices` `{device}`, `intune.malware.overview.total` `{detection}` | `intune.device_malware_state` |

## Populations and timing

Every 100 laptops include 80 Windows and 20 macOS devices. The model represents a staged office rollout. Two devices await first check-in and have no assigned policy, three fail encryption and two have 48 hours of grace from first observation. The rest comply. Fleet counts include all devices. Policy, user and setting totals cover the assigned population. A grace deadline appears only during grace. After expiry those devices join the failing cohort. The inventory, fleet and setting vocabularies respectively use `noncompliant`, `non_compliant` and `not_compliant`.

- Inventory, encryption and hardware each produce one record per managed laptop on a fresh snapshot. The blob reader checks every 15 minutes and sees one fresh batch per hour, timestamped five minutes before the hour. Check-ins follow eight-hour phases. Unreported check-ins and storage measurements stay absent. Hardware totals sum reported byte values.
- The no-policy report covers unassigned devices. The setting export emits one row per failed encryption setting. Each laptop has three office applications. Two browser versions coexist during staged upgrades. The tenant has three enrolment configurations.
- Boot, attestation, firewall and Defender reports cover Windows devices with a check-in. Each boot record contributes five posture counts. Two laptops per hundred have overdue signatures and produce Defender warning rows. One of these has a historical quarantined detection. DefenderAgents uses `True` for enabled flags. The Graph twin uses `true`.
- The [malware collector][malware] always polls the tenant overview. It skips the protection sweep above 3,000 Windows devices, including those awaiting check-in in that threshold. At or below the threshold it emits one twin per readable Windows device. With no readable states it omits both `intune.defender` gauges and the twins. The independent DefenderAgents export still runs.
- Enrolment failures model occasional refresh attempts, one per Windows laptop per 1,080 days. The source window spans 20 minutes and ends 15 minutes before the poll. Failed encryption re-evaluations alert once per 30 days per failing device. Their 15-minute window ends five minutes before the poll. Both streams use event time in the selected window and skip missed windows.

Inventory and encryption warn on unencrypted laptops. Protection warns on overdue signatures. Alerts, enrolment failures, unhealthy Defender exports and both compliance exception reports are warnings. Other modelled state records are informational.

## Optional catalogue fields

The pinned mappers omit missing source facts. These fields remain absent from the synthetic records.

| Source | Reason |
|---|---|
| [Inventory blob][devices-blob] | The Devices category lacks `partner_reported_threat_state`. This roster has no Wi-Fi interface identifiers for `wifi_mac_address`. |
| [Compliance alerts][alerts] | The source event has a host name but no separate `device_net_bios_name`, service `scale_unit` or `scenario_name`. The mapper copies these only from non-empty source properties. |
| [Enrolment events][enrolment-events] | Authentication fails before assignment of `device_id` or reporting of `os_version`. |
| [Noncompliant settings][settings] | The setting evaluates successfully to code `4`. There is no evaluation `error_code`. |
| [Attestation][attestation] | Completed attestation has no diagnostic `attestation_status_detail`. The generic TPM reports its version without a `tpm_manufacturer`. |
| [Encryption][encryption] | The pinned mapper documents null `fileVaultStates`. No `file_vault_states` flags are known. Unprotected Windows volumes supply `advanced_bitlocker_states`. |
| [Hardware][hardware] | The laptops have no cellular service or wired address inventory, so `cellular_technology`, `esim_identifier`, `imei`, `phone_number`, `subscriber_carrier` and `wired_ipv4_addresses` are absent. The hardware response contains no battery sample for `battery_level_percentage`. |
| [Hardware][hardware] | The generic profile supplies a TPM specification and Guard states without vendor firmware or licensing details. The mapper omits empty `tpm_manufacturer`, `tpm_version`, `system_management_bios_version`, `device_guard_hardware_requirement_state`, `device_licensing_status`, `operating_system_edition` and `operating_system_language`. |

[devices]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/manageddevices/manageddevices.go
[devices-blob]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/manageddevices/blob.go
[compliance]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/compliance/compliance.go
[alerts]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/compliancealerts/compliancealerts.go
[without]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/deviceswithoutcompliancepolicy/deviceswithoutcompliancepolicy.go
[settings]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/noncompliantsettings/noncompliantsettings.go
[enrolment]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/enrollment/enrollment.go
[enrolment-events]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/enrollmentevents/enrollmentevents.go
[apps]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/detectedapps/detectedapps.go
[boot]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/bootsecurity/bootsecurity.go
[attestation]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/deviceattestation/deviceattestation.go
[encryption]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/deviceencryption/deviceencryption.go
[defender]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/defenderreport/defenderreport.go
[firewall]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/firewallstatus/firewallstatus.go
[hardware]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/hardwareinventory/hardwareinventory.go
[malware]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/intune/malware/malware.go

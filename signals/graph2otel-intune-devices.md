# Graph2otel Intune devices [slug: graph2otel-intune-devices]

The Intune devices model takes an explicit shared roster from the same synthetic tenant census. The roster selects the managed laptops; directory membership alone does not create a managed device. It places a laptop with a synthetic user and site without adding a location observation to the telemetry. The tenant fixture supplies the user fields. Platform, compliance and report eligibility follow the original census profile, not the device ID. An empty roster does not create a fleet.

The roster's Intune managed-device ID is the `id` on the blob-owned inventory twin and the `device_id` on hardware, protection and other supported device records. Graph inventory still supplies counts, not competing twins. The Graph protection lookup uses the Intune managed-device ID even though it describes Defender state. The synthetic DefenderAgents export describes the same selected managed endpoint, not an XDR hunting row. Neither path substitutes a Defender machine ID or an Entra registration ID. IDs do not become metric dimensions. See the [shared wire contract](graph2otel-selfobs-exporter.md) for resource, scope, tenant and transport attributes.

This model is exercised with an explicitly composed offline fixture. The existing blueprint switch, `integrations.graph2otel.intune_devices.enabled`, still registers only the interval until tenant composition supplies the roster.

The source links below pin graph2otel to `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`. Names are native OTLP names, not receiver-projected Prometheus names. All instruments are gauges. An observed zero count is a point; a report with no rows for a dimension does not gain a made-up bucket. `intune.devices.sync_staleness_seconds` is an upstream name exception: its unit is `{device}`, and the value counts devices in a staleness bucket, not seconds.

## Managed inventory and compliance

| Pinned collector source | Poll and transport | Native instruments | Native events |
|---|---|---|---|
| [manageddevices.go][devices] | 1 h, `graph` | `intune.devices.count`, `intune.devices.encrypted.count`, `intune.devices.os_version.count`, `intune.devices.sync_staleness_seconds`, `intune.devices.overview.total`, `intune.devices.overview.enrolled_device_count`, `intune.devices.overview.mdm_enrolled_device_count`, `intune.devices.overview.dual_enrolled_device_count` | The blob twin owns the log in this model |
| [manageddevices/blob.go][devices-blob] | 15 min, `blob` | None | `intune.managed_device` |
| [compliance.go][compliance] | 15 min, `graph` | `intune.compliance.devices`, `intune.compliance.policy.devices`, `intune.compliance.policy.users`, `intune.compliance.policy.version`, `intune.compliance.setting.devices` | None |
| [compliancealerts.go][alerts] | 15 min, `blob` | None | `intune.compliance_alert` |
| [deviceswithoutcompliancepolicy.go][without] | 6 h, `report_export` | `intune.devices_without_compliance_policy.devices` | `intune.devices_without_compliance_policy` |
| [noncompliantsettings.go][settings] | 6 h, `report_export` | `intune.noncompliant_settings.count` | `intune.noncompliant_setting` |
| [enrollment.go][enrolment] | 15 min, `graph` | `intune.enrollment_config.count`, `intune.enrollment_config.priority`, `intune.enrollment_config.version` | None |
| [enrollmentevents.go][enrolment-events] | 20 min, `graph` | None | `intune.enrollment_event` |
| [detectedapps.go][apps] | 1 h, `graph` | `intune.detected_apps.catalog_size`, `intune.detected_apps.device_count` | None |

The Graph inventory counts by bounded OS and compliance dimensions. The blob reader models one fresh inventory batch per hour and does not duplicate it at each 15-minute check. Its twin uses the source timestamp; it omits Graph-only threat state, absent Wi-Fi identifiers and unknown check-in times. Grace deadlines appear only for devices still in grace. Fleet compliance includes unassigned devices; policy and setting totals exclude them. The snapshots use each source's own state vocabulary, including `noncompliant`, `non_compliant` and `not_compliant` on different surfaces.

Failed pre-enrolment authentication carries a directory user and fresh event and correlation IDs but no assigned device ID or reported OS build. It uses the upstream 15-minute source lag. Compliance alerts refer to managed-device and user IDs and carry their own source time; they are sparse failed policy re-evaluations, not an alert for every failing snapshot. The [pinned mapper][alerts] emits `scenario_name` only when the source supplies a non-empty `ScenarioName`. The synthetic report does not model that source fact and omits the attribute. The enrolment and compliance streams do not backfill missed windows.

## Hardware and protection

| Pinned collector source | Poll and transport | Native instruments | Native events |
|---|---|---|---|
| [bootsecurity.go][boot] | 6 h, `report_export` | `intune.device_boot_security.devices` | `intune.device_boot_security` |
| [deviceattestation.go][attestation] | 6 h, `report_export` | `intune.device_attestation.devices` | `intune.device_attestation` |
| [deviceencryption.go][encryption] | 1 h, `graph` | `intune.device_encryption.devices`, `intune.device_encryption.policy_state` | `intune.device_encryption` |
| [defenderreport.go][defender] | 6 h, `report_export` | `intune.defender_agents.count`, `intune.defender_agents.product_status` | `intune.defender_agent` |
| [firewallstatus.go][firewall] | 6 h, `report_export` | `intune.firewall_status.devices` | `intune.firewall_status` |
| [hardwareinventory.go][hardware] | 24 h, `graph` | `intune.hardware_inventory.devices`, `intune.hardware_inventory.tpm_devices`, `intune.hardware_inventory.device_guard_devices`, `intune.hardware_inventory.storage_bytes` | `intune.device_hardware` |
| [malware.go][malware] | 30 min, `graph` | `intune.defender.product_status`, `intune.defender.protection_state`, `intune.malware.overview.by_category`, `intune.malware.overview.by_severity`, `intune.malware.overview.detected_devices`, `intune.malware.overview.total` | `intune.device_malware_state` |

The Windows-only reports use the Windows subset. Defender entity twins render protection flags as lowercase strings; the Defender export uses its raw `True` and `False` spellings and emits a log only for an unhealthy row. The product-status flag label still agrees across both transports. Hardware storage totals derive from the same byte measurements as the individual device logs. Devices without storage measurements omit both byte attributes. Unsupported cellular, firmware and other optional measurements are not simulated. Graph and report-export state twins leave the source timestamp absent, as the pinned mappers do, and carry any source date as an attribute instead.

The [family contract test](../internal/construct/graph2otel/intune-devices/family_test.go) exercises the pinned metric units and dimension sets, source-time boundaries, optional omissions and the shared device joins. [Expected interval](graph2otel-selfobs-collectors.md) describes configured polls only; it is not a claim of live collection or delivery.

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

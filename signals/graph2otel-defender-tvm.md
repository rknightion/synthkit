# Graph2otel Defender TVM [slug: graph2otel-defender-tvm]

Enable `defender_tvm` to project five fictional Defender reports. The runner supplies the same
tenant application inventory and device roster even when Entra and Intune output is disabled.
The default roster includes one device per user. An explicit `device_count: 0` leaves only the
application and principal records. Disabling TVM removes its collectors and all its reports.

All five collectors use Graph transport. The first tick starts a six-hour polling cycle. Each
poll emits the current rows once, even after a gap. Logs carry collection time and leave the source
timestamp unset. Gauges retain their last values between polls and take the current export time.
Only a fresh poll reports success or an empty result to [collector health](graph2otel-selfobs-collectors.md).
Snapshot polls have no window watermark.

## Signals

The links point to graph2otel at `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`. Each collector
emits a log per row and the following gauges. Identifiers stay on log records. The common emitter
adds `tenant_id` and stamps logs with `ingest_transport=graph` in the Defender event domain.

| Collector and mapper | Log | Gauges and units | Dimensions |
| --- | --- | --- | --- |
| [`defender.software_inventory`][software] | `defender.software` | `defender.software.installs` (`{install}`), `defender.software.eos_devices` (`{device}`), `defender.software.products` (`{product}`) | `end_of_support_status` |
| [`defender.secure_config`][config] | `defender.secure_config` | `defender.secure_config.assessments` (`{assessment}`), `defender.secure_config.noncompliant_devices` (`{device}`), `defender.secure_config.impact_at_risk` (`{impact}`) | All use `configuration_category`. Assessments also use `is_compliant`. |
| [`defender.vulnerabilities`][bulletin] | `defender.vulnerability` | `defender.vulnerability.instances` (`{vulnerability}`), `defender.vulnerability.affected_devices` (`{device}`), `defender.vulnerability.cves` (`{cve}`), `defender.vulnerability.max_cvss` (`{score}`), `defender.vulnerability.max_epss` (`1`) | `severity`, `exploit_available` |
| [`defender.oauth_app`][oauth] | `defender.oauth_app` | `defender.oauth_app.apps` (`{app}`), `defender.oauth_app.consented_users` (`{user}`), `defender.oauth_app.max_risk_score` (`{score}`) | All use `privilege_level`. App counts also use `app_status`, `app_origin` and `admin_consented`. |
| [`defender.exposure_graph`][graph] | [`defender.exposure_graph_node` and `defender.exposure_graph_edge`][twins] | `defender.exposure_graph.nodes` (`{node}`), `defender.exposure_graph.edges` (`{edge}`), `defender.exposure_graph.excluded_labels` (`{label}`) | Nodes and edges use `twinned` with `node_label` or `edge_label`. Exclusions use `entity_type`. |

The reports cover up to 512 Windows workstations. Each has six applications. A minority still
have the older fictional viewer, with one canned bulletin and a failed application configuration
row. Only failed rows contribute to impact. The software gauge uses the exporter's empty string for
supported versions and the log omits that status. Device reports share the Defender machine ID and
name. The configuration mapper supplies only the platform. The software and bulletin rows also
carry the build.

The graph uses separate `node_id` and `DeviceInventoryId` values. A device node carries
`aad_device_id` only when the roster supplies it. The [sample edge][edges] connects an application
to its own principal by graph node IDs. The principal's `AadObjectId` wraps the tenant and principal
object IDs. Its `app_id` matches the application node's `AadApplicationId`. All labels remain below
the 10,000-row threshold, so both exclusion counts are measured zeros.

The OAuth report covers up to 16 local applications. Its `oauth_app_id` and `service_principal_id`
use distinct inventory keys. Join directory objects through the graph. Consent counts sum across
apps and can count the same user more than once. List attributes use comma-separated strings and
booleans use the strings `true` and `false`.

## Catalogue gaps

Four emitted events remain pending because the catalogue combines optional keys across row types.
The offline coverage check verifies their exact missing keys.

- [`defender.exposure_graph_node`][twins] projects only devices, local applications and principals.
  The [node samples][nodes] include other entity types with account, model, hierarchy, agent and
  recommendation fields. The office lacks those facts, publisher details, risk flags and hybrid
  join evidence. The device sample omits raw `os_version`.
- [`defender.exposure_graph_edge`][twins] has no rights, logon, token, local administrator or
  permission fields on the selected application-to-principal relationship.
- [`defender.oauth_app`][oauth] omits verified publisher ID and name for unverified local apps.
- [`defender.vulnerability`][bulletin] omits `cvss_vector` and `recommended_security_update`.
  The fictional bulletin supplies only fixed scores, a publication date and identifying fields.

[software]: https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/softwareinventory/softwareinventory.go
[config]: https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/secureconfig/secureconfig.go
[bulletin]: https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/vulnerabilities/vulnerabilities.go
[oauth]: https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/oauthapps/oauthapps.go
[graph]: https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/exposuregraph/exposuregraph.go
[twins]: https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/exposuregraph/twins.go
[nodes]: https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/exposuregraph/testdata/node_samples.json
[edges]: https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/exposuregraph/testdata/edge_samples.json

# graph2otel Teams network and device configuration [slug: graph2otel-teams-network]

The `teams_network` family models configuration snapshots, not change events. It repeats the applicable INFO twins on every hourly poll, including unchanged configurations. The pinned collectors do not set an independent source timestamp, so the OTLP observation time is the poll time. The records use the `teams` event domain, the native event name, the graph2otel scope, and the `tenant_id` and `ingest_transport="teams_admin"` record attributes.

| Native event | Body prefix | Identity and joins |
| --- | --- | --- |
| `teams.network_region` | `network region ` | One country-level region per country in the tenant world. Its central site is the first declared site in that country. |
| `teams.network_site` | `network site ` | `network_site_identity` is the shared world site name; `network_site_network_region_id` links to the region. The pinned twin does not export coordinates. Call-stream site-map coordinates come from the same world site, not from a second topology. |
| `teams.network_subnet` | `network subnet ` | The body is suffixed by the CIDR. `network_subnet_identity` and `network_subnet_subnet_id` carry the bare network address. `network_subnet_cidr` and integer `network_subnet_mask_bits` retain the prefix. The Teams site and synthetic CSV site both refer to the same world site name used by call-record matching. |
| `teams.pstn_gateway` | `PSTN gateway ` | Identity and FQDN both come from the shared world trunk FQDN, which is the Direct Routing join. Gateway site is resolved from that trunk's site binding. |
| `teams.sip_devices_configuration` | `SIP devices configuration ` | One `Global` host setting with `sip_devices_bulk_sign_in="Disabled"`. |
| `teams.ip_phone_policy` | `IP phone policy ` | The built-in `Global` host policy and, for multi-site tenants, a tenant-managed lobby phone policy. `UserSignIn`, `CommonAreaPhoneSignIn` and `EnabledUserOverride` are case-sensitive values. Home screen, search and better-together settings are strings; hot-desking enablement is a `"true"` or `"false"` string, and idle timeout is an integer in minutes. |

The shared world represents a complete sites CSV, so every modelled subnet is `covered`. The observable coverage gauge still exposes zero counts for `uncovered` and `no_csv`. The gateway gauge exposes only present enablement categories; the baseline models enabled trunks. Both gauges export their last snapshot values between topology polls.

Opt-in [collector health](graph2otel-selfobs-collectors.md) reports one completion per owning collector after its due snapshot is projected, not per gauge export. A tenant with no trunks still completes a valid empty gateway poll; the other collectors report their own results. These snapshots carry no window watermark. For this small admin fixture, elapsed time assumes one second per list request and decode, including empty lists. This is a modelling assumption, not a measured service latency. All three polls finish on the current simulation tick.

Twins use `config_hash_version=1` and `config_sha256`. The hash covers each configuration's sorted attributes, not transport or tenant stamps, and not derived CSV reconciliation. Optional settings that are not configured are omitted. In particular, an empty translation-rule list has a zero `_count` and no list value. The outbound Teams list keeps the source spelling `pstn_gateway_outbund_teams_number_translation_rules`; the hash uses the string list, while the log carries comma-joined text. A multi-office region configures location-based routing, policy names and a fictional address at its central site. Standalone and branch sites leave those options unset. Secondary gateways reuse the first trunk in their country as proxy where present; only the modelled GB and DE profiles use the pinned European relay override `EUR1`.

```yaml signals
family: graph2otel-teams-network-coverage
scope: substrate
sink: otlp
labels:
  tenant_id: shared tenant
  coverage: [covered, uncovered, no_csv]
metrics:
  - {root: teams.network_subnet.csv_coverage, type: gauge, unit: "{subnet}", v: ok}
```

```yaml signals
family: graph2otel-teams-network-gateways
scope: substrate
sink: otlp
labels:
  tenant_id: shared tenant
  enabled: source enablement string
metrics:
  - {root: teams.pstn_gateway.count, type: gauge, unit: "{gateway}", v: ok}
```

## Provenance

Contract pinned to [graph2otel `752c2ae`](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3): the mappers and fixtures in [networktopology](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/networktopology), [pstngateways](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/pstngateways) and [sipdevicepolicy](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/teams/sipdevicepolicy). The [admin mapping helpers](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/teams/adminmap) define the hash; [telemetry](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry) defines the wire conversions and domain routing.

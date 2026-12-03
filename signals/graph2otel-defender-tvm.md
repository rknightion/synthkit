# Graph2otel Defender tvm [slug: graph2otel-defender-tvm]

The foundation stub registers `defender.software_inventory` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md).
It exposes only this collector's [expected interval](graph2otel-selfobs-collectors.md), not a successful
poll, an availability claim, or any of the product signal coverage for this family. Selecting
`defender_tvm` still uses that stub. The dormant `BuildWithFacts` adapter is for explicit fixture
composition only; it is not wired into the catalogue.

## Passive fixture projections

The scoped inventory comes from the pinned graph2otel mappers for
[installed software](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/softwareinventory/softwareinventory.go),
[exposure graph nodes](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/exposuregraph/twins.go), and
[OAuth app inventory](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/oauthapps/oauthapps.go).
The adapter projects only the supplied fictional device and application cohorts. The declared
intervals are not evidence of successful upstream polls. There are no provider requests, graph
edges, advisory records or configuration assessments in this slice.

- `defender.software` uses the roster's Defender machine ID and exact name. It does not emit an
  Entra registration ID. `defender.software.installs`, `defender.software.eos_devices` and
  `defender.software.products` have units `{install}`, `{device}` and `{product}`, respectively.
  They use `end_of_support_status` as a dimension; the empty string is the pinned supported
  bucket in gauges and is omitted from logs.
- `defender.exposure_graph_node` uses separate graph `node_id` and `DeviceInventoryId` keys. Only
  the device node can carry the roster's `aad_device_id`, and only when supplied. Registration
  is not evidence of hybrid join. The pinned [node samples](https://github.com/rknightion/graph2otel/blob/752c2ae/internal/collectors/defender/exposuregraph/testdata/node_samples.json)
  show raw `osVersion` on a VM, not on a `device` node. The endpoint node leaves `os_version`
  unasserted. Windows platform stays comparable across the projections; the software inventory
  retains its own build string. For applications, the principal's `AadObjectId` wraps the
  tenant and principal object ID; `app_id` and the app node's `AadApplicationId` use the shared
  logical app ID, not the registration object ID. `defender.exposure_graph.nodes` counts only
  projected nodes, in `{node}`, by `node_label` and `twinned`.
- `defender.oauth_app` models consent metadata, not granted access. Its `oauth_app_id` and
  `service_principal_id` are separate inventory keys, not aliases of either graph or directory
  keys. A shared display name is not a join key. `defender.oauth_app.apps` (`{app}`) groups by
  `privilege_level`, `app_status`, `app_origin` and `admin_consented`.
  `defender.oauth_app.consented_users` (`{user}`) sums per-app counts, not unique people;
  `defender.oauth_app.max_risk_score` (`{score}`) is a maximum. Both group by `privilege_level`.

The caller must supply the roster's tenant of origin and an application inventory from that same
world. The shared roster is a slice, not a tenant credential or a self-identifying record set.
Absent inventories do not result in replacement identities. High-cardinality identifiers stay on
logs; the common emitter, not the projection, owns resource attribution and observation time.

On the wire, list attributes (`entity_ids`, `entity_id_types`, `categories`, `permission_values`) are
one comma-joined string, and boolean attributes (`account_enabled`, `admin_consented`,
`is_verified_publisher`) are the strings `true` or `false`, following the pinned exporter.

Only the roster's Windows endpoints are projected. The shared roster declares no operating system;
the Intune families' census rule makes one cohort in five macOS, and those devices are omitted.

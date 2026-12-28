# Graph2otel Entra directory [slug: graph2otel-entra-directory]

Set `integrations.graph2otel.entra_directory.enabled` to `true` to emit native
OTLP directory snapshots. Each collector runs on the first tick and refreshes at
its own interval. A late tick takes the current snapshot once. The exporter
advertises each [expected interval](graph2otel-selfobs-collectors.md) on every
tick, including ticks with no due snapshot.

On each advancing metrics tick, the reader exports the latest gauge values
with the current timestamp. Each collector replaces its own snapshot on poll,
dropping series that have disappeared. Only a source poll emits log records.
See the [pinned gauge reader](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/emitter.go).

## Signal reference

The links point to the graph2otel collectors and mappers at
`752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`. Each package's
`testdata/signals.json` records the union of its attribute keys. Individual
points and records omit unavailable attributes. Every point and record carries
`tenant_id`. The resource has `service.name=graph2otel` and no
`service.instance.id`. The scope is `github.com/rknightion/graph2otel`.

All metrics are gauges, including names ending in `.total`. Logs carry the
event name, `ingest_transport=graph` and the resource attribute
`graph2otel.event_domain=entra`. Their observation time is the poll time.
The source leaves the event timestamp unset, even when the record describes
an earlier deletion, sign-in or sync error.

| Signal | Gauge unit or log severity | Collector and source | Poll |
| --- | --- | --- | --- |
| `entra.deleted_items.count` | `{object}` | [`entra.deleted_items`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/deleteditems/deleteditems.go) | 30 min |
| `entra.deleted_item` | Log, INFO | [`entra.deleted_items`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/deleteditems/deleteditems.go) | 30 min |
| `entra.devices.compliance.total` | `{device}` | [`entra.devices`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/devices/devices.go) | 15 min |
| `entra.devices.managed.total` | `{device}` | [`entra.devices`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/devices/devices.go) | 15 min |
| `entra.devices.os.total` | `{device}` | [`entra.devices`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/devices/devices.go) | 15 min |
| `entra.devices.stale.total` | `{device}` | [`entra.devices`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/devices/devices.go) | 15 min |
| `entra.devices.total` | `{device}` | [`entra.devices`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/devices/devices.go) | 15 min |
| `entra.directory.objects.total` | `{object}` | [`entra.directory_counts`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/directorycounts/directorycounts.go) | 5 min |
| `entra.domains.federated.total` | `{domain}` | [`entra.domains`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/domains/domains.go) | 15 min |
| `entra.domains.total` | `{domain}` | [`entra.domains`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/domains/domains.go) | 15 min |
| `entra.domain` | Log, INFO | [`entra.domains`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/domains/domains.go) | 15 min |
| `entra.groups.role_assignable.total` | `{group}` | [`entra.groups`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/groups/groups.go) | 5 min |
| `entra.groups.total` | `{group}` | [`entra.groups`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/groups/groups.go) | 5 min |
| `entra.license.capability_status` | `{sku}` | [`entra.licensing`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/licensing/licensing.go) | 15 min |
| `entra.license.consumed` | `{unit}` | [`entra.licensing`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/licensing/licensing.go) | 15 min |
| `entra.license.enabled` | `{unit}` | [`entra.licensing`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/licensing/licensing.go) | 15 min |
| `entra.license.groups_with_errors.total` | `{group}` | [`entra.licensing`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/licensing/licensing.go) | 15 min |
| `entra.license.units` | `{unit}` | [`entra.licensing`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/licensing/licensing.go) | 15 min |
| `entra.license_group_error` | Log, WARN | [`entra.licensing`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/licensing/licensing.go) | 15 min |
| `entra.mfa.registration.admin_mfa_capable.total` | `{user}` | [`entra.mfa_registration`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/mfaregistration/mfaregistration.go) | 60 min |
| `entra.mfa.registration.methods.total` | `{user}` | [`entra.mfa_registration`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/mfaregistration/mfaregistration.go) | 60 min |
| `entra.mfa.registration.users.total` | `{user}` | [`entra.mfa_registration`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/mfaregistration/mfaregistration.go) | 60 min |
| `entra.user_registration` | Log, INFO or WARN | [`entra.mfa_registration`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/mfaregistration/mfaregistration.go) | 60 min |
| `entra.directory.sync.last_sync_age_seconds` | `s` | [`entra.organization`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/organization/organization.go) | 15 min |
| `entra.organization.age_days` | `d` | [`entra.organization`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/organization/organization.go) | 15 min |
| `entra.organization.info` | `1` | [`entra.organization`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/organization/organization.go) | 15 min |
| `entra.organization.on_premises_sync_enabled` | `1` | [`entra.organization`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/organization/organization.go) | 15 min |
| `entra.organization.verified_domains.total` | `{domain}` | [`entra.organization`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/organization/organization.go) | 15 min |
| `entra.privileged_groups.accessible` | `1` | [`entra.privileged_groups`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/privilegedgroups/privilegedgroups.go) | 5 min |
| `entra.privileged_groups.members.total` | `{member}` | [`entra.privileged_groups`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/privilegedgroups/privilegedgroups.go) | 5 min |
| `entra.privileged_group` | Log, INFO or WARN | [`entra.privileged_groups`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/privilegedgroups/privilegedgroups.go) | 5 min |
| `entra.app.credential.signin.stale.total` | `{credential}` | [`entra.signin_activity`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/signinactivity/signinactivity.go) | 60 min |
| `entra.app.signin.summary.total` | `{signin}` | [`entra.signin_activity`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/signinactivity/signinactivity.go) | 60 min |
| `entra.serviceprincipal.signin.stale.total` | `{service_principal}` | [`entra.signin_activity`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/signinactivity/signinactivity.go) | 60 min |
| `entra.app_signin_activity` | Log, INFO or WARN | [`entra.signin_activity`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/signinactivity/signinactivity.go) | 60 min |
| `entra.directory.sync.errors.total` | `{object}` | [`entra.syncerrors`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/syncerrors/syncerrors.go) | 360 min |
| `entra.directory_sync_error` | Log, WARN | [`entra.syncerrors`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/syncerrors/syncerrors.go) | 360 min |
| `entra.users.population` | `{user}` | [`entra.users`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/users/users.go) | 15 min |
| `entra.users.stale.total` | `{user}` | [`entra.users`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/users/users.go) | 15 min |
| `entra.users.total` | `{user}` | [`entra.users`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/users/users.go) | 15 min |

## Reading the snapshots

- Sum one axis at a time for `entra.users.total` and `entra.groups.total`.
  Use `entra.users.population` for the joint user type and account state.
  Registration logs cover enabled users only. One user can register several
  methods. Consumed licences follow enabled members.
- Cloud-only tenants omit the last sync age and provisioning sweep. A hybrid
  sweep with no errors reports zero. An inaccessible privileged group reports
  accessibility without a member count. An empty recycle bin has no count rows.
- The directory census includes the agent blueprint and the resource's local
  service principal. Activity samples ordinary application pairs. The synthetic
  credential report joins application and registration IDs to those pairs.
  Its rows share the event name with principal rows and carry `key_id`.
  A successful empty report has zeroes at both thresholds. A caller supplying
  only an application census without the report gets no credential gauge.
- Staleness thresholds overlap. A principal inactive for more than 90 days also
  counts in the 30-day bucket. Never-used identities count in both. The sign-in
  summary covers seven days and refreshes hourly.

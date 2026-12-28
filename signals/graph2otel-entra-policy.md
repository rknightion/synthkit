# Graph2otel Entra policy [slug: graph2otel-entra-policy]

Enable `integrations.graph2otel.entra_policy.enabled` for a fictional tenant's
access and authentication policies. Named locations use the tenant's sites and
subnets. The pilot policy refers to a user from the first site when one exists.

Each collector takes a snapshot on the first tick and at the interval below.
A late tick collects once. A resume refreshes all eight collectors once and
keeps their original schedules. Each poll emits its inventory logs and reports
one successful [collector run](graph2otel-selfobs-collectors.md). The
[metric reader](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/provider.go)
observes the latest gauges every 60 seconds without repeating logs or counting
another poll.

## Signal reference

Sources link to graph2otel at `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`.
Each package's `testdata/signals.json` lists its attribute keys. All metrics
are gauges, including totals. Points and records carry `tenant_id` under
`service.name=graph2otel` and scope `github.com/rknightion/graph2otel`.
Logs use `graph2otel.event_domain=entra` and `ingest_transport=graph`.
They have a poll observation time and no source event time.

| Signal | Gauge unit or log severity | Collector and source | Poll |
| --- | --- | --- | --- |
| `entra.agreements.acceptances.total` | `{acceptance}` | [`entra.agreements`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/agreements/agreements.go) | 15 min |
| `entra.agreements.total` | `{agreement}` | [`entra.agreements`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/agreements/agreements.go) | 15 min |
| `entra.auth_methods_policy.legacy_enabled.total` | `{method}` | [`entra.auth_methods_policy`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/authmethodspolicy/authmethodspolicy.go) | 15 min |
| `entra.auth_methods_policy.method.enabled` | `1` | [`entra.auth_methods_policy`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/authmethodspolicy/authmethodspolicy.go) | 15 min |
| `entra.auth_method_configuration` | Log, INFO | [`entra.auth_methods_policy`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/authmethodspolicy/authmethodspolicy.go) | 15 min |
| `entra.auth_methods_policy` | Log, INFO | [`entra.auth_methods_policy`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/authmethodspolicy/authmethodspolicy.go) | 15 min |
| `entra.auth_strength.policies` | `{policy}` | [`entra.auth_strength`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/authstrength/authstrength.go) | 15 min |
| `entra.auth_strength_policy` | Log, INFO | [`entra.auth_strength`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/authstrength/authstrength.go) | 15 min |
| `entra.ca.policies.total` | `{policy}` | [`entra.conditional_access`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/conditionalaccess/conditionalaccess.go) | 15 min |
| `entra.named_locations.total` | `{location}` | [`entra.conditional_access`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/conditionalaccess/conditionalaccess.go) | 15 min |
| `entra.conditional_access_policy` | Log, INFO | [`entra.conditional_access`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/conditionalaccess/conditionalaccess.go) | 15 min |
| `entra.named_location` | Log, INFO | [`entra.conditional_access`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/conditionalaccess/conditionalaccess.go) | 15 min |
| `entra.cross_tenant_access.access` | `1` | [`entra.cross_tenant_access`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/crosstenantaccess/crosstenantaccess.go) | 15 min |
| `entra.cross_tenant_access.automatic_user_consent` | `1` | [`entra.cross_tenant_access`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/crosstenantaccess/crosstenantaccess.go) | 15 min |
| `entra.cross_tenant_access.inbound_trust` | `1` | [`entra.cross_tenant_access`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/crosstenantaccess/crosstenantaccess.go) | 15 min |
| `entra.cross_tenant_access.partners.total` | `{partner}` | [`entra.cross_tenant_access`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/crosstenantaccess/crosstenantaccess.go) | 15 min |
| `entra.cross_tenant_access_default` | Log, INFO | [`entra.cross_tenant_access`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/crosstenantaccess/crosstenantaccess.go) | 15 min |
| `entra.cross_tenant_access_policy` | Log, INFO | [`entra.cross_tenant_access`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/crosstenantaccess/crosstenantaccess.go) | 15 min |
| `entra.gsa.filtering_policies` | `{policy}` | [`entra.gsa`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/gsa/gsa.go) | 6 h |
| `entra.gsa.forwarding_profiles` | `{profile}` | [`entra.gsa`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/gsa/gsa.go) | 6 h |
| `entra.gsa.onboarding_status` | `1` | [`entra.gsa`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/gsa/gsa.go) | 6 h |
| `entra.gsa.packet_tagging_enabled` | `{setting}` | [`entra.gsa`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/gsa/gsa.go) | 6 h |
| `entra.gsa.remote_networks` | `{network}` | [`entra.gsa`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/gsa/gsa.go) | 6 h |
| `entra.gsa.signaling_enabled` | `{setting}` | [`entra.gsa`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/gsa/gsa.go) | 6 h |
| `entra.gsa_filtering_policy` | Log, INFO | [`entra.gsa`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/gsa/gsa.go) | 6 h |
| `entra.gsa_forwarding_profile` | Log, INFO | [`entra.gsa`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/gsa/gsa.go) | 6 h |
| `entra.related_tenants.b2b_registered_users` | `{user}` | [`entra.related_tenants`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/relatedtenants/relatedtenants.go) | 6 h |
| `entra.related_tenants.b2b_signin_users` | `{user}` | [`entra.related_tenants`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/relatedtenants/relatedtenants.go) | 6 h |
| `entra.related_tenants.can_receive_invitations` | `{setting}` | [`entra.related_tenants`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/relatedtenants/relatedtenants.go) | 6 h |
| `entra.related_tenants.discovery_enabled` | `{setting}` | [`entra.related_tenants`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/relatedtenants/relatedtenants.go) | 6 h |
| `entra.related_tenants.multi_tenant_applications` | `{application}` | [`entra.related_tenants`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/relatedtenants/relatedtenants.go) | 6 h |
| `entra.related_tenants.total` | `{tenant}` | [`entra.related_tenants`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/relatedtenants/relatedtenants.go) | 6 h |
| `entra.related_tenants.with_metrics` | `{tenant}` | [`entra.related_tenants`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/relatedtenants/relatedtenants.go) | 6 h |
| `entra.related_tenant` | Log, INFO | [`entra.related_tenants`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/relatedtenants/relatedtenants.go) | 6 h |
| `entra.tenant_policy.scoped_policies` | `{policy}` | [`entra.tenant_policy`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/tenantpolicy/tenantpolicy.go) | 6 h |
| `entra.tenant_policy.setting` | `{setting}` | [`entra.tenant_policy`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/tenantpolicy/tenantpolicy.go) | 6 h |
| `entra.tenant_policy` | Log, INFO | [`entra.tenant_policy`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/tenantpolicy/tenantpolicy.go) | 6 h |

## Related tenants

The tenant has one partner for a single site and two for multiple sites.
Discovery is enabled and invitations are disabled. Only the first partner
supplies activity data. The second partner contributes to the external tenant
count and has a log record without activity attributes.

The total includes both infrastructure buckets. The coverage gauge counts
partners by measurement kind, including zero for billing. Registration, sign-in
and application gauges each have inbound and outbound totals. Their values
come from the same measured partner as the corresponding log attributes.

## Catalogue fields still pending

The tenant emits all three logs below. Their catalogue entries remain pending
because the pinned mappers omit fields that the tenant has no values for.

- `entra.auth_method_configuration` has no excluded targets. In
  [authmethodspolicy.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/authmethodspolicy/authmethodspolicy.go),
  `configTwin` calls `setTargetIDs`. An empty target list omits
  `exclude_target_ids`, `exclude_target_count` and `exclude_targets_truncated` together.
- `entra.conditional_access_policy` covers users and office locations. The policies
  have no exclusions, role assignments or source template. In
  [conditionalaccess.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/conditionalaccess/conditionalaccess.go),
  `setCappedStrs` omits the empty lists `exclude_users`, `exclude_groups`,
  `exclude_locations`, `exclude_roles` and `include_roles`. The mapper also
  omits `template_id` when the template ID is empty.
- `entra.tenant_policy` reports the guest invitation policy without a guest role
  identifier. In
  [tenantpolicy.go](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/tenantpolicy/tenantpolicy.go),
  `applyAuthorizationPolicy` passes the source ID to
  [`SetStr`](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/attrs_helpers.go),
  which omits `guest_user_role_id` when the ID is empty.

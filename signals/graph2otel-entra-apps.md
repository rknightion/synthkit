# Graph2otel Entra apps [slug: graph2otel-entra-apps]

Set `integrations.graph2otel.entra_apps.enabled` to `true` to collect application
snapshots. The four Graph collectors run on the first tick and refresh at the
intervals below. A late tick takes one current snapshot. Only a source poll
produces log records and refreshes gauge values. Each advancing metrics tick
publishes the latest values with the current observation time, following the
[graph2otel gauge reader](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/emitter.go).
Each tick also publishes the [expected intervals](graph2otel-selfobs-collectors.md).

The source links point to graph2otel at `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`.
Each collector's `testdata/signals.json` lists the union of attribute keys.
All metrics are gauges, including names ending in `.total`. Every point and
record carries `tenant_id`. Logs carry `ingest_transport=graph` and use the
`graph2otel.event_domain=entra` resource. The observation time is the poll
time. These inventory records leave the source event timestamp unset.

| Signal | Gauge unit or log severity | Collector and source | Poll |
| --- | --- | --- | --- |
| `entra.application.ownership` | `{application}` | [`entra.app_ownership`][ownership] | 6 h |
| `entra.service_principal.ownership` | `{service_principal}` | [`entra.app_ownership`][ownership] | 6 h |
| `entra.application.federated_credentials` | `{credential}` | [`entra.app_ownership`][ownership] | 6 h |
| `entra.application` | INFO or WARN | [`entra.app_ownership`][ownership] | 6 h |
| `entra.service_principal` | INFO or WARN | [`entra.app_ownership`][ownership] | 6 h |
| `entra.federated_identity_credential` | WARN | [`entra.app_ownership`][ownership] | 6 h |
| `entra.credentials.expiring.total` | `{credential}` | [`entra.credential_expiry`][expiry] | 15 min |
| `entra.app_credential` | INFO or WARN | [`entra.credential_expiry`][expiry] | 15 min |
| `entra.agent_governance.blueprints.total` | `{blueprint}` | [`entra.agent_governance`][agents] | 15 min |
| `entra.agent_governance.blueprint_principals` | `{principal}` | [`entra.agent_governance`][agents] | 15 min |
| `entra.agent_governance.agents` | `{agent}` | [`entra.agent_governance`][agents] | 15 min |
| `entra.agent_governance.agents.without_owner` | `{agent}` | [`entra.agent_governance`][agents] | 15 min |
| `entra.agent_governance.agents.without_sponsor` | `{agent}` | [`entra.agent_governance`][agents] | 15 min |
| `entra.agent_blueprint` | INFO | [`entra.agent_governance`][agents] | 15 min |
| `entra.agent_blueprint_principal` | INFO | [`entra.agent_governance`][agents] | 15 min |
| `entra.agent_identity` | INFO or WARN | [`entra.agent_governance`][agents] | 15 min |
| `entra.consent.grants.total` | `{grant}` | [`entra.consent`][consent] | 15 min |
| `entra.consent_grant` | WARN | [`entra.consent`][consent] | 15 min |

[ownership]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/appownership/appownership.go
[expiry]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/credentialexpiry/credentialexpiry.go
[agents]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/agentgovernance/agentgovernance.go
[consent]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/entra/consent/consent.go

## Reading the snapshots

The [directory](graph2otel-entra-directory.md) and application collectors share
the registration and service principal census. The workflow app provisions
the assistant blueprint and agent identities. An ownerless pilot has an
explicit zero owner count and omits `owner_ids`. Credential expiry buckets
change as the clock advances. Only certificate rows carry a synthetic public
`custom_key_identifier`.

The consent gauge includes all four combinations of `consent_type`
(`delegated`, `application`) and `privilege` (`privileged`, `standard`), including
zero counts. Only privileged grants have log records. The workflow's delegated
grant joins the operator's user ID to the client's service principal object ID.
Its application grant uses that object ID as `principal_id`. Both reference
the same resource service principal through `resource_id`.

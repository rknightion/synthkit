# Graph2otel Exchange config [slug: graph2otel-exchange-config]

The stock Graph2otel blueprints select `graph2otel.exchange_config.enabled`. Custom blueprints
select it explicitly for Exchange Online configuration snapshots from their admitted fictional tenant.
Each scheduled read reports a [collector completion](graph2otel-selfobs-collectors.md) at the
observation tick, with one second modelled per logical snapshot. An empty directory produces
an `empty` result for the mailbox census, audit bypass, inbox rules, delegation and usage.
Other collectors have standing configuration rows. Snapshots have no window watermark.
Switching the area back on shows the current snapshots without adding a poll.

## Inventory projection

The [child projector](../internal/construct/graph2otel/exchange-config) models accepted domains,
DKIM configuration, audit settings, connector inventory,
organisation settings and the Exchange Online mailbox census. Its
[descriptor fixture](../internal/construct/graph2otel/exchange-config/testdata/pinned-inventory-schema.json)
comes from the corresponding [pinned collector mappers and signal fixtures](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365).
It groups gauges by bounded attributes and puts mailbox identities only in records, using the same
synthetic directory roster. Inventory records have no source event timestamp. The enclosing exporter
sets observation time; a mailbox creation date is an attribute, not the record clock.

Configuration logs repeat hourly. Inbox rules, delegation and usage logs repeat every six hours.
Only usage uses the `graph` transport. The other collectors use `exchange_online`.
Gauges follow the
[pinned exporter's default 60-second metric reader](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/provider.go),
which observes the last published gauge set even between polls. Synthkit observes its standing
fictional values at the first tick and at most once per reader window thereafter, using the
current tick as the point time. Missed windows are not replayed. An intermediate observation
neither polls Exchange nor emits log twins or claims a poll result.

One tenant-bound [fictional configuration history](../internal/construct/graph2otel/exchange-config/history.go)
supplies matching Exchange source rows independently of the sampling clock. Missing properties stay absent:
current posture does not prove a past opt-in, validation, key check or creation date. Connector
certificate names belong to inbound rows; validation recipients and timestamps belong to outbound
rows. Quotas and dates are kept as source strings, and validation recipients are comma-joined.
These details do not change gauge values, create rows or imply audit activity.

A known empty roster has no census buckets or mailbox records. The pinned mailbox mapper still
reports zero for its fixed setting buckets. Quotas are standing configuration, not inferred usage.

## Policies and mailbox reports

The migration account has an audit bypass association. Only enabled associations produce a
warning log. The default connection filter reports its full list lengths even when the log
shows only the first 100 entries and sets `arrays_truncated`. Recipient limits describe the
default outbound policy. The wildcard remote domain blocks automatic forwarding. One
transport rule marks external mail. Two disabled rules would divert mail if activated.

The [mailbox enumerator](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/exofanout/exofanout.go)
sorts primary SMTP addresses before the [default limit](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/config/exopermailbox.go)
of 250 mailboxes. Compare `mailboxes_covered` with `mailboxes_total` for both inbox rules and
delegation. Implicit self permissions contribute to the assignment gauge alone. A deputy
receives separate FullAccess and SendAs records. SendAs has unknown inheritance.

The fictional usage report covers the entire census and exposes names. Its storage total
and quota buckets agree with the detail rows. Creation dates, archive state and byte quotas
match the mailbox inventory. Last activity is a report date. Inactivity measures fractional
days since that date at the last report poll. No projection sends mail or changes settings.

## Signal sources

Each row links to the graph2otel mapper at `752c2ae`. Its `testdata/signals.json` records
the gauge descriptors and the union of log attributes.

| Mapper | Native gauges | Log event |
| --- | --- | --- |
| [exchangeaccepteddomains](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangeaccepteddomains) | `m365.exchange.accepted_domains` | `m365.exchange_accepted_domain` |
| [exchangeauditbypass](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangeauditbypass) | `m365.exchange.audit_bypass.enabled_count`, `m365.exchange.audit_bypass.examined` | `m365.exchange_audit_bypass` |
| [exchangeauditconfig](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangeauditconfig) | `m365.exchange.audit_config.enabled` | `m365.exchange_audit_config` |
| [exchangeconnectionfilter](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangeconnectionfilter) | `m365.exchange.connection_filter.ip_allow_list_length`, `m365.exchange.connection_filter.ip_block_list_length`, `m365.exchange.connection_filter.policies` | `m365.exchange_connection_filter_policy` |
| [exchangeconnectors](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangeconnectors) | `m365.exchange.connectors`, `m365.exchange.connectors.without_tls` | `m365.exchange_connector` |
| [exchangedkim](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangedkim) | `m365.exchange.dkim.signing` | `m365.exchange_dkim_config` |
| [exchangemailboxes](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangemailboxes) | `m365.exchange.mailboxes`, `m365.exchange.mailboxes.setting_enabled` | `m365.exchange_mailbox` |
| [exchangeorgconfig](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangeorgconfig) | `m365.exchange.org_config.setting_enabled` | `m365.exchange_org_config` |
| [exchangeoutboundspam](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangeoutboundspam) | `m365.exchange.outbound_spam.policies`, `m365.exchange.outbound_spam.recipient_limit` | `m365.exchange_outbound_spam_policy` |
| [exchangeremotedomains](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangeremotedomains) | `m365.exchange.remote_domains` | `m365.exchange_remote_domain` |
| [exchangetransportrules](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/exchangetransportrules) | `m365.exchange.transport_rules`, `m365.exchange.transport_rules.redirecting` | `m365.exchange_transport_rule` |
| [inboxrules](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/inboxrules) | `m365.inbox_rules.mailboxes_covered`, `m365.inbox_rules.mailboxes_total`, `m365.inbox_rules.rules` | `m365.inbox_rule` |
| [mailboxdelegation](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/mailboxdelegation) | `m365.mailbox.delegation.assignments`, `m365.mailbox.delegation.mailboxes_covered`, `m365.mailbox.delegation.mailboxes_total` | `m365.mailbox_delegation` |
| [mailboxusage](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/mailboxusage) | `m365.mailbox_usage.quota_status.mailboxes`, `m365.mailbox_usage.storage_used_bytes` | `m365.mailbox_usage` |

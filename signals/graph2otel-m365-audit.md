# Graph2otel M365 audit [slug: graph2otel-m365-audit]

Set `m365_audit.enabled` to true to emit the `m365.audit` OTLP log. Choose one feed with
`m365_audit.transport`. Both feeds represent the same activity, so enabling both would duplicate events.

| Transport | Collector | Poll interval | Publication lag | Source at [graph2otel 752c2ae](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3) |
| --- | --- | --- | --- | --- |
| `audit_query` (default) | `m365.unified_audit` | 30 minutes | 1 hour | `internal/collectors/m365/unifiedaudit/unifiedaudit.go` |
| `o365_activity` | `m365.activity` | 10 minutes | 5 minutes | `internal/collectors/m365/activity/activity.go` and `recordtypes.go` in the same directory |

Each source window covers one interval and ends at the scheduled poll time minus the lag.
The record time is the action time. The shared exporter sets the `m365` event domain,
`tenant_id` and `ingest_transport`. Each INFO record carries a fresh `id`, the tenant user's
UPN in `user_id`, their directory ID in `user_key`, and `user_type` set to `Regular`.
The body reads `operation by user_id [service]`. The model uses the workload as the service.

| Workload | Operation | Record type | Result status | Feed |
| --- | --- | --- | --- | --- |
| SharePoint or OneDrive | `FileAccessed` | `SharePointFileOperation` | `Success` | Both |
| Exchange | `MailItemsAccessed` | `ExchangeItemAggregated` | Omitted | Both |
| MicrosoftTeams | `TeamsUserSignedOut` | `MicrosoftTeams` | `Successful` | Audit Query |

Activity also carries `organization_id`, `record_type_id` and `user_type_id`. The two collectors'
`testdata/signals.json` files describe a wider union of attributes. Meeting details, directory
changes and quarantine message references have no source in these ordinary user actions.
The catalogue entry and message pivots remain pending.

The [expected interval gauge](graph2otel-selfobs-collectors.md) repeats on every tick.
With collector health enabled, each completed window advances the watermark to the window end
and reports success if it contains events or an empty result otherwise. Repeated ticks within
a window contribute no further completion. The model allows five seconds for an Audit Query job
to reach its first status check (`internal/jobpipeline/jobpipeline.go`) and one second for a
small Activity read.

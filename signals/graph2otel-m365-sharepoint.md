# Graph2otel M365 SharePoint and OneDrive [slug: graph2otel-m365-sharepoint]

`integrations.graph2otel.m365_sharepoint.enabled` still registers only the hourly
`m365.sharepoint_settings` [expected interval](graph2otel-selfobs-collectors.md). The catalogue does not
call the prepared SharePoint settings or D7 storage projectors. They take typed facts and do not
fetch, schedule, or report poll outcomes. Upstream `m365.storage` runs every six hours. The
[M365 health family](graph2otel-m365-health.md) alone owns `m365.collaboration_activity`.

The source for each signal is graph2otel at `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`. Names below
are native OTLP, not Prometheus translations. Every gauge additionally carries `tenant_id`. Logs
use native EventName, the `m365` domain resource, `tenant_id` and `ingest_transport=graph`. Neither
source twin assigns an event timestamp. The observed time is collection time, and `last_activity_date`
is a report field, not a log timestamp.

| Native gauge | Unit | Other attributes | Pinned source |
|---|---|---|---|
| `m365.sharepoint.sharing` | `1` | `sharing_capability`, `sharing_domain_restriction_mode` | [Settings mapper][settings] |
| `m365.sharepoint.legacy_auth_enabled` | `1` | None | [Settings mapper][settings] |
| `m365.sharepoint.external_resharing_enabled` | `1` | None | [Settings mapper][settings] |
| `m365.sharepoint.unmanaged_sync_restricted` | `1` | None | [Settings mapper][settings] |
| `m365.sharepoint.idle_session_signout_enabled` | `1` | None | [Settings mapper][settings] |
| `m365.sharepoint.sharing_allowed_domains` | `{domain}` | None | [Settings mapper][settings] |
| `m365.sharepoint.sharing_blocked_domains` | `{domain}` | None | [Settings mapper][settings] |
| `m365.sharepoint.personal_site_storage_limit_mb` | `MB` | None | [Settings mapper][settings] |
| `m365.sharepoint.site_storage_limit_mb` | `MB` | None | [Settings mapper][settings] |
| `m365.sharepoint.deleted_user_retention_days` | `d` | None | [Settings mapper][settings] |
| `m365.storage.used_bytes` | `By` | `drive_type` | [Storage mapper][storage] |
| `m365.storage.total_bytes` | `By` | `drive_type` | [Storage mapper][storage] |
| `m365.storage.drives.total` | `{drive}` | `drive_type`, `quota_state` | [Storage mapper][storage] |

| Native log | Other attributes | Pinned source |
|---|---|---|
| `m365.sharepoint_settings` | `sharing_capability`, `sharing_domain_restriction_mode`, `legacy_auth_enabled`, `external_resharing_enabled`, `unmanaged_sync_restricted`, `idle_session_signout_enabled`; optional `sharing_allowed_domains`, `sharing_blocked_domains` | [Settings mapper][settings] |
| `m365.drive_storage` | `drive_type`, `quota_state`, `is_deleted`, `names_concealed`, `storage_used_bytes`, `storage_allocated_bytes`, `file_count`; `site_id`, `site_url`, `owner_display_name`, `owner_principal_name`, `last_activity_date`, `storage_remaining_bytes`, `active_file_count`, and SharePoint-only `root_web_template` when supplied or derivable | [Storage mapper][storage] |

The settings twin describes the sharing posture. It emits non-empty allow or block lists as
comma-joined strings, not arrays or metric labels. The posture and storage flags are string
`true`/`false`, while storage bytes and file counts are doubles, as in the pinned
[attribute helpers][helpers] and [OTLP emitter][emitter]. Settings describe a policy, not a drive
allocation. The passive projectors do not generate API-drift diagnostics.

`drive_type` is `sharepoint` or `onedrive`. Tenant used bytes come from a separate report and are not
inferred from detail rows. An absent report value produces no point; a measured zero stays zero.
For allocations, SharePoint takes the maximum across site rows, while OneDrive sums positive
personal quotas. No positive allocation means the tenant total is omitted. The detail row still
carries the source's numeric zero for missing allocation. Missing owner fields stay absent and
are not joined from the census. A missing active-file column is distinct from a measured zero. Quota counts carry the complete grid: `normal` below 75%, `nearing`
from 75%, `critical` from 90%, `exceeded` from 100%, and `unknown` without a positive allocation.
The twin shows used and allocated bytes in IEC units in its body, with INFO, WARN for `critical`, or
ERROR for `exceeded`. `storage_remaining_bytes` is floored at zero when allocation is known.

[settings]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/sharepointsettings/sharepointsettings.go
[storage]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/storage/storage.go
[helpers]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/attrs_helpers.go
[emitter]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/emitter.go

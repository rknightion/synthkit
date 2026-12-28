# Graph2otel M365 audit [slug: graph2otel-m365-audit]

Set `m365_audit.enabled` to true to emit the `m365.audit` OTLP log. Choose one feed with
`m365_audit.transport`. Both feeds represent the same activity, so enabling both would duplicate events.

| Transport | Collector | Poll interval | Publication lag | Source at [graph2otel 752c2ae](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3) |
| --- | --- | --- | --- | --- |
| `audit_query` (default) | `m365.unified_audit` | 30 minutes | 1 hour | `internal/collectors/m365/unifiedaudit/unifiedaudit.go` |
| `o365_activity` | `m365.activity` | 10 minutes | 5 minutes | `internal/collectors/m365/activity/activity.go` and `recordtypes.go` in the same directory |

Each source window covers one interval and ends at the scheduled poll time minus the lag.
The record time is the action time. The shared exporter sets the `m365` event domain,
`tenant_id` and `ingest_transport`. Each ordinary INFO record carries a fresh `id`, the tenant user's
UPN in `user_id`, their directory ID in `user_key`, and `user_type` set to `Regular`.
The body reads `operation by user_id [service]`. The model uses the workload as the service.

| Workload | Operation | Record type | Result status | Feed |
| --- | --- | --- | --- | --- |
| SharePoint or OneDrive | `FileAccessed` | `SharePointFileOperation` | `Success` | Both |
| Exchange | `MailItemsAccessed` | `ExchangeItemAggregated` | Omitted | Both |
| MicrosoftTeams | `TeamsUserSignedOut` | `MicrosoftTeams` | `Successful` | Audit Query |

## Event-specific fields

All records have `id`, `operation`, `record_type`, `service`, `workload`, `user_id`, `user_key`,
`user_type`, `ingest_transport` and `tenant_id`. Only operations with a reported outcome carry
`result_status`. Activity adds `organization_id`, `record_type_id` and `user_type_id`.
The Activity defaults cover Exchange and SharePoint, including OneDrive. Enable
`m365_audit.activity_general` for Teams or `m365_audit.activity_directory` for directory events.
These switches require `o365_activity`. The extra Activity records below carry `version`.

The model places one quarantine review and one project induction on the first Tuesday
of each month in the first office's time zone. The directory assignment, team enrolment
and tab setup belong to the morning. Teams publishes meeting and call details later in
the day. Their creation time drives the log timestamp. Their nested times describe when
people actually met.

| Feed and operation | Additional fields | Pinned mapper under `internal/collectors/m365/` |
| --- | --- | --- |
| Audit Query, `QuarantineReleaseMessage` | `network_message_id`, `release_to`, `request_type`, `result_status` | `unifiedaudit/unifiedaudit.go`, `unifiedaudit/unifiedaudit_test.go` |
| Activity directory, `Add app role assignment to service principal.` | `actor_ids`, `azure_ad_event_type`, `client_ip`, `extended_property_names`, `extended_property_values`, `modified_property_names`, `object_id`, `result_status` | `activity/activity.go`, `activity/activity_test.go` |
| Activity Teams, `MemberAdded` | `team_guid`, `team_name`, `teams_communication_type`, `teams_members_count`, `teams_members_json`, `teams_members_truncated` | `activity/teams.go` |
| Activity Teams, `TabAdded` | `team_guid`, `team_name`, `channel_guid`, `channel_name`, `teams_addon_id`, `teams_addon_name`, `teams_addon_type_id`, `teams_tab_type`, `teams_communication_type` | `activity/teams.go` |
| Activity Teams, `MeetingDetail` | `teams_communication_type`, `teams_communication_sub_type`, `teams_meeting_start_time`, `teams_meeting_end_time`, `teams_meeting_url`, `teams_modalities`, `teams_organizer_object_id`, `teams_organizer_organization_id`, `teams_provider_types`, `teams_rtmp_in_enabled`, `teams_users_invited_during_meeting`, `user_agent` | `activity/teams.go` |
| Activity Teams, `MeetingParticipantDetail` | `teams_meeting_detail_id`, `teams_organizer_object_id`, `teams_organizer_organization_id`, `teams_join_time`, `teams_leave_time`, `teams_joined_from_lobby`, `teams_device_id`, `teams_device_information`, `teams_attendees_count`, `teams_attendees_json`, `teams_attendees_truncated`, `user_agent` | `activity/teams.go` |
| Activity Teams, `CallParticipantDetail` | `call_id`, `teams_join_time`, `teams_leave_time`, `teams_participating_tenant_ids` | `activity/teams.go` |
| Activity Teams, `MessageReadReceiptReceived` | `teams_communication_type`, `teams_participating_tenant_ids`, `teams_has_foreign_tenant_users`, `teams_has_guest_users`, `teams_has_other_guest_users`, `teams_has_unauthenticated_users` | `activity/teams.go` |

The Teams shapes follow `activity/testdata/teams_audit_live.json`. The group has up to 64
directory users. Counts include everyone in the group. JSON previews stop at 50 rows or
8 KiB, and only a shortened preview carries its truncation flag. The pinned
`internal/telemetry/attrs_helpers.go` and `internal/telemetry/emitter.go` render these flags
and other Teams booleans as strings, and lists as comma-joined strings. `request_type`
is a double with the observed value 2. The release actor is `System release`. A fresh
mail episode supplies its network ID and a tenant mailbox supplies its destination.
A single audit record does not establish a join to another product or a dashboard result.

## Collector health

The [expected interval gauge](graph2otel-selfobs-collectors.md) repeats on every tick.
With collector health enabled, each completed window advances the watermark to the window end
and reports success if it contains events or an empty result otherwise. Repeated ticks within
a window contribute no further completion. The model allows five seconds for an Audit Query job
to reach its first status check (`internal/jobpipeline/jobpipeline.go`) and one second for a
small Activity read.

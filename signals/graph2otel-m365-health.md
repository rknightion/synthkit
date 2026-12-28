# graph2otel: Microsoft 365 health and collaboration

The `m365_health` family uses the shared graph2otel tenant. Its roster supplies the user IDs and UPNs for the collaboration reports; the family does not create parallel accounts. The service-health and message IDs identify fictional source records, not users or calls. All four event names use the `m365` event-domain resource and Graph transport. The family emits native OTLP gauges, not counters (even where a name ends in `.total`).

## Service health

`m365.service_health.status` (`1`) gives one point per `service`. `serviceOperational` is `0` and `serviceDegradation` is `4`. The model uses this subset of the upstream ladder. `m365.service_health.services.total` (`{service}`) groups overviews by `status`. `m365.service_health.issues.total` (`{issue}`) groups open and retained resolved issues by `classification`, `status`, `service` and string `is_resolved`. Issue IDs and titles are log attributes, not metric dimensions.

Every 15 minutes, an open issue can produce another `m365.service_health_issue` observation with the same ID. It has no native event timestamp; the envelope retains the poll observation time instead. The original start and last-modified dates are separate attributes. Open incidents are ERROR and advisories are WARN. A Teams closure is INFO and is emitted once after the family has observed the issue open, provided its source end time is no more than 165 hours old. Its event time is the source end time, not the final update's creation time. A cold poll does not replay historical closures.

`m365.service_health_post` describes a newly published update to an issue. It links through `issue_id` and uses the update's own creation time. The first poll records the newest visible post's creation time as an in-memory watermark without emitting posts. On later polls, a pause does not hide an unseen update within the 165-hour event horizon. The pin's 24-hour overlap is behind the previous post watermark, not the current poll time. The synthetic source exposes each immutable post from its creation time, so posts at or below the previous watermark have already been considered, including in the overlap. No late publication with an earlier timestamp is modelled. The body of the update is raw HTML in `description`; a body over 8,192 bytes is cut at a UTF-8 boundary and exposes `body_truncated` and `description_original_length`. Ordinary synthetic updates are short. Any final update already visible at closure also appears on the closure record.

The Teams health schedule is tenant-phased and models one hours-long issue roughly monthly, not a constant stream of incidents. In-memory poll history does not provide upstream's persisted restart recovery.

## Message centre

At the one-hour collection cadence, `m365.service_message` repeats each still-active notice. The observation time is the poll time, with the notice's dates held separately as attributes. `services` is a single OTLP string, not an array: the pinned exporter joins non-empty service lists with commas and omits the attribute for an empty list. Synthetic notices name only Microsoft Teams. `is_major_change` and `has_attachments` are strings (`"true"` or `"false"`), not OTLP booleans. Major changes are WARN and other notices are INFO. An action deadline appears only when the model supplies one. `m365.service_messages.total` (`{message}`) counts the same active notices by `category` and `severity`. The family includes a small set of Teams change notices rather than modelling the whole message-centre estate. The pinned exporter registers this collector in its Graph profile, not in its Teams-only profile; synthkit includes it here for the Teams message-centre panel.

## Collaboration reports

Each six-hour poll emits the current D7 snapshot with `m365.collaboration_activity_user` INFO records. The report date changes daily and trails the collection date by about two days. Repeated polls of the same source report repeat its values. The native event time is unset, and the report dates are strings on the record. A never-active row has no `last_activity_date`; unsupported fields are omitted.

Teams rows carry `user_id`, `user_principal_name` and counts of team chats, private chats, calls, meetings organised and meetings attended. The Teams dashboard lists file-sharing columns, but only SharePoint and OneDrive supply file actions. Only SharePoint supplies page visits.

| Snapshot gauge | Unit | Attributes |
| --- | --- | --- |
| `m365.collaboration_activity.users` | `{user}` | `workload`, `activity_state` |
| `m365.collaboration_activity.actions` | `{action}` | `workload`, `action` |
| `m365.collaboration_activity.users.deleted` | `{user}` | `workload` |
| `m365.collaboration_activity.shared_externally` | `{file}` | `workload` |

The external sharing gauge has no Teams point. The shared roster models current users, so the reports measure zero deleted rows.

## Collector health

When [collector self-observability](./graph2otel-selfobs-collectors.md) is enabled, each due snapshot or report run reports its completion once, after its source work finishes. A poll with modeled source rows succeeds even if there are no new issue logs; a report with no source rows completes empty. The three collaboration reports belong to one run. Modeled operation duration is independent of the poll interval and of how often the latest gauges are exported. The report date and service-health timeline history are not durable collector-window checkpoints, so none of these collectors emits a watermark.

## Provenance

Pinned graph2otel commit `752c2aeca0c2d70e1e5f5db4b9557771e77f1df3`:

- [Service-health snapshot and post mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/servicehealth/servicehealth.go) and [Teams closure lifecycle](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/servicehealth/lifecycle.go).
- [Event horizon](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/telemetry/horizon.go) applies to the original event time, never a replacement poll timestamp.
- [Message-centre snapshot mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/servicemessage/servicemessage.go).
- [Collaboration report mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/collaborationactivity/collaborationactivity.go) and its [report fixtures](https://github.com/rknightion/graph2otel/tree/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/collaborationactivity/testdata). No fixture identities are reused.

# Graph2otel Exchange trace [slug: graph2otel-exchange-trace]

Set `integrations.graph2otel.exchange_trace.enabled` to `true` to model the high-volume
[Get-MessageTraceV2 collector][collector]. The default is off. The collector registers as
`m365.message_trace` on `exchange_online` with a [600-second interval](graph2otel-selfobs-collectors.md).

## Signals

| Native signal | Kind and unit | Dimensions or detail | Pinned source |
| --- | --- | --- | --- |
| `m365.message_trace.messages` | Cumulative monotonic sum, `{message}` | Deliveries by `tenant_id` and `status` | [emitVolume][collector] |
| `m365.message_trace.bytes` | Cumulative monotonic sum, `By` | Message sizes by `tenant_id` and `status` | [emitVolume][collector] |
| `m365.message_trace` | Log in the `m365` domain | One record per recipient after trace ID deduplication | [mapRecord, logTwin and severityFor][collector] |

Each log carries `tenant_id`, `ingest_transport`, `message_trace_id`, `internet_message_id`,
`sender_address`, `recipient_address`, `received_time`, `status`, numeric `size`, `subject` and
`from_ip`. Only outbound deliveries include `to_ip`. The [source fixtures][fixtures] show the
union of these fields. The body uses `mail <sender> -> <recipient>: <status>`. A `Failed`
delivery has WARN severity. A `Delivered` record has INFO severity.

Every ten minutes the projection reads the preceding ten-minute window ending 15 minutes
before the poll. The lower boundary is exclusive. The record time is the parsed
`received_time`, and the observation time is the collection tick. The projection remembers
trace IDs for the 30-minute overlap. Quiet polls and intermediate ticks repeat known
counter values without replaying logs. Before the first delivery there are no product counters.

## Synthetic mail assumptions

The office receives about three short messages per active desk per hour on weekdays. The
model uses the first site's time zone and windows ending from 08:00 up to 18:00. Each poll
samples up to 100 desks across the directory. Sizes range from 2 KiB to just under 32 KiB.
Roughly one delivery in 100 fails. These are workload assumptions for a busy office. The
[pinned collector][collector] reports about nine records per mailbox per day in a small tenant.

External messages arrive at tenant mailboxes. With multiple users, about half the messages
come from a colleague through an outbound relay to a remote mailbox. Each delivery uses a
fresh synthetic episode. Its `internet_message_id` can identify the message across projections
that share the episode. The `message_trace_id` identifies a recipient's trace only.
The [Defender Office projection](graph2otel-defender-office.md) uses a separate network ID.

[collector]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/messagetrace/messagetrace.go
[fixtures]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/messagetrace/testdata/signals.json

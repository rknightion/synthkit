# Graph2otel Defender office [slug: graph2otel-defender-office]

The foundation stub registers `defender.quarantine` using the pinned [collector registry](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/docs/collectors.md).
It exposes only this collector's [expected interval](graph2otel-selfobs-collectors.md), not a successful
poll, an availability claim, or any of the product signal coverage for this family.

## Passive mail identity projection

The Office leaf can project an explicitly prepared batch of synthetic observations. The catalogue
still uses the interval stub, even when Office is enabled. The passive projection accepts no mail
body, subject, link value or trace context. It does not generate mail, change quarantine state or
start another poll. It covers only the latest due window at the startup-relative Office cadence;
an empty batch does not fall back to generated data. Teams, allow/block and policy observations
are outside this projection.

[EmailEvents], [EmailPostDeliveryEvents] and [quarantine] have independent Internet and network
message keys. [EmailAttachmentInfo] and [EmailUrlInfo] only have the network key. An EmailUrlInfo
observation can carry that key without carrying a link or implying a recipient. No Office row uses
the Exchange `message_trace_id`. Supply the same synthetic episode only when the source relationship
is known; never find an episode by address or time. Before projecting either key for EmailEvents or
EmailAttachmentInfo, the supplied `recipient_email_address` must exactly match a recipient of that
episode. A missing or conflicting recipient rejects the batch. Absent source keys remain absent even
when the episode is known.

Quarantine gets its network key from the segment before the first backslash in the source
`Identity`. No separator or an empty prefix means there is no network key; this does not erase the
held observation or its stock count, even without a known episode. A non-empty prefix must match
the supplied episode. The compound identity never leaves the projection. Held rows retain the
supplied receive time separately from the snapshot time. The `defender.quarantine.held_messages.total`
gauge counts those rows by their present native dimensions, `quarantine_type`, `direction` and
`entity_type`.

[EmailEvents]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/email/email.go
[EmailPostDeliveryEvents]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/emailpostdelivery/emailpostdelivery.go
[EmailAttachmentInfo]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/emailattachment/emailattachment.go
[EmailUrlInfo]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/emailurlinfo/emailurlinfo.go
[quarantine]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/quarantine/quarantine.go

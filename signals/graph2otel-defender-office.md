# Graph2otel Defender Office [slug: graph2otel-defender-office]

Enable `defender_office` to collect mail and Teams events, held mail and the tenant's policy,
rule and allow/block inventory. The runner shares one synthetic message source with
[Exchange trace](graph2otel-exchange-trace.md). Either family can run alone.

## Event streams

All six logs use `blob` and the [15-minute default][Blob]. A poll reads the latest complete
quarter hour with a modelled 15-minute publication delay. The start is exclusive and the end
inclusive. Each event keeps its source time. Polls after a clock jump skip older windows.

| Event | Source | Join |
|---|---|---|
| `defender.email` | [EmailEvents] | `internet_message_id` and `network_message_id` |
| `defender.email_attachment` | [EmailAttachmentInfo] | `network_message_id` |
| `defender.email_url` | [EmailUrlInfo] | `network_message_id` |
| `defender.email_post_delivery` | [EmailPostDeliveryEvents] | Both mail keys |
| `defender.teams_message` | [MessageEvents] | `teams_message_id` |
| `defender.teams_message_url` | [MessageUrlInfo] | `teams_message_id` |

Within a tenant, join Office to Exchange on the Internet ID. The network ID stays on the
Defender side. The Exchange-only `message_trace_id` identifies a recipient trace. The runner
retains overlapping ten-minute Exchange windows so Office can reuse the same IDs and times.
A failed trace produces no delivered mail. With Office enabled, roughly one in forty otherwise
successful inbound messages is [quarantined][Trace]. The queue repeats held messages at each
poll until a modelled daily review removes them after 24 hours. Teams posts come from a
directory member of the first site's first workspace when it is active during weekday office hours.
A channel post with a link produces one URL observation with the same timestamp.

## Inventory

The following logs use `exchange_online` and collection time. A snapshot leaves source time
unset, even when a held message has a `received_time`. Each poll repeats the log for each
entity. Between polls the exporter samples cached gauges and publishes expected intervals.
Only a due poll contributes a completion. An empty poll has result `empty`.

| Collector and pinned source | Interval | Log events | Gauges and units |
|---|---|---|---|
| [defender.quarantine][quarantine] | 15 min | `defender.quarantine` | `defender.quarantine.held_messages.total` (`1`) |
| [defender.mdo_policies][Policies] | 1 h | `defender.mdo_policy` | `defender.mdo.policies`, `defender.mdo.protection_enabled` (`{policy}`) |
| [defender.mdo_rules][Rules] | 1 h | `defender.mdo_rule`, `defender.mdo_unreferenced_policy` | `defender.mdo.rules`, `defender.mdo.rules.conditions`, `defender.mdo.rules.unscoped` (`{rule}`), `defender.mdo.unreferenced_policies` (`{policy}`) |
| [defender.allow_block_list][List] | 1 h | `defender.allow_block_list` | `defender.allow_block_list.entries`, `defender.allow_block_list.expiring_soon`, `defender.allow_block_list.non_expiring_allow`, `defender.allow_block_list.spoof_entries` (`{entry}`) |

The held count groups messages by `quarantine_type`, `direction` and `entity_type`. Empty
stock drops that series. Rule counts include measured zeroes for empty families. Only enabled
rules count towards policy references and unscoped rules. A disabled rule and an unreferenced
policy each produce WARN. A permanent sender allow produces ERROR. Spoof entries have a
separate gauge.

## Optional source columns

Seven events remain pending for the full catalogue attribute union. The pinned mappers omit
missing columns. The offline checks still require all seven event names and their observed keys.

* [EmailEvents], [EmailAttachmentInfo] and [EmailPostDeliveryEvents] omit recipient identities.
  The synthetic source supplies message keys and verdicts. It carries no authentication or
  clustering evidence, first-contact history, file bytes or file hashes. The projection omits
  subject, envelope details and file metadata.
* [quarantine] carries the received time, hold classification, count and message keys.
  This queue has no recipient list, operator permissions, release audit or policy details.
* [MessageEvents] omits recipient details, display names and subject for channel updates.
* [Rules] uses domain conditions only. It has no individual or group selectors, exclusions,
  change history, version or administrative GUID.
* [List] has no submission records, edit history, item identifiers, hashes or notes.
  A standing exception and a dated block need no remove-after-last-use window.

## Explicit mail observations

The separate `BuildWithMail` helper accepts only prepared metadata for the four mail tables
and quarantine. It retains the caller's startup-relative cadence and never generates a fallback
batch. The caller supplies an episode only for a known parent relationship. On this path
the native recipient must match that episode before a keyed email or attachment can be
projected. Missing keys stay absent. Quarantine derives its network key from the prefix before
the first backslash in `Identity`. A missing separator or empty prefix leaves the key absent.
The compound value stays private. Caller-supplied bodies, content and trace context are rejected.
The mapper formats the body with empty slots for missing fields. A post-delivery result other
than `Success` or an absent result produces WARN.

[EmailEvents]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/email/email.go
[EmailPostDeliveryEvents]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/emailpostdelivery/emailpostdelivery.go
[EmailAttachmentInfo]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/emailattachment/emailattachment.go
[EmailUrlInfo]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/emailurlinfo/emailurlinfo.go
[quarantine]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/quarantine/quarantine.go
[Blob]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/blobpipeline/blobpipeline.go
[Trace]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/messagetrace/messagetrace.go
[MessageEvents]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/messageevents/messageevents.go
[MessageUrlInfo]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/messageurlinfo/messageurlinfo.go
[Policies]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/mdopolicies/mdopolicies.go
[Rules]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/mdorules/mdorules.go
[List]: https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/defender/allowblocklist/allowblocklist.go

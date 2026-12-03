# Graph2otel M365 teams [slug: graph2otel-m365-teams]

`integrations.graph2otel.m365_teams.enabled` enables the hourly `m365.teams` census and six-hourly
`m365.teams_usage` report collector for one shared synthetic tenant. Both use `graph` transport.
The inventory is stable across polls. The same team ID links census, team activity, channels and
installed apps; the device report uses the tenant world's user ID and UPN. The model reports
unconcealed names to keep those joins usable. Team, user, app and channel IDs are log attributes,
not metric dimensions.

## Completed polls

With [collector self-observability](graph2otel-selfobs-collectors.md) enabled, each due census or
usage run records one completion. Re-exporting cached gauges records none. The census is empty
when no teams are returned, even though it publishes zero buckets. Usage can succeed without
logs: D30 daily rows are processed even if all their activity counts are zero. This follows the
[pinned source's row-based reconciliation](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/recordoutcome/recordoutcome.go).

Both are snapshot collectors. A usage refresh date describes the source report calendar, not a
durable window checkpoint. Neither collector publishes a watermark. The model completes at one
simulated instant and has zero simulated elapsed time; the exported duration and budget are not
measurements of Graph request latency.

## Census and installed apps

The [pinned census mapper](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/teams/teams.go)
and its [signal fixture](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/teams/testdata/signals.json)
define the `m365.team`, `m365.team_channel` and `m365.teams_app` log twins. These snapshots
have no source timestamp, so the observation time orders successive polls. The app dashboard
uses the latest observation per team and app rather than counting each repeated snapshot as
another install. An archived team does not count as ownerless. An ownerless team warns, as does
a sideloaded app or any resource-specific grant. Grant lists are comma-joined strings; count
and flag types follow the source, including the native Boolean `m365.team.is_archived` and the
string-valued `m365.team_channel.is_archived`.

All six `m365.teams.*.total` instruments (including `m365.teams.total` itself) are native OTLP
gauges with unit `1`. The dashboard reads their `_total_ratio` projections. Membership counts
are per role, not distinct users. Visibility, roles, distribution/grant state and channel
membership/archive state have measured zero buckets. An unreadable subresource must not
produce an all-zero gauge in its place.

## Usage report clocks and gaps

The [pinned report collector](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/teamsusage/teamsusage.go)
requests D7 device and team detail and D30 daily user activity counts. The
[pinned mappers](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/teamsusage/mappers.go)
and [signal fixture](https://github.com/rknightion/graph2otel/blob/752c2aeca0c2d70e1e5f5db4b9557771e77f1df3/internal/collectors/m365/teamsusage/testdata/signals.json)
define the optional fields and native instruments. Reports refresh daily, with the modelled refresh
date two UTC calendar days behind collection. A report poll can read the same snapshot again.
`m365.teams_device_usage` and `m365.team_activity` use UTC midnight on the report refresh date
as event time, not the poll time or the last activity date. A dashboard range can exclude that
midnight without implying zero activity or a failed collection.

| Native OTLP gauge | Unit | Reading |
| --- | --- | --- |
| `teams.device_usage.users` | `{overlapping_user_count}` | D7 users per platform. Windows Phone appears only on the device log. |
| `m365.teams_usage.activity.users` | `{overlapping_user_count}` | D30 users per activity and `days_ago` (0 to 29, relative to the latest **report day**, not today). |
| `m365.teams_usage.report_refresh_timestamp` | `s` | UTC refresh time, in Unix seconds, for D7 device and D30 user counts only. `report_period` is `"7"` or `"30"`. |
| `m365.teams_usage.names_concealed` | `1` | 0 for visible names, 1 for concealed names, absent if unknown. |

Platform and activity groups overlap. Summing them does not yield a distinct-user count. A
missing platform value makes that platform aggregate unknown, not zero. A missing activity
cell omits that point. A refresh timestamp requires all rows to agree on the date and expected
report period. The mapper handles deleted rows without blank attributes; the shared active roster
does not model retired accounts. Snapshot metrics stay visible between successful polls, without
replaying the accompanying log twins at every metric tick.

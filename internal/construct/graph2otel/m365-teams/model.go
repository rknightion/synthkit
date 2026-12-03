// SPDX-License-Identifier: AGPL-3.0-only

package m365teams

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"time"
)

const deviceDays = 7

type tenantUser struct{ id, upn, site string }

type model struct {
	users     []tenantUser
	inventory census
	cohorts   [][]int
}

func newModel(tenant, domain string, users []tenantUser) *model {
	m := &model{users: users, inventory: census{appsKnown: true, channelsKnown: true}}
	bySite := map[string][]int{}
	for i, u := range users {
		bySite[u.site] = append(bySite[u.site], i)
	}
	for _, site := range slices.Sorted(maps.Keys(bySite)) {
		indices := bySite[site]
		slices.SortFunc(indices, func(a, b int) int { return strings.Compare(users[a].id, users[b].id) })
		// A department-sized Teams workspace usually has tens of people, not
		// the full company roster. Balance the site cohorts to avoid singletons
		// at the end of a split (a genuinely small site still has one team).
		teams := (len(indices) + 23) / 24
		for i := range teams {
			members := indices[i*len(indices)/teams : (i+1)*len(indices)/teams]
			key := site + "/" + strconv.Itoa(i)
			m.cohorts = append(m.cohorts, members)
			m.inventory.teams = append(m.inventory.teams, makeTeam(tenant, domain, key, len(m.cohorts), len(members)))
		}
	}
	return m
}

func makeTeam(tenant, domain, key string, ordinal, size int) team {
	roll := digest(tenant, "team/"+key)
	t := team{
		id: fixtureUUID(roll), name: fmt.Sprintf("Workspace %04d", ordinal),
		description: "Department collaboration workspace", visibility: "private",
		archived: roll[16]%23 == 0,
	}
	// Company-wide discoverability and regulated membership are the minority;
	// most departmental collaboration is private. An orphan is exceptional.
	switch n := roll[17] % 20; {
	case n == 0:
		t.visibility = "hiddenMembership"
	case n < 5:
		t.visibility = "public"
	}
	if !t.archived && roll[18]%43 != 0 {
		t.owners = 1
		if size >= 12 {
			t.owners++ // Larger teams commonly nominate a backup owner.
		}
	}
	t.members = size - t.owners
	if size >= 6 && roll[19]%5 == 0 {
		t.guests = 1 + int(roll[20])%3 // A few external collaborators, not a second workforce.
	}

	// Standard workspaces carry built-in tools. Organisation apps are more
	// selective and a sideload or resource grant indicates an exceptional install.
	storeApps := [...]string{"Notes", "Files", "Tasks", "Calendar", "Lists", "Forms", "Whiteboard", "Approvals", "Planner", "Polls", "Updates", "Workflows"}
	for _, name := range storeApps[:8+int(roll[21])%5] {
		t.apps = append(t.apps, syntheticApp(tenant, name, "store", false))
	}
	if roll[22]%4 == 0 {
		t.apps = append(t.apps, syntheticApp(tenant, "Team Directory", "organization", roll[23]%12 == 0))
	}
	if roll[24]%37 == 0 {
		t.apps = append(t.apps, syntheticApp(tenant, "Workspace Extension", "sideloaded", roll[25]%2 == 0))
	}

	// Each team has General; recurring work commonly gets several topic channels.
	for i, name := range []string{"General", "Planning", "Delivery", "Reference", "Coordination"}[:2+int(roll[26])%4] {
		ch := channel{name: name, membership: "standard"}
		chHash := digest(t.id, "channel/"+name)
		ref := hex.EncodeToString(chHash[:16])
		ch.id = "19:" + ref + "@thread.tacv2"
		ch.files = "https://files." + domain + "/channels/" + ref
		if i > 0 {
			switch chHash[16] % 10 {
			case 0:
				ch.membership = "private"
			case 1:
				ch.membership = "shared"
			}
			ch.archived = chHash[17]%17 == 0
		}
		if ch.membership == "standard" && chHash[18]%3 == 0 {
			ch.email = "channel-" + ref[:12] + "@" + domain
		}
		t.channels = append(t.channels, ch)
	}
	return t
}

func syntheticApp(tenant, name, distribution string, grants bool) app {
	a := app{id: fixtureUUID(digest(tenant, "app/"+name)), name: name, distribution: distribution, scope: "team"}
	if distribution != "store" {
		a.externalID = fixtureUUID(digest(tenant, "manifest/"+name))
	}
	if grants {
		a.grants = []string{"ChannelMessage.Read.Group"}
	}
	return a
}

func digest(id, key string) [32]byte {
	return sha256.Sum256([]byte(id + "\x00" + key))
}

func fixtureUUID(d [32]byte) string {
	// RFC 9562 custom, name-derived UUID for inventory entities, never for events.
	d[6] = d[6]&0x0f | 0x80
	d[8] = d[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", d[0:4], d[4:6], d[6:8], d[8:10], d[10:16])
}

// makeUsage builds report rows for an explicit UTC refresh date. The caller
// selects that date; the model does not own a poll clock or report cache.
func (m *model) makeUsage(refresh time.Time) usage {
	u := usage{concealed: no, devices: make([]deviceRow, len(m.users))}
	var days [trendDays]time.Time
	var dates [trendDays]string
	var dayCounts [trendDays][len(activityNames)]int
	for age := range days {
		// The pinned D30 fixture shows a two-day gap from latest Report Date to refresh.
		days[age] = refresh.AddDate(0, 0, -2-age)
		dates[age] = days[age].Format(time.DateOnly)
	}
	d7, d30 := reportMeta{refresh, "7"}, reportMeta{refresh, "30"}
	teamChat := make([]uint8, len(m.users))
	for ti, t := range m.inventory.teams {
		// Each user has one modelled team. Archive flags are fixed across this
		// synthetic history, not dated transitions inferred from a Graph snapshot.
		writable := !t.archived && slices.ContainsFunc(t.channels, func(ch channel) bool { return !ch.archived })
		cohort := m.cohorts[ti]
		for _, i := range cohort {
			user := m.users[i]
			p := digest(user.id, "teams-client")
			// Most staff in a Teams estate are licensed; adoption falls on weekends.
			licensed := rollBelow(p[0], 88)
			row := deviceRow{reportMeta: d7, id: user.id, upn: user.upn, deleted: no, licensed: measured(licensed)}
			for plat := range row.flags {
				row.flags[plat] = no
			}
			if licensed {
				for age, day := range days {
					r := digest(user.id, dates[age])
					activePercent := uint16(72)
					if day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
						activePercent = 12
					}
					if !rollBelow(r[0], activePercent) {
						continue
					}
					if row.last.IsZero() {
						row.last = day
					}
					// Each bucket counts distinct users answering yes for that day.
					// Chat is commonplace; calls and meetings are smaller, overlapping cohorts.
					for activity, pct := range [...]uint16{54, 79, 18, 34, 45} {
						// In this model, team chat is channel writing. The D30 user
						// count and D7 team detail share these eligible user-days.
						if activity == 0 && !writable {
							continue
						}
						if rollBelow(r[activity+1], pct) {
							dayCounts[age][activity]++
							if activity == 0 && age < deviceDays {
								teamChat[i] |= 1 << age
							}
						}
					}
				}
			}
			if !row.last.Before(days[deviceDays-1]) {
				// Web and Windows dominate an office estate, with optional overlapping
				// desktop/mobile clients. Windows Phone is obsolete (log flag only).
				for platform, pct := range [...]uint16{38, 69, 16, 37, 28, 3, 2, 0} {
					row.flags[platform] = measured(rollBelow(p[platform+1], pct))
				}
				if !slices.Contains(row.flags[:], yes) {
					row.flags[0] = yes // Every active report user used at least one client.
				}
			}
			u.devices[i] = row
		}
		u.teams = append(u.teams, teamUsage(t, cohort, teamChat, days[:deviceDays], d7))
	}
	for age, day := range days {
		counts := make(map[string]int, len(activityNames))
		for i, activity := range activityNames {
			counts[activity] = dayCounts[age][i]
		}
		u.trend = append(u.trend, trendRow{reportMeta: d30, day: day, counts: counts})
	}
	return u
}

func teamUsage(t team, cohort []int, teamChat []uint8, days []time.Time, meta reportMeta) teamRow {
	row := teamRow{reportMeta: meta, id: t.id, name: t.name, teamType: "Private", deleted: no}
	if t.visibility == "public" {
		row.teamType = "Public"
	}
	var users, posts, replies, activeChannels, shared int
	var usedDays uint8
	for _, u := range cohort {
		if mask := teamChat[u]; mask != 0 {
			users++
			usedDays |= mask
			replies += bits.OnesCount8(mask) // A reply is more common than opening a thread.
		}
	}
	for i, day := range days {
		if usedDays&(1<<i) != 0 {
			row.last = day
			break
		}
	}
	posts = (replies + 2) / 3
	for _, ch := range t.channels {
		if ch.archived || activeChannels >= posts {
			continue
		}
		activeChannels++
		if ch.membership == "shared" {
			shared++
		}
	}
	// Meetings, mentions and urgent messages are a minority of team activity.
	row.counts = map[string]int{
		"active_users_count": users, "active_channels_count": activeChannels,
		"channel_messages_count": posts + replies, "reactions_count": replies / 2,
		"meetings_organized_count": users / 7, "post_messages_count": posts, "reply_messages_count": replies,
		"urgent_messages_count": posts / 30, "mentions_count": replies / 5,
		"guests_count": t.guests, "active_shared_channels_count": shared,
		"active_external_users_count": min(shared, t.guests),
	}
	return row
}

func measured(v bool) answer {
	if v {
		return yes
	}
	return no
}

func rollBelow(value byte, percent uint16) bool {
	return uint16(value)*100 < percent*256
}

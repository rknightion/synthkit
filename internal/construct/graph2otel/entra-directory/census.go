// SPDX-License-Identifier: AGPL-3.0-only

package entradirectory

import (
	"fmt"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func (s snapshot) users() {
	var totals, joint []otlp.NumberPoint
	for typ, label := range userTypes {
		totals = append(totals, point(s.userCounts[typ][0]+s.userCounts[typ][1], attrs{"user_type": label}))
		for enabled := range 2 {
			joint = append(joint, point(s.userCounts[typ][enabled], attrs{
				"user_type": label, "account_enabled": strconv.FormatBool(enabled == 1),
			}))
		}
	}
	for value := range 2 {
		label := strconv.FormatBool(value == 1)
		synced := [...]int{len(s.world.Users) - s.synced, s.synced}
		totals = append(totals,
			point(s.userCounts[0][value]+s.userCounts[1][value], attrs{"account_enabled": label}),
			point(synced[value], attrs{"on_premises_sync_enabled": label}))
	}
	s.gauge("entra.users.total", "{user}", "Total Entra users, independently sliced by account_enabled, user_type, and on_premises_sync_enabled.", totals...)
	s.gauge("entra.users.population", "{user}", "Entra users jointly sliced by user_type and account_enabled (e.g. disabled guests), one series per combination.", joint...)
	s.gauge("entra.users.stale.total", "{user}", "Count of Entra users whose last sign-in is older than threshold_days. Requires Entra ID P1 or P2 (signInActivity).",
		point(s.userStale[0], attrs{"threshold_days": 30}), point(s.userStale[1], attrs{"threshold_days": 90}))
}

type groupCohort struct {
	kind                  string
	count, dynamic, roles int
	mail, security        bool
}

type deviceCohort struct {
	trust, os                 string
	count, compliant, managed int
	stale                     int
}

func (d *directory) setGroupAndDeviceCohorts() {
	// Office/team collaboration groups sit alongside access-control groups
	// and a smaller number of mail lists. Elevated access is limited to a
	// few assigned security groups rather than ordinary collaboration groups.
	offices := len(d.world.Sites)
	security := offices + d.members/20
	d.groupsBy = []groupCohort{
		{kind: "m365", count: offices + d.members/10, dynamic: offices / 2, mail: true},
		{kind: "security", count: security, dynamic: d.members / 100, roles: min(security, 1+d.members/500), security: true},
		{kind: "mail_enabled_security", count: d.members / 100, mail: true, security: true},
		{kind: "distribution", count: offices + d.members/60, mail: true},
	}
	// Model approximately one corporate computer per active employee, plus
	// a smaller pool of registered mobile devices. Unmanaged devices are
	// not counted as compliant; hybrid-joined Windows requires hybrid AD.
	mac, linux := d.members/8, d.members/50
	windows := d.members - mac - linux
	hybridWindows := 0
	if d.hybrid {
		hybridWindows = 2 * windows / 3
	}
	for _, item := range []struct {
		trust, os string
		count     int
	}{
		{"azure_ad", "windows", windows - hybridWindows}, {"server_ad", "windows", hybridWindows},
		{"azure_ad", "macos", mac}, {"workplace", "linux", linux},
		{"workplace", "ios", d.members / 6}, {"workplace", "ipados", d.members / 35},
		{"workplace", "android", d.members / 8}, {"unknown", "other", d.members / 100},
	} {
		managed := item.count
		if item.trust == "workplace" {
			managed = item.count / 2
		} else if item.trust == "unknown" {
			managed = 0
		}
		d.devicesBy = append(d.devicesBy, deviceCohort{trust: item.trust, os: item.os, count: item.count,
			managed: managed, compliant: managed - managed/20, stale: item.count / 40})
	}
}

func (s snapshot) directoryCounts() {
	var groups, devices int
	for _, g := range s.groupsBy {
		groups += g.count
	}
	for _, d := range s.devicesBy {
		devices += d.count
	}
	s.gauge("entra.directory.objects.total", "{object}", "Total Entra directory objects, by object type.",
		point(len(s.world.Users), attrs{"type": "user"}), point(groups, attrs{"type": "group"}),
		point(devices, attrs{"type": "device"}), point(s.principals, attrs{"type": "service_principal"}),
		point(s.applications, attrs{"type": "application"}))
}

func (s snapshot) groups() {
	var points []otlp.NumberPoint
	var total, roles, dynamic, mail, security int
	for _, g := range s.groupsBy {
		points = append(points, point(g.count, attrs{"group_type": g.kind}))
		total, roles, dynamic = total+g.count, roles+g.roles, dynamic+g.dynamic
		if g.mail {
			mail += g.count
		}
		if g.security {
			security += g.count
		}
	}
	points = append(points, point(dynamic, attrs{"membership_type": "dynamic"}), point(total-dynamic, attrs{"membership_type": "assigned"}),
		point(mail, attrs{"mail_enabled": true}), point(total-mail, attrs{"mail_enabled": false}),
		point(security, attrs{"security_enabled": true}), point(total-security, attrs{"security_enabled": false}))
	s.gauge("entra.groups.total", "{group}", "Total Entra groups, sliced by bounded population dimensions (group_type, membership_type, security_enabled, mail_enabled).", points...)
	s.one("entra.groups.role_assignable.total", "{group}", "Total Entra groups assignable to a directory role.", roles)
}

func (s snapshot) privilegedGroups() {
	var members, accessible []otlp.NumberPoint
	for _, group := range s.groupsBy {
		for i := range group.roles {
			// A handful of staff administer the estate. These are fictional
			// reported counts, not user role grants or an access-control model.
			id := s.id(group.kind, i)
			n := min(s.members, 2+i%3)
			members = append(members, point(n, attrs{"group_id": id}))
			accessible = append(accessible, point(1, attrs{"group_id": id}))
			s.log("entra.privileged_group", fmt.Sprintf("privileged group %s: member_count=%d", id, n), false,
				attrs{"group_id": id, "accessible": "true", "member_count": float64(n)})
		}
	}
	// One successful membership read per accessible group. The retired
	// hybrid group has no successful response to add.
	s.tick.GraphLookups(len(members) - 1)
	if s.hybrid {
		// An obsolete synthetic allowlist entry is distinguishable from a
		// live group with zero members. No privilege failure is fabricated.
		id := s.id("retired-privileged-group", 0)
		accessible = append(accessible, point(0, attrs{"group_id": id}))
		s.log("entra.privileged_group", fmt.Sprintf("privileged group %s: inaccessible this cycle (reason=not_found)", id), true,
			attrs{"group_id": id, "accessible": "false", "reason": "not_found"})
	}
	s.gauge("entra.privileged_groups.members.total", "{member}", "Member count for allowlisted privileged Entra groups. Only groups explicitly configured in privileged_groups.group_ids ever appear here.", members...)
	s.gauge("entra.privileged_groups.accessible", "1", "Whether graph2otel could read each allowlisted privileged group this cycle (1) or not (0) — present for every configured group every cycle, so a missing member count is never mistaken for zero members.", accessible...)
}

func (s snapshot) devices() {
	trust := map[string]int{"azure_ad": 0, "server_ad": 0, "workplace": 0, "unknown": 0}
	os := map[string]int{"windows": 0, "macos": 0, "ios": 0, "ipados": 0, "android": 0, "linux": 0, "other": 0}
	var total, compliant, managed, stale int
	for _, d := range s.devicesBy {
		trust[d.trust] += d.count
		os[d.os] += d.count
		total, compliant, managed, stale = total+d.count, compliant+d.compliant, managed+d.managed, stale+d.stale
	}
	s.gauge("entra.devices.total", "{device}", "Total Entra directory devices, by trust type.", labelled("trust_type", trust)...)
	s.gauge("entra.devices.compliance.total", "{device}", "Total Entra directory devices, by MDM compliance state.",
		point(compliant, attrs{"is_compliant": true}), point(total-compliant, attrs{"is_compliant": false}))
	s.gauge("entra.devices.managed.total", "{device}", "Total Entra directory devices, by MDM-managed state.",
		point(managed, attrs{"is_managed": true}), point(total-managed, attrs{"is_managed": false}))
	s.gauge("entra.devices.os.total", "{device}", "Total Entra directory devices, by operating system.", labelled("operating_system", os)...)
	s.gauge("entra.devices.stale.total", "{device}", "Entra directory devices whose last sign-in is older than the staleness threshold.", point(stale, attrs{"threshold_days": 90}))
}

// Use the world's verified domain and reserve a separate initial domain under
// example.net: it stands in for the provider's tenant bootstrap domain.
func (d *directory) domainNames() (primary, initial string) {
	initial = "initial-" + d.world.TenantID[:8] + ".example.net"
	if d.world.Domain == initial {
		initial = "initial-" + d.world.TenantID[:8] + ".example.org"
	}
	return d.world.Domain, initial
}

func (s snapshot) domains() {
	primary, initial := s.domainNames()
	for _, id := range []string{primary, initial} {
		isInitial := id == initial
		labels := attrs{"id": id, "authentication_type": "managed", "is_verified": "true", "is_root": "true",
			"is_default": strconv.FormatBool(!isInitial), "is_initial": strconv.FormatBool(isInitial), "is_admin_managed": "true"}
		if !isInitial {
			labels["supported_services"] = "Email,OfficeCommunicationsOnline"
		}
		s.log("entra.domain", fmt.Sprintf("domain %s: authentication_type=managed is_verified=true", id), false, labels)
	}
	s.gauge("entra.domains.total", "{domain}", "Entra domains by authentication type and verification status.",
		point(2, attrs{"authentication_type": "managed", "is_verified": true}))
	s.one("entra.domains.federated.total", "{domain}", "Entra domains configured with federated authentication.", 0)
}

func (s snapshot) organization() {
	s.one("entra.organization.on_premises_sync_enabled", "1", "1 if the tenant is currently synced from an on-premises directory (hybrid AD Connect/Cloud Sync), else 0.", index(s.hybrid))
	if s.hybrid {
		// A half-hour sync schedule models ordinary AD Connect operation.
		age := s.now.Sub(s.now.Truncate(30 * time.Minute)).Seconds()
		s.gauge("entra.directory.sync.last_sync_age_seconds", "s", "Seconds since the on-premises directory last synced to this tenant. Only emitted when on-premises sync is enabled and a last-sync timestamp is available.", otlp.NumberPoint{Value: age})
	}
	// A fixed founding date relative to the first simulated tick lets the
	// tenant age progress while retaining an established multi-year estate.
	created := s.first.AddDate(-3, 0, 0)
	s.gauge("entra.organization.age_days", "d", "Age of the Entra tenant in days, from its createdDateTime.", otlp.NumberPoint{Value: s.now.Sub(created).Hours() / 24})
	s.one("entra.organization.verified_domains.total", "{domain}", "Total verified domains associated with the tenant.", 2)
	s.gauge("entra.organization.info", "1", "Constant 1 gauge carrying bounded tenant posture (tenant type) as an attribute.", point(1, attrs{"tenant_type": "AAD"}))
}

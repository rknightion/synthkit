// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"strings"
	"testing"

	"github.com/rknightion/synthkit/internal/blueprint"
)

const authoredVoiceTenant = `    tenant:
      id: bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb
      domain: example.org
      user_count: 3
      sites:
        - {name: North, country: GB, time_zone: Europe/London, phone_count: 3}
`

const authoredVoiceInventory = `    voice:
      numbers:
        - {site: North, slot: 2, route: operator_connect, app: reception}
      attendants:
        - {key: reception, name: Reception, site: North, menu: [service]}
      queues:
        - key: service
          name: Service
          site: North
          agents: [{site: North, user: 2, opted_in: true}]
      sip_devices: [{key: lobby, site: North}]
`

const authoredVoiceProfile = `    teams_call_workload:
      employee_starts_per_seat_busy_hour: 0
      offered_inbound_per_busy_hour: 48
      service_inbound_share: 1
      employee_outbound_share: 0
`

func TestGraph2otelVoiceAuthoringStrictYAML(t *testing.T) {
	reg := Catalog()
	decl := graph2otelDecl + authoredVoiceTenant
	if _, err := blueprint.Load([]byte(decl+authoredVoiceInventory+authoredVoiceProfile), reg); err != nil {
		t.Errorf("valid declaration: %v", err)
	}
	for _, tc := range []struct{ name, config, field string }{
		{"unknown integration key", strings.Replace(authoredVoiceInventory, "voice:", "voiec:", 1), "voiec"},
		{"unknown inventory key", "    voice: {numberz: []}\n", "numberz"},
		{"unknown number key", strings.Replace(authoredVoiceInventory, "slot:", "slots:", 1), "slots"},
		{"unknown agent key", strings.Replace(authoredVoiceInventory, "opted_in:", "opted_into:", 1), "opted_into"},
		{"unknown workload key", "    teams_call_workload: {employee_outbound_shares: 0}\n", "employee_outbound_shares"},
		{"scalar workload", "    teams_call_workload: true\n", "cannot unmarshal"},
		{"list voice", "    voice: []\n", "cannot unmarshal"},
		{"fractional slot", strings.Replace(authoredVoiceInventory, "slot: 2", "slot: 2.9", 1), "voice ordinal must be a YAML integer"},
		{"fractional subscriber", strings.Replace(authoredVoiceInventory, "app: reception", "subscriber: 1.9", 1), "voice ordinal must be a YAML integer"},
		{"fractional agent user", strings.Replace(authoredVoiceInventory, "user: 2", "user: 2.9", 1), "voice ordinal must be a YAML integer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := blueprint.Load([]byte(decl+tc.config+"    teams_calls: {enabled: false}\n"), reg)
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("Load error = %v, want %q", err, tc.field)
			}
		})
	}
}

func TestGraph2otelVoiceAuthoringWorkloadAdmission(t *testing.T) {
	const workload = "    teams_call_workload: "
	const calls = "    teams_calls: {enabled: true}\n"
	const metrics = "    teams_call_metrics: {enabled: true}\n"
	const pstn = "    teams_pstn: {enabled: true}\n"
	const voiceApps = "    teams_voiceapps: {enabled: true}\n"
	reg := Catalog()
	for _, tc := range []struct{ name, family, profile, want string }{
		{"negative employee rate", calls, "{employee_starts_per_seat_busy_hour: -1}", "rates must be non-negative and finite"},
		{"negative inbound rate", metrics, "{offered_inbound_per_busy_hour: -1}", "rates must be non-negative and finite"},
		{"infinite rate", pstn, "{offered_inbound_per_busy_hour: .inf}", "rates must be non-negative and finite"},
		{"NaN rate", voiceApps, "{employee_starts_per_seat_busy_hour: .nan}", "rates must be non-negative and finite"},
		{"combined peak", calls, "{employee_starts_per_seat_busy_hour: 1800, offered_inbound_per_busy_hour: 601, service_inbound_share: 1}", "combined peak of at most 6000 starts per hour"},
		{"service share out of range", metrics, "{service_inbound_share: 1.1}", "shares must be in [0,1]"},
		{"outbound share out of range", pstn, "{employee_outbound_share: -0.1}", "shares must be in [0,1]"},
		{"non-finite share", voiceApps, "{service_inbound_share: .nan}", "shares must be in [0,1]"},
		{"missing subscriber ingress", voiceApps, "{offered_inbound_per_busy_hour: 1, service_inbound_share: 0.5}", "requires an assigned number in each enabled ingress class"},
		{"missing service ingress", pstn, "{offered_inbound_per_busy_hour: 1, service_inbound_share: 1}", "requires an assigned number in each enabled ingress class"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inventory := authoredVoiceInventory
			if tc.name == "missing service ingress" {
				// Keep the site, number reservation and app but leave it unassigned.
				inventory = strings.Replace(inventory, ", app: reception", "", 1)
			}
			resolved, err := blueprint.Load([]byte(graph2otelDecl+authoredVoiceTenant+inventory+tc.family+workload+tc.profile+"\n"), reg)
			if err != nil {
				t.Fatalf("workload admission should see the actual Build inventory, load error: %v", err)
			}
			err = New(Sinks{}, reg, Options{}).AddBlueprint(resolved)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build error = %v, want %q before any tick", err, tc.want)
			}
		})
	}
}

func TestGraph2otelVoiceAuthoringBuildAdmission(t *testing.T) {
	reg := Catalog()
	for _, tc := range []struct{ name, config, want string }{
		{"unknown site", strings.Replace(authoredVoiceInventory, "site: North", "site: Missing", 1), "must name a resolved site"},
		{"slot out of range", strings.Replace(authoredVoiceInventory, "slot: 2", "slot: 4", 1), "outside the site's 3 reserved numbers"},
		{"zero slot", strings.Replace(authoredVoiceInventory, "slot: 2", "slot: 0", 1), "voice.numbers[0].slot is outside"},
		{"negative subscriber", strings.Replace(authoredVoiceInventory, "app: reception", "subscriber: -1", 1), "voice.numbers[0].subscriber is outside"},
		{"agent out of range", strings.Replace(authoredVoiceInventory, "user: 2", "user: 4", 1), "voice.queues[0].agents[0].user is outside"},
		{"unsupported route", strings.Replace(authoredVoiceInventory, "operator_connect", "carrier", 1), "requires a supported route type"},
		{"conflicting owners", strings.Replace(authoredVoiceInventory, "app: reception", "app: reception, subscriber: 1", 1), "cannot specify both subscriber and app"},
		{"unresolved menu", strings.Replace(authoredVoiceInventory, "menu: [service]", "menu: [unknown]", 1), "must name a declared queue"},
		{"empty voice", "    voice: {}\n", "voice inventory requires explicit topology"},
		{"phone without voice", "    teams_phone: {enabled: true}\n", "requires the tenant world and shared voice inventory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resolved, err := blueprint.Load([]byte(graph2otelDecl+authoredVoiceTenant+tc.config), reg)
			if err != nil {
				t.Fatalf("semantic topology checks belong to Build, load error: %v", err)
			}
			err = New(Sinks{}, reg, Options{}).AddBlueprint(resolved)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build error = %v, want %q", err, tc.want)
			}
		})
	}
}

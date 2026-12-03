// SPDX-License-Identifier: AGPL-3.0-only

package defenderalerts

import (
	"context"
	"encoding/json"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capture struct {
	common.Emitter // Other port methods are not used by these log-only source tables.
	collectors     map[string]common.Collector
	logs           []otlp.LogRecord
}

func (c *capture) CollectorInterval(col common.Collector) { c.collectors[col.Name] = col }
func (c *capture) Log(transport common.Transport, record otlp.LogRecord) {
	if transport != common.TransportBlob {
		panic("Defender table is not on the blob transport")
	}
	c.logs = append(c.logs, record)
}

func TestDefenderAlertsPublicBuild(t *testing.T) {
	disabled, err := (Config{}).Build()
	if err != nil || disabled.Emit != nil || len(disabled.Collectors) != 0 || len(disabled.Signals) != 0 {
		t.Fatalf("disabled Build returned output: %+v, %v", disabled, err)
	}
	family, err := (Config{Enabled: true}).Build()
	want := common.Collector{Name: "defender.alert_info", Transport: common.TransportBlob, Interval: 15 * time.Minute}
	if err != nil || family.Emit == nil || !slices.Equal(family.Collectors, []common.Collector{want}) ||
		!slices.Equal(family.Signals, []core.SignalClass{core.OTLPMetrics}) {
		t.Fatalf("selected Build must remain the interval-only stub: %+v, %v", family, err)
	}
	out := &capture{collectors: make(map[string]common.Collector)}
	if err := family.Emit(context.Background(), &common.Tick{Emitter: out}); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(out.collectors, map[string]common.Collector{want.Name: want}) || len(out.logs) != 0 {
		t.Fatalf("selected Build emitted unexpected output: %+v", out)
	}
}

func TestURLObservationMailReference(t *testing.T) {
	users := 2
	worldFor := func(tenantID string) *common.World {
		t.Helper()
		// Different tenants deliberately have the same users and addresses.
		world, err := common.NewWorld("fictional-mail", common.TenantConfig{
			ID: tenantID, Domain: "mail.example.org", UserCount: &users,
		})
		if err != nil {
			t.Fatal(err)
		}
		return world
	}
	world := worldFor("00000000-0000-4000-8000-000000000001")
	foreign := worldFor("00000000-0000-4000-8000-000000000002")
	recipient := world.Users[0]
	if foreign.Users[0] != recipient {
		t.Fatal("tenant fixture does not share the selected user")
	}
	episode, err := messagefacts.New(world, "00000000-0000-4000-8000-000000000003", nil,
		messagefacts.Member{TenantID: world.TenantID, UserID: recipient.ID})
	if err != nil {
		t.Fatal(err)
	}
	var empty messagefacts.Episode
	wrongAddress := recipient
	wrongAddress.UPN = "other@mail.example.org"
	for _, tc := range []struct {
		name, workload string
		world          *common.World
		user           common.User
		episode        *messagefacts.Episode
		want           string
	}{
		{"selected mail", "Email", world, recipient, &episode, string(episode.NetworkID())},
		{"unselected same mailbox", "Email", world, recipient, nil, ""},
		{"empty episode", "Email", world, recipient, &empty, ""},
		{"different mailbox", "Email", world, world.Users[1], &episode, ""},
		{"wrong address for recipient ID", "Email", world, wrongAddress, &episode, ""},
		{"wrong tenant", "Email", foreign, recipient, &episode, ""},
		{"Teams", "Teams", world, recipient, &episode, ""},
		{"unknown workload", "", world, recipient, &episode, ""},
		{"nonmail application", "Fictional Workspace", world, recipient, &episode, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := &capture{}
			at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
			WriteURLObservation(&common.Tick{World: tc.world, Emitter: out}, tc.user, at, "192.0.2.1", tc.workload, tc.episode)
			if len(out.logs) != 1 || out.logs[0].EventName != "defender.url_click_event" || out.logs[0].Time != at {
				t.Fatalf("expected one passive URL observation at source time, got %+v", out.logs)
			}
			assertPassiveURLObservation(t, out.logs[0], tc.user.UPN, "192.0.2.1")
			a := out.logs[0].Attrs
			if got, present := a["network_message_id"]; (tc.want == "" && present) || (tc.want != "" && got != tc.want) {
				t.Errorf("network_message_id = %v (present %t), want %q (absent if empty)", got, present, tc.want)
			}
			if got, present := a["workload"]; (tc.workload == "" && present) || (tc.workload != "" && got != tc.workload) {
				t.Errorf("workload = %v (present %t), want %q (absent if empty)", got, present, tc.workload)
			}
			for _, key := range []string{"source_id", "internet_message_id", "message_trace_id", "alert_id", "behavior_id", "entity_id"} {
				if _, ok := a[key]; ok {
					t.Errorf("unexpected alias %q", key)
				}
			}
			if a["report_id"] == nil || a["report_id"] == "" || a["report_id"] == a["network_message_id"] || a["account_upn"] != tc.user.UPN {
				t.Error("report or account identity changed")
			}
		})
	}
}

func assertPassiveURLObservation(t *testing.T, record otlp.LogRecord, account, ip string) {
	t.Helper()
	for key := range record.Attrs {
		switch key {
		case "account_upn", "ip_address", "workload", "report_id", "network_message_id":
		default:
			t.Errorf("unexpected attribute %q on passive observation", key)
		}
	}
	if record.Attrs["account_upn"] != account || record.Attrs["ip_address"] != ip {
		t.Error("passive observation lost account or source address")
	}
	if record.Severity != otlp.SeverityInfo || record.Body != "  by "+account {
		t.Error("passive observation must use the pinned body with empty action and URL slots")
	}
}

func TestDefenderAlertsProjectionRejectsOtherTenant(t *testing.T) {
	users := 4
	makeWorld := func(id string) *common.World {
		t.Helper()
		world, err := common.NewWorld("alerts-same-seed", common.TenantConfig{ID: id, UserCount: &users})
		if err != nil {
			t.Fatal(err)
		}
		return world
	}
	bound := makeWorld("aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa")
	foreign := makeWorld("bbbbbbbb-bbbb-8bbb-abbb-bbbbbbbbbbbb")
	if _, err := (Config{Enabled: true}).BuildProjection(""); err == nil {
		t.Error("accepted an empty tenant ID")
	}
	family, err := (Config{Enabled: true}).BuildProjection(bound.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	eng := shape.New("UTC", nil)
	for i, tc := range []struct {
		world *common.World
		ok    bool
	}{{foreign, false}, {nil, false}, {bound, true}, {foreign, false}, {nil, false}} {
		out := &capture{collectors: make(map[string]common.Collector)}
		err := family.Emit(t.Context(), &common.Tick{World: tc.world, Now: at.Add(time.Duration(i) * time.Hour), Emitter: out, Shape: eng})
		if tc.ok != (err == nil) || tc.ok != (len(out.logs) > 0) || tc.ok != (len(out.collectors) > 0) {
			t.Fatalf("step %d: err=%v logs=%d collectors=%d", i, err, len(out.logs), len(out.collectors))
		}
	}
}

func TestDefenderAlertsFamily(t *testing.T) {
	// Pinned collector attribute keys projected by the default observations.
	// The shared emitter stamps ingest_transport. Optional source facts are
	// absent when not known; the catalogue is not a list of required fields.
	catalogue := map[string]string{
		"defender.alert_info":      "alert_id category detection_source service_source severity title",
		"defender.alert_evidence":  "additional_fields alert_id categories detection_source entity_type evidence_role geo_asn geo_city geo_country geo_state remote_ip service_source severity title",
		"defender.behavior":        "account_upn action_type additional_fields attack_techniques behavior_id categories data_sources description detection_source end_time service_source start_time",
		"defender.behavior_entity": "account_domain account_name account_upn action_type additional_fields application application_id behavior_id categories data_sources detection_source entity_role entity_type service_source",
		"defender.identity_info":   "account_display_name account_domain account_name account_object_id account_upn change_source cloud_sid created_date_time criticality_level identity_environment identity_id is_account_enabled report_id risk_level risk_level_details source_provider source_providers type",
		"defender.identity_logon":  "account_display_name account_domain account_name account_object_id account_upn action_type additional_fields application device_type ip_address isp last_seen_for_user location logon_type os_platform report_id",
		"defender.cloud_app_event": "account_display_name account_id account_object_id account_type action_type activity_objects activity_type additional_fields app_instance_id application application_id audit_source city country_code ip_address ip_category ip_tags is_admin_operation is_anonymous_proxy is_external_user is_impersonated isp last_seen_for_user raw_event_data report_id",
		"defender.url_click_event": "account_upn ip_address report_id workload",
	}
	userCount := 1000
	world, err := common.NewWorld("defender test tenant", common.TenantConfig{UserCount: &userCount})
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := (Config{}).BuildProjection(world.TenantID)
	if err != nil || disabled.Emit != nil || len(disabled.Collectors) != 0 || len(disabled.Signals) != 0 {
		t.Fatalf("disabled family returned emitter or metadata: %+v, %v", disabled, err)
	}
	family, err := (Config{Enabled: true}).BuildProjection(world.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	if len(family.Collectors) != len(catalogue) {
		t.Fatalf("registered %d collectors, want %d", len(family.Collectors), len(catalogue))
	}
	registered := make(map[string]common.Collector)
	for _, c := range family.Collectors {
		if _, ok := catalogue[c.Name]; !ok || c.Interval != 15*time.Minute || c.Transport != common.TransportBlob {
			t.Fatalf("incorrect collector registration: %+v", c)
		}
		registered[c.Name] = c
	}
	if len(registered) != len(catalogue) {
		t.Fatal("duplicate collector registration")
	}
	eng := shape.New("UTC", nil)
	eng.SetVolumeMultiplier(8) // Controlled fixture makes rare findings observable in a short run.
	out := &capture{collectors: make(map[string]common.Collector)}
	tick := common.Tick{World: world, Emitter: out, Shape: eng}
	byUPN := make(map[string]common.User)
	for _, user := range world.Users {
		byUPN[user.UPN] = user
	}
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	seen := make(map[string]map[string]bool)
	stable := make(map[string]string)
	reports := make(map[string]bool)
	emit := func(now time.Time) {
		t.Helper()
		tick.Now = now
		out.logs = nil
		if err := family.Emit(context.Background(), &tick); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 2 * 4 * 8 {
		// Two office days, with an overnight gap to exercise the latest-window rule.
		now := start.Add(time.Duration(i/32)*24*time.Hour + time.Duration(i%32)*15*time.Minute)
		emit(now)
		identities := make(map[string]bool)
		alerts, behaviors := make(map[string]otlp.LogRecord), make(map[string]otlp.LogRecord)
		for _, r := range out.logs {
			if r.EventName == "defender.alert_info" {
				alerts[r.Attrs["alert_id"].(string)] = r
			}
			if r.EventName == "defender.behavior" {
				behaviors[r.Attrs["behavior_id"].(string)] = r
			}
		}
		for _, r := range out.logs {
			a := r.Attrs
			if _, ok := catalogue[r.EventName]; !ok || !r.Time.After(now.Add(-17*time.Minute)) || !r.Time.Before(now) || r.Body == "" {
				t.Fatalf("unexpected or incorrectly dated log: %+v", r)
			}
			if _, ok := a["network_message_id"]; ok {
				t.Fatalf("default family invented a mail reference on %s", r.EventName)
			}
			if seen[r.EventName] == nil {
				seen[r.EventName] = make(map[string]bool)
			}
			for k, v := range a {
				if v == nil || v == "" {
					t.Fatalf("blank attribute %q on %s", k, r.EventName)
				}
				seen[r.EventName][k] = true
			}
			if upn, ok := a["account_upn"].(string); ok {
				user, ok := byUPN[upn]
				if !ok || (a["account_object_id"] != nil && a["account_object_id"] != user.ID) {
					t.Fatalf("non-world account on %s", r.EventName)
				}
			}
			if ip, ok := a["ip_address"].(string); ok && !netip.MustParsePrefix("192.0.2.0/24").Contains(netip.MustParseAddr(ip)) && !netip.MustParsePrefix("198.51.100.0/24").Contains(netip.MustParseAddr(ip)) && !netip.MustParsePrefix("203.0.113.0/24").Contains(netip.MustParseAddr(ip)) {
				t.Fatalf("IP outside documentation ranges on %s", r.EventName)
			}
			if id, ok := a["report_id"].(string); ok {
				if reports[id] {
					t.Fatalf("reused report ID on %s", r.EventName)
				}
				reports[id] = true
			}
			switch r.EventName {
			case "defender.alert_info":
				if want := map[any]otlp.Severity{"High": otlp.SeverityError, "Medium": otlp.SeverityWarn, "Low": otlp.SeverityWarn}[a["severity"]]; want == 0 || r.Severity != want {
					t.Fatal("alert severity differs from the pinned exporter")
				}
			case "defender.alert_evidence":
				parent := alerts[a["alert_id"].(string)]
				if r.Time != parent.Time || r.Severity != parent.Severity || a["title"] != parent.Attrs["title"] {
					t.Fatal("alert evidence is not joined to its alert")
				}
			case "defender.behavior_entity":
				parent := behaviors[a["behavior_id"].(string)]
				if r.Time != parent.Time || a["action_type"] != parent.Attrs["action_type"] || (a["account_upn"] != nil && a["account_upn"] != parent.Attrs["account_upn"]) {
					t.Fatal("behaviour entity is not joined to its observation")
				}
			case "defender.identity_info":
				upn := a["account_upn"].(string)
				id := a["identity_id"].(string)
				if identities[upn] || id == "" || (stable[upn] != "" && stable[upn] != id) || a["is_account_enabled"] != "true" {
					t.Fatal("identity snapshot has duplicate, unstable or incorrectly typed account state")
				}
				if _, ok := a["criticality_level"].(float64); !ok || a["source_providers"] != "AzureActiveDirectory" {
					t.Fatal("criticality and source-provider wire types differ from the pinned exporter")
				}
				identities[upn], stable[upn] = true, id
			case "defender.cloud_app_event":
				if _, ok := a["application_id"].(float64); !ok || a["is_admin_operation"] != "false" || !json.Valid([]byte(a["activity_objects"].(string))) {
					t.Fatal("cloud app attribute types differ from the pinned exporter")
				}
			case "defender.url_click_event":
				if a["workload"] != "Email" {
					t.Fatal("default passive observation lost its Email workload")
				}
				account, _ := a["account_upn"].(string)
				ip, _ := a["ip_address"].(string)
				assertPassiveURLObservation(t, r, account, ip)
			}
		}
		if len(identities) != len(world.Users) {
			t.Fatalf("snapshot covers %d users, want %d", len(identities), len(world.Users))
		}
		emit(now.Add(time.Minute))
		if len(out.logs) != 0 || !maps.Equal(out.collectors, registered) {
			t.Fatal("same poll replayed logs or did not publish collector intervals")
		}
	}
	eng.SetVolumeMultiplier(0)
	emit(start.Add(2 * 24 * time.Hour))
	if len(out.logs) != len(world.Users) {
		t.Fatal("zero event volume changed snapshot population or emitted extra records")
	}
	for _, r := range out.logs {
		if r.EventName != "defender.identity_info" {
			t.Fatalf("zero volume emitted %s", r.EventName)
		}
	}
	for event, fields := range catalogue {
		for _, field := range strings.Fields(fields) {
			if !seen[event][field] {
				t.Errorf("missing catalogue attribute %s on %s", field, event)
			}
		}
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig_test

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"testing"
	"time"

	exchange "github.com/rknightion/synthkit/internal/construct/graph2otel/exchange-config"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type batch struct {
	common.Emitter
	metrics    map[string]otlp.Metric
	logs       map[string][]otlp.LogRecord
	transports map[string]common.Transport
}

func (b *batch) Metric(m otlp.Metric) { b.metrics[m.Name] = m }
func (b *batch) Log(transport common.Transport, r otlp.LogRecord) {
	b.logs[r.EventName] = append(b.logs[r.EventName], r)
	b.transports[r.EventName] = transport
}

func tenant(t *testing.T, n int) *common.World {
	t.Helper()
	topology, err := common.ResolveTopology("fictional exchange fixture", common.TenantConfig{UserCount: &n})
	if err != nil {
		t.Fatal(err)
	}
	return topology.NewWorld()
}

func project(w *common.World, now time.Time) *batch {
	b := &batch{metrics: map[string]otlp.Metric{}, logs: map[string][]otlp.LogRecord{}, transports: map[string]common.Transport{}}
	exchange.ProjectInventory(&common.Tick{World: w, Now: now, Emitter: b})
	return b
}

var start = time.Date(2026, 12, 3, 12, 17, 0, 0, time.UTC)

func TestPinnedInventorySchema(t *testing.T) {
	// Descriptor and key sets only, from each pinned collector's testdata/signals.json.
	var want struct {
		Metrics []struct {
			Name, Unit, Kind string
			AttrKeys         []string
		}
		Logs []struct {
			EventName string
			AttrKeys  []string
		}
	}
	data, err := os.ReadFile("testdata/pinned-inventory-schema.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	b := project(tenant(t, 260), start)
	if len(b.metrics) != len(want.Metrics) || len(b.logs) != len(want.Logs) {
		t.Fatalf("emitted %d instruments and %d event names, want %d and %d", len(b.metrics), len(b.logs), len(want.Metrics), len(want.Logs))
	}
	for _, expected := range want.Metrics {
		m := b.metrics[expected.Name]
		if m.Name != expected.Name || m.Unit != expected.Unit || m.Description == "" || m.Kind != otlp.MetricGauge || expected.Kind != "gauge" || m.Monotonic || len(m.Numbers) == 0 {
			t.Errorf("descriptor mismatch for %s: %+v", expected.Name, m)
		}
		for _, p := range m.Numbers {
			if !slices.Equal(slices.Sorted(maps.Keys(p.Attrs)), expected.AttrKeys) || !p.Time.Equal(start) || !p.Start.IsZero() {
				t.Errorf("point outside pinned gauge shape for %s: %+v", m.Name, p)
			}
		}
	}
	// These conditional mapper fields are not exercised by the pinned goldens.
	mapperOnly := map[string][]string{
		"m365.exchange_connector":  {"recipient_domains"},
		"m365.exchange_mailbox":    {"forwarding_address"},
		"m365.exchange_org_config": {"message_recall_enabled"},
	}
	for _, expected := range want.Logs {
		if b.transports[expected.EventName] != common.TransportExchangeOnline || len(b.logs[expected.EventName]) == 0 {
			t.Errorf("wrong transport for %s", expected.EventName)
		}
		for _, r := range b.logs[expected.EventName] {
			if r.Body == "" || !r.Time.IsZero() || !r.ObservedTime.IsZero() || r.Severity == 0 {
				t.Errorf("wrong snapshot log: %+v", r)
			}
			for k, v := range r.Attrs {
				if !slices.Contains(expected.AttrKeys, k) && !slices.Contains(mapperOnly[r.EventName], k) {
					t.Errorf("unsourced key %s on %s", k, r.EventName)
				}
				switch val := v.(type) {
				case string:
					if val == "" {
						t.Errorf("empty %s on %s", k, r.EventName)
					}
				case float64:
					// JSON and report measurements use native OTLP doubles.
				default:
					t.Errorf("unexpected type %T for %s on %s", v, k, r.EventName)
				}
			}
		}
	}
}

func TestInventoryMailboxJoinsAndAggregates(t *testing.T) {
	w := tenant(t, 260)
	b := project(w, start)
	users := map[string]common.User{}
	for _, u := range w.Users {
		users[u.UPN] = u
	}
	var forwarded, archived int
	posture := map[string]map[string]any{}
	for _, r := range b.logs["m365.exchange_mailbox"] {
		a := r.Attrs
		upn, _ := a["primary_smtp_address"].(string)
		u, ok := users[upn]
		if !ok || a["user_principal_name"] != upn || a["external_directory_object_id"] != u.ID || a["display_name"] != u.DisplayName || posture[upn] != nil {
			t.Fatalf("invalid or duplicate world mailbox: %v", a)
		}
		posture[upn] = a
		if target, ok := a["forwarding_address"].(string); ok {
			forwarded++
			if users[target].ID == "" || target == upn || r.Severity != otlp.SeverityWarn || a["deliver_to_mailbox_and_forward"] != "true" {
				t.Errorf("incoherent forwarding: %+v", r)
			}
		}
		if a["archive_status"] != "None" {
			archived++
		}
	}
	if len(posture) != len(users) || b.total("m365.exchange.mailboxes") != float64(len(users)) {
		t.Fatal("census and mailbox twins do not cover the shared directory")
	}
	for _, p := range b.metrics["m365.exchange.mailboxes.setting_enabled"].Numbers {
		switch p.Attrs["setting"] {
		case "forwarding_configured", "deliver_and_forward":
			if p.Value != float64(forwarded) {
				t.Errorf("forwarding gauge disagrees with twins: %+v", p)
			}
		case "archive_enabled":
			if p.Value != float64(archived) {
				t.Errorf("archive gauge disagrees with twins: %+v", p)
			}
		}
	}
	if forwarded == 0 || archived == 0 {
		t.Fatal("fixture did not exercise forwarding and archive posture")
	}
}

func (b *batch) total(name string) float64 {
	var n float64
	for _, p := range b.metrics[name].Numbers {
		n += p.Value
	}
	return n
}

func TestInventoryOmissions(t *testing.T) {
	zero := project(tenant(t, 0), start)
	if _, found := zero.metrics["m365.exchange.mailboxes"]; found || len(zero.logs["m365.exchange_mailbox"]) != 0 {
		t.Fatal("empty inventory fabricated a mailbox census point or row")
	}
	settings := zero.metrics["m365.exchange.mailboxes.setting_enabled"].Numbers
	if len(settings) != 12 || zero.total("m365.exchange.mailboxes.setting_enabled") != 0 {
		t.Fatalf("empty inventory must still have the pinned measured-zero setting buckets: %v", settings)
	}
	for _, p := range settings {
		if p.Value != 0 {
			t.Errorf("nonzero empty-inventory setting: %+v", p)
		}
	}
	small := project(tenant(t, 12), start)
	if len(small.logs["m365.exchange_mailbox"]) != 12 {
		t.Fatal("no mailbox rows to check for omitted fields")
	}
	for _, r := range small.logs["m365.exchange_mailbox"] {
		assertOmitted(t, r, "forwarding_address", "forwarding_smtp_address", "issue_warning_quota", "prohibit_send_quota", "prohibit_send_receive_quota", "mailbox_plan", "item_count", "when_mailbox_created")
	}
	for _, r := range small.logs["m365.exchange_connector"] {
		switch r.Attrs["direction"] {
		case "outbound":
			assertOmitted(t, r, "require_tls", "sender_domains", "restrict_domains_to_certificate", "enhanced_filtering_test_mode")
			if r.Attrs["tls_settings"] != "CertificateValidation" {
				t.Errorf("outbound TLS posture: %v", r.Attrs)
			}
		case "inbound":
			assertOmitted(t, r, "recipient_domains", "tls_settings", "tls_sender_certificate_name", "smart_hosts")
			if r.Attrs["require_tls"] != "true" || r.Attrs["restrict_domains_to_certificate"] != "false" {
				t.Errorf("inbound TLS posture: %v", r.Attrs)
			}
		default:
			t.Errorf("unexpected connector direction: %v", r.Attrs)
		}
	}
	for _, p := range small.metrics["m365.exchange.org_config.setting_enabled"].Numbers {
		if p.Attrs["setting"] == "default_authentication_policy" || p.Attrs["setting"] == "activity_based_authentication_timeout_enabled" {
			t.Errorf("unmeasured org setting was projected as numeric: %+v", p)
		}
	}
}

func assertOmitted(t *testing.T, r otlp.LogRecord, keys ...string) {
	t.Helper()
	for _, k := range keys {
		if _, ok := r.Attrs[k]; ok {
			t.Errorf("%s: %s should be absent, got %v", r.EventName, k, r.Attrs[k])
		}
	}
}

func TestInventoryDomainsAndConnectors(t *testing.T) {
	w := tenant(t, 0)
	b := project(w, start)
	accepted := b.logs["m365.exchange_accepted_domain"]
	signing := b.logs["m365.exchange_dkim_config"]
	if len(accepted) != 1 || len(signing) != 1 || accepted[0].Attrs["domain"] != w.Domain || signing[0].Attrs["domain"] != w.Domain || signing[0].Attrs["status"] != "Valid" {
		t.Fatalf("accepted domain and signing do not describe the same tenant: %v, %v", accepted, signing)
	}
	// The pinned mapper fixture's custom verified domain is default, not initial.
	if got := accepted[0].Attrs["is_default_domain"]; got != "true" {
		t.Errorf("accepted domain is_default_domain = %q, want true", got)
	}
	if got := accepted[0].Attrs["is_initial_domain"]; got != "false" {
		t.Errorf("accepted domain is_initial_domain = %q, want false", got)
	}
	if want := fmt.Sprintf("accepted domain %q: type=Authoritative default=true initial=false", w.Domain); accepted[0].Body != want {
		t.Errorf("accepted domain body = %q, want %q", accepted[0].Body, want)
	}
	assertOmitted(t, signing[0], "last_checked", "key_creation_time", "rotate_on_date")
	if got := b.total("m365.exchange.accepted_domains"); got != 1 {
		t.Errorf("accepted domain count = %g", got)
	}
	if got := b.total("m365.exchange.dkim.signing"); got != 1 {
		t.Errorf("signing count = %g", got)
	}
	m := b.metrics["m365.exchange.connectors"]
	if len(m.Numbers) != 4 || b.total(m.Name) != float64(len(b.logs["m365.exchange_connector"])) {
		t.Fatalf("connector buckets do not cover both directions and states: %+v", m.Numbers)
	}
	for _, p := range m.Numbers {
		var count float64
		for _, r := range b.logs["m365.exchange_connector"] {
			if r.Attrs["direction"] == p.Attrs["direction"] && r.Attrs["enabled"] == p.Attrs["enabled"] {
				count++
			}
		}
		if count != p.Value {
			t.Errorf("connector bucket %+v disagrees with twins", p)
		}
	}
}

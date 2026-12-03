// SPDX-License-Identifier: AGPL-3.0-only

package entrapolicy_test

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/graph2otel/entra-policy"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capture struct {
	common.Emitter // Any call other than Metric and Log is unexpected.
	metrics        map[string]otlp.Metric
	logs           map[string][]otlp.LogRecord
}

func (c *capture) Metric(m otlp.Metric) {
	if _, exists := c.metrics[m.Name]; exists {
		panic("duplicate inventory instrument: " + m.Name)
	}
	c.metrics[m.Name] = m
}
func (c *capture) Log(transport common.Transport, r otlp.LogRecord) {
	if transport != common.TransportGraph {
		panic("not a Graph record")
	}
	c.logs[r.EventName] = append(c.logs[r.EventName], r)
}

func policyWorld(t *testing.T, seed string, secondSite bool) *common.World {
	t.Helper()
	users := 120
	sites := []common.SiteConfig{{Name: "office-a", Country: "GB", TimeZone: "Etc/UTC", Subnets: []string{"192.0.2.0/24", "2001:db8::/64"}}}
	if secondSite {
		sites = append(sites, common.SiteConfig{Name: "office-b", Country: "GB", TimeZone: "Etc/UTC", Subnets: []string{"198.51.100.0/24"}})
	}
	world, err := common.NewWorld(seed, common.TenantConfig{UserCount: &users, Sites: sites})
	if err != nil {
		t.Fatal(err)
	}
	return world
}

func sample(world *common.World, now time.Time) *capture {
	got := &capture{metrics: make(map[string]otlp.Metric), logs: make(map[string][]otlp.LogRecord)}
	entrapolicy.ProjectInventory(world, now, got)
	return got
}

func TestPinnedPolicySignalShapes(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 7, 0, 0, time.UTC)
	got := sample(policyWorld(t, "policy-test", true), now)

	fixture, err := os.Open("testdata/pinned-signals.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer fixture.Close()
	dec := json.NewDecoder(fixture)
	wantMetrics, wantLogs := 0, 0
	for {
		var contract struct {
			Metrics [][]json.RawMessage
			Logs    [][]json.RawMessage
		}
		if err := dec.Decode(&contract); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		for _, row := range contract.Metrics {
			wantMetrics++
			var name, unit, kind string
			var keys []string
			decodeRow(t, row, &name, &unit, &kind, &keys)
			m := got.metrics[name]
			if m.Unit != unit || kind != "gauge" || m.Kind != otlp.MetricGauge || len(m.Numbers) == 0 {
				t.Errorf("%s: no populated %s with unit %q: %+v", name, kind, unit, m)
			}
			for _, p := range m.Numbers {
				if !p.Time.Equal(now) || !p.Start.IsZero() {
					t.Errorf("%s: expected a gauge at collection time %v: %+v", name, now, p)
				}
				if !slices.Equal(slices.Sorted(maps.Keys(p.Attrs)), keys) {
					t.Errorf("%s: attributes %v, want %v", name, p.Attrs, keys)
				}
			}
		}
		for _, row := range contract.Logs {
			wantLogs++
			var name string
			var keys []string
			decodeRow(t, row, &name, &keys)
			if len(got.logs[name]) == 0 {
				t.Errorf("missing twin %s", name)
			}
			for _, record := range got.logs[name] {
				if record.Severity != otlp.SeverityInfo || record.Body == "" || !record.Time.IsZero() || !record.ObservedTime.IsZero() {
					t.Errorf("%s: not an Info snapshot with absent source time: %+v", name, record)
				}
				for k := range record.Attrs {
					// The mapper declares these optional keys beyond the signals fixture.
					if !slices.Contains(keys, k) && !((name == "entra.conditional_access_policy" || name == "entra.named_location") && k == "arrays_truncated") {
						t.Errorf("%s: unsourced key %q", name, k)
					}
				}
			}
		}
	}
	if len(got.metrics) != wantMetrics || len(got.logs) != wantLogs {
		t.Errorf("got %d instruments / %d events, want %d / %d", len(got.metrics), len(got.logs), wantMetrics, wantLogs)
	}

	// SetBool and SetStrs are string-valued at the pinned exporter boundary;
	// fields assigned a native boolean by the mapper remain native booleans.
	var hasFido bool
	for _, r := range got.logs["entra.auth_method_configuration"] {
		if r.Attrs["id"] == "Fido2" {
			hasFido = true
			if r.Attrs["include_target_ids"] != "all_users" || r.Attrs["include_targets_truncated"] != "false" || r.Attrs["include_target_count"] != float64(1) {
				t.Errorf("Fido2 target types or values differ: %v", r.Attrs)
			}
		}
	}
	if !hasFido {
		t.Error("missing Fido2 configuration")
	}
	for _, r := range got.logs["entra.named_location"] {
		switch r.Attrs["type"] {
		case "country":
			if _, ok := r.Attrs["is_trusted"]; ok {
				t.Error("country location has an IP trust setting")
			}
		case "ip":
			if _, ok := r.Attrs["is_trusted"].(bool); !ok {
				t.Error("missing native location trust flag")
			}
		}
	}
	for _, r := range got.logs["entra.cross_tenant_access_default"] {
		if r.Attrs["b2b_collab_inbound_users_target_ids"] != "AllUsers" || r.Attrs["b2b_direct_outbound_apps_access_type"] != "blocked" || r.Attrs["automatic_consent_inbound_allowed"] != "false" {
			t.Errorf("cross-tenant access source values differ: %v", r.Attrs)
		}
	}
	var combined bool
	for _, r := range got.logs["entra.auth_strength_policy"] {
		if strings.Contains(r.Attrs["allowed_combinations"].(string), "password,microsoftAuthenticatorPush") && r.Attrs["allowed_combination_count"].(float64) >= 1 {
			combined = true
		}
	}
	if !combined {
		t.Error("missing a source MFA combination")
	}
}

func TestPolicySharedWorldJoins(t *testing.T) {
	world := policyWorld(t, "policy-test", true)
	got := sample(world, time.Date(2026, 12, 3, 10, 7, 0, 0, time.UTC))
	wantCIDRs := make(map[string]bool)
	for _, site := range world.Sites {
		for _, prefix := range site.Subnets {
			wantCIDRs[prefix.String()] = true
		}
	}
	locationIDs := make(map[string]bool)
	for _, r := range got.logs["entra.named_location"] {
		locationIDs[r.Attrs["id"].(string)] = true
		for _, key := range []string{"ipv4_cidr_ranges", "ipv6_cidr_ranges"} {
			if cidrs, ok := r.Attrs[key].(string); ok {
				for cidr := range strings.SplitSeq(cidrs, ",") {
					if !wantCIDRs[cidr] {
						t.Errorf("unexpected or repeated location prefix: %q", cidr)
					}
					delete(wantCIDRs, cidr)
				}
			}
		}
	}
	if len(wantCIDRs) != 0 {
		t.Errorf("unprojected shared site prefixes: %v", wantCIDRs)
	}
	var pilot otlp.LogRecord
	for _, r := range got.logs["entra.conditional_access_policy"] {
		if r.Attrs["state"] == "enabledForReportingButNotEnforced" {
			pilot = r
		}
	}
	user, _ := pilot.Attrs["include_users"].(string)
	if !slices.ContainsFunc(world.Users, func(u common.User) bool { return u.ID == user && u.SiteID == world.Sites[0].ID }) {
		t.Errorf("pilot user %q does not belong to the first shared site", user)
	}
	locations, _ := pilot.Attrs["include_locations"].(string)
	for id := range strings.SplitSeq(locations, ",") {
		if !locationIDs[id] {
			t.Errorf("pilot references an unprojected location: %q", id)
		}
	}

	var unmeasured int
	for _, r := range got.logs["entra.related_tenant"] {
		if _, ok := r.Attrs["metrics_first_observed_date_time"]; !ok {
			unmeasured++
			for key := range r.Attrs {
				if strings.HasPrefix(key, "b2b_") || strings.HasPrefix(key, "app_b2b_") || strings.HasPrefix(key, "multi_tenant_app_") {
					t.Errorf("invented measurement %q for an unmeasured partner", key)
				}
			}
		}
	}
	if unmeasured != 1 {
		t.Errorf("unmeasured partners = %d, want 1", unmeasured)
	}
}

// These are scoped input witnesses at the emitter port, not F4 or dashboard results.
func TestPolicyInventoryScope(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	localWorld := policyWorld(t, "local-policy", true)
	foreignWorld := policyWorld(t, "foreign-policy", false)
	if localWorld.TenantID == foreignWorld.TenantID {
		t.Fatal("test requires distinct tenant scopes")
	}
	var defaultIDs []string
	for _, tc := range []struct {
		name    string
		world   *common.World
		devices bool
	}{
		{"two offices", localWorld, true},
		{"one office", foreignWorld, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := sample(tc.world, now)
			defaults := got.logs["entra.cross_tenant_access_default"]
			if len(defaults) != 1 {
				t.Fatalf("expected exactly one cross-tenant default, got %v", defaults)
			}
			id, _ := defaults[0].Attrs["id"].(string)
			if id == "" {
				t.Fatal("cross-tenant default lacks a policy identity")
			}
			defaultIDs = append(defaultIDs, id)
			value, present := defaults[0].Attrs["tenant_restrictions_devices_access_type"]
			if present != tc.devices || present && value != "blocked" {
				t.Errorf("devices restriction detail = %v (present %v), want blocked iff %v", value, present, tc.devices)
			}
			access := got.metrics["entra.cross_tenant_access.access"]
			devicePoints := 0
			for _, p := range access.Numbers {
				if p.Attrs["target_kind"] != "devices" {
					continue
				}
				devicePoints++
				if p.Value != 1 || p.Attrs["service"] != "tenant_restrictions" || p.Attrs["direction"] != "inbound" || p.Attrs["access_type"] != "blocked" {
					t.Errorf("unexpected devices point: %+v", p)
				}
			}
			if devicePoints > 1 || (devicePoints == 1) != tc.devices || len(access.Numbers) <= devicePoints {
				t.Errorf("devices points %d of %d access points, want exactly one devices point iff %v and other points in both scopes", devicePoints, len(access.Numbers), tc.devices)
			}

			var ip, country, reportOnly bool
			for _, r := range got.logs["entra.named_location"] {
				a := r.Attrs
				ip = ip || a["type"] == "ip" && a["is_trusted"] == true && a["ipv4_cidr_ranges"] == "192.0.2.0/24"
				_, trust := a["is_trusted"]
				country = country || a["type"] == "country" && !trust && a["country_lookup_method"] == "clientIpAddress" && a["countries"] == "GB"
			}
			for _, r := range got.logs["entra.conditional_access_policy"] {
				a := r.Attrs
				reportOnly = reportOnly || a["state"] == "enabledForReportingButNotEnforced" && a["client_app_types"] == "browser" && a["has_grant_controls"] == true
			}
			gauge := slices.ContainsFunc(got.metrics["entra.ca.policies.total"].Numbers, func(p otlp.NumberPoint) bool {
				return p.Attrs["state"] == "enabled_for_reporting_but_not_enforced" && p.Value == 1
			})
			if !ip || !country || !reportOnly || !gauge {
				t.Errorf("missing scoped selector input: IP %v, country %v, report-only detail %v, normalised gauge %v", ip, country, reportOnly, gauge)
			}

			for event, keys := range map[string][]string{
				"entra.auth_method_configuration": {"exclude_target_count", "exclude_target_ids", "exclude_targets_truncated"},
				"entra.conditional_access_policy": {"exclude_groups", "exclude_locations", "exclude_roles", "exclude_users", "include_roles", "template_id"},
				"entra.tenant_policy":             {"guest_user_role_id"},
			} {
				if len(got.logs[event]) == 0 {
					t.Errorf("missing %s snapshot for omission check", event)
				}
				for _, record := range got.logs[event] {
					for _, key := range keys {
						if _, present := record.Attrs[key]; present {
							t.Errorf("%s: unmodelled optional key %s", event, key)
						}
					}
				}
			}
		})
	}
	if len(defaultIDs) == 2 && defaultIDs[0] == defaultIDs[1] {
		t.Errorf("policy identity leaked across tenant scopes: %v", defaultIDs[0])
	}
}

func decodeRow(t *testing.T, row []json.RawMessage, dst ...any) {
	t.Helper()
	if len(row) != len(dst) {
		t.Fatal("invalid pinned fixture row length")
	}
	for i, raw := range row {
		if err := json.Unmarshal(raw, dst[i]); err != nil {
			t.Fatal(err)
		}
	}
}

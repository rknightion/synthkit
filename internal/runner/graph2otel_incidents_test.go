// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/failuremode"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const graphIncidentDecl = "timezone: UTC\n" + graph2otelDecl

const graphIncidentTenant = `    tenant:
      domain: example.org
      sites:
        - {name: North, country: GB, time_zone: Europe/London}
        - {name: South, country: GB, time_zone: Europe/London}
      trunks:
        - {name: Primary, site: North, fqdn: EDGE-A.EXAMPLE.ORG}
        - {name: Secondary, site: South, fqdn: edge-b.example.org}
`

func TestGraph2otelIncidentRuntime(t *testing.T) {
	reg := Catalog()
	res, err := blueprint.Load([]byte(graphIncidentDecl+graphIncidentTenant+`scenarios:
  - name: network
    effects:
      - {mode: site_network_degraded, target: 'site:*', intensity: 0.25}
      - {mode: trunk_sip_failure, target: 'trunk:*', intensity: 0.5}
incidents:
  - {kind: site_network_degraded, target: 'site:North', at: '10:00', for: 2m, intensity: 0.75}
  - {kind: trunk_sip_failure, target: 'trunk:edge-a.example.org', at: '10:00', for: 2m, intensity: 0.5}
  - {scenario: network, at: '11:00', for: 2m}
`), reg)
	if err != nil {
		t.Fatal(err)
	}
	r := New(Sinks{}, reg, Options{})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	site, trunk := failuremode.ModeSiteNetworkDegraded, failuremode.ModeTrunkSIPFailure
	eng := r.blueprintSet()[0].eng
	for _, tc := range []struct {
		at, mode, scope string
		want            float64
	}{
		{"09:59:59", site, "site:North", 0},
		{"10:00:00", site, "site:North", 0.75},
		{"10:00:00", site, "site:South", 0},
		{"10:00:00", site, "trunk:edge-a.example.org", 0},
		{"10:00:00", site, "", 0},
		{"10:00:00", trunk, "trunk:edge-a.example.org", 0.5},
		{"10:00:00", trunk, "trunk:edge-b.example.org", 0},
		{"10:01:59", trunk, "trunk:edge-a.example.org", 0.5},
		{"10:02:00", site, "site:North", 0},
		{"10:02:00", trunk, "trunk:edge-a.example.org", 0},
		{"11:00:00", site, "site:North", 0.25},
		{"11:00:00", site, "site:South", 0.25},
		{"11:00:00", trunk, "trunk:edge-a.example.org", 0.5},
		{"11:00:00", trunk, "trunk:edge-b.example.org", 0.5},
	} {
		at, err := time.Parse(time.RFC3339, "2026-12-07T"+tc.at+"Z")
		if err != nil {
			t.Fatal(err)
		}
		if active, got := eng.Eval(at, tc.mode, tc.scope); active != (tc.want != 0) || got != tc.want {
			t.Errorf("%s %s on %q: got (%v, %g), want intensity %g", tc.at, tc.mode, tc.scope, active, got, tc.want)
		}
	}
	for _, tc := range []struct{ mode, target, wantError string }{
		{site, "site:North", ""},
		{trunk, "trunk:edge-a.example.org", ""},
		{site, "site:Unknown", "unknown target"},
		{trunk, "site:North", "not declared on target"},
	} {
		err := r.ValidateRuntimeIncident(control.RuntimeIncident{Blueprint: res.Name, Mode: tc.mode, Target: tc.target, At: "12:00", For: "2m", Intensity: 1})
		checkGraphIncidentError(t, tc.mode+"/"+tc.target, err, tc.wantError)
	}

	// Reusing site names and trunk FQDNs in a different tenant does not share an incident engine.
	other, err := blueprint.Load([]byte(strings.Replace(graphIncidentDecl, "graph-smoke", "graph-second", 1)+graphIncidentTenant), reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.AddBlueprint(other); err != nil {
		t.Fatal(err)
	}
	r.ApplyControl(control.State{VolumeMultiplier: 1, ActiveScenarios: []string{res.Name + "/network"}})
	later := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for _, bp := range r.blueprintSet() {
		want := bp.name == res.Name
		if bp.eng.Active(later, site, "site:South") != want || bp.eng.Active(later, trunk, "trunk:edge-b.example.org") != want {
			t.Errorf("live wildcard scenario activity for %s must be %v on both axes", bp.name, want)
		}
	}
}

func TestGraph2otelIncidentAdmission(t *testing.T) {
	reg := Catalog()
	for _, tc := range []struct{ name, decl, suffix, wantError string }{
		{"unknown site", graph2otelDecl + graphIncidentTenant, graphIncident("site_network_degraded", "site:Unknown"), "unknown target"},
		{"unknown trunk", graph2otelDecl + graphIncidentTenant, graphIncident("trunk_sip_failure", "trunk:unknown.example.org"), "unknown target"},
		{"noncanonical trunk", graph2otelDecl + graphIncidentTenant, graphIncident("trunk_sip_failure", "trunk:EDGE-A.EXAMPLE.ORG"), "unknown target"},
		{"wrong named axis", graph2otelDecl + graphIncidentTenant, graphIncident("trunk_sip_failure", "site:North"), "not declared on target"},
		{"wrong scenario wildcard axis", graph2otelDecl + graphIncidentTenant, `scenarios:
  - name: wrong
    effects: [{mode: trunk_sip_failure, target: 'site:*'}]
`, "not declared on axis"},
		{"disabled integration", graph2otelDecl + "    enabled: false\n", graphIncident("site_network_degraded", "site:*"), "no incident targets"},
		{"no trunks", graph2otelDecl + "    tenant: {trunks: []}\n", graphIncident("trunk_sip_failure", ""), "no incident targets"},
		{"fanned worlds", strings.Replace(graph2otelDecl, "  - name: prod\n", "  - name: prod\n  - name: test\n", 1) + graphIncidentTenant + "    for_each_env: true\n", "", "environment fan-out is not supported"},
		{"single fanned world", graph2otelDecl + graphIncidentTenant + "    envs: [prod]\n", "", "environment fan-out is not supported"},
		{"site collision", graph2otelDecl + strings.Replace(graphIncidentTenant, "name: South", "name: north", 1), "", "name must be unique"},
		{"trunk collision", graph2otelDecl + strings.Replace(graphIncidentTenant, "fqdn: edge-b.example.org", "fqdn: edge-a.example.org", 1), "", "fqdn must be a unique hostname"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := blueprint.Load([]byte(tc.decl+tc.suffix), reg)
			checkGraphIncidentError(t, tc.name, err, tc.wantError)
		})
	}
	t.Run("runtime empty wildcard", func(t *testing.T) {
		res, err := blueprint.Load([]byte(graph2otelDecl+"    tenant: {trunks: []}\n"), reg)
		if err != nil {
			t.Fatal(err)
		}
		r := New(Sinks{}, reg, Options{})
		if err := r.AddBlueprint(res); err != nil {
			t.Fatal(err)
		}
		err = r.ValidateRuntimeIncident(control.RuntimeIncident{Blueprint: res.Name, Mode: failuremode.ModeTrunkSIPFailure, Target: "trunk:*", At: "12:00", For: "2m", Intensity: 1})
		checkGraphIncidentError(t, "empty wildcard", err, "no incident targets")
	})
}

func TestGraph2otelDefaultIncidentTargets(t *testing.T) {
	// Build's seed includes the integration kind, not just the blueprint name or label.
	world, err := common.NewWorld("graph-smoke:graph2otel", common.TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	site := failuremode.SiteScope(world.Sites[0].Name)
	trunk := failuremode.TrunkScope(world.Trunks[0].FQDN)
	reg := Catalog()
	res, err := blueprint.Load([]byte(graphIncidentDecl+`    teams_network: {enabled: true}
label: not-the-seed
incidents:
  - {kind: site_network_degraded, target: '`+site+`', at: '10:00', for: 2m}
  - {kind: trunk_sip_failure, target: '`+trunk+`', at: '10:00', for: 2m}
`), reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics := otlp.NewMetrics("", "", "", true)
	metrics.Capture = true
	r := New(Sinks{OTLPMetrics: metrics}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	if err := r.RunOnce(t.Context(), at); err != nil {
		t.Fatal(err)
	}
	eng := r.blueprintSet()[0].eng
	if !eng.Active(at, failuremode.ModeSiteNetworkDegraded, site) || !eng.Active(at, failuremode.ModeTrunkSIPFailure, trunk) {
		t.Fatal("seeded default targets were not active in the runner")
	}
	for _, res := range metrics.Captured() {
		for _, m := range res.Metrics {
			for _, p := range m.Numbers {
				if p.Attrs["tenant_id"] == world.TenantID {
					return
				}
			}
		}
	}
	t.Fatal("runner did not emit for the tenant derived from the full declaration seed")
}

func graphIncident(mode, target string) string {
	return fmt.Sprintf("incidents:\n  - {kind: %s, target: %q, at: '10:00', for: 2m}\n", mode, target)
}

func checkGraphIncidentError(t *testing.T, name string, err error, want string) {
	t.Helper()
	if (want == "" && err != nil) || (want != "" && (err == nil || !strings.Contains(err.Error(), want))) {
		t.Errorf("%s: error = %v, want %q", name, err, want)
	}
}

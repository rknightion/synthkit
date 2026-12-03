// SPDX-License-Identifier: AGPL-3.0-only

package blueprint

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/shape"
)

type scopedNetworkTestConfig struct{}

func (*scopedNetworkTestConfig) FailureTargets() []failuremode.Target {
	return []failuremode.Target{
		{Name: failuremode.SiteScope("north"), Axis: failuremode.AxisSite},
		{Name: failuremode.SiteScope("south"), Axis: failuremode.AxisSite},
		{Name: failuremode.TrunkScope("sbc-a.example.com"), Axis: failuremode.AxisTrunk},
		{Name: failuremode.TrunkScope("sbc-b.example.com"), Axis: failuremode.AxisTrunk},
	}
}

// Exercise declaration-supplied scopes through Load and the same Eval used by constructs.
// The graph2otel declaration uses this registry seam; its own topology binding is separate.
func TestScheduledSiteAndTrunkScopes(t *testing.T) {
	reg := core.NewRegistry()
	reg.RegisterConstruct(core.ConstructReg{
		Kind: "test_network", Group: core.GroupIntegration, Scope: core.ScopeBlueprint,
		NewConfig: func() any { return &scopedNetworkTestConfig{} },
		Build:     func(any, *fixture.Set) (core.Construct, error) { return nil, nil },
		FailureModes: []failuremode.Mode{
			{Name: failuremode.ModeSiteNetworkDegraded, Axis: failuremode.AxisSite},
			{Name: failuremode.ModeTrunkSIPFailure, Axis: failuremode.AxisTrunk},
		},
	})
	bp, err := Load([]byte(`name: scoped-network
timezone: UTC
environments: [{name: demo}]
integrations: {test_network: {}}
incidents:
  - {kind: site_network_degraded, target: "site:north", at: "10:00", for: 2m, intensity: 0.5}
  - {kind: trunk_sip_failure, target: "trunk:sbc-a.example.com", at: "10:00", for: 2m, intensity: 0.75}
  - {kind: site_network_degraded, target: "site:*", at: "11:00", for: 2m, intensity: 0.25}
  - {kind: trunk_sip_failure, target: "trunk:*", at: "11:00", for: 2m, intensity: 0.25}
`), reg)
	if err != nil {
		t.Fatal(err)
	}
	eng := shape.New("UTC", bp.Incidents)
	start := time.Date(2026, time.July, 1, 10, 0, 0, 0, time.UTC)
	for _, family := range []struct {
		mode, selected, sibling, otherAxis string
		intensity                          float64
	}{
		{"site_network_degraded", "site:north", "site:south", "trunk:sbc-a.example.com", 0.5},
		{"trunk_sip_failure", "trunk:sbc-a.example.com", "trunk:sbc-b.example.com", "site:north", 0.75},
	} {
		t.Run(family.mode, func(t *testing.T) {
			for _, window := range []struct {
				offset            time.Duration
				selected, sibling float64
			}{
				{-time.Second, 0, 0},
				{0, family.intensity, 0},
				{2*time.Minute - time.Second, family.intensity, 0},
				{2 * time.Minute, 0, 0},
				{time.Hour, 0.25, 0.25},
				{time.Hour + 2*time.Minute, 0, 0},
			} {
				for scope, want := range map[string]float64{
					family.selected:  window.selected,
					family.sibling:   window.sibling,
					family.otherAxis: 0,
					"":               0,
				} {
					active, intensity := eng.Eval(start.Add(window.offset), family.mode, scope)
					if active != (want > 0) || intensity != want {
						t.Errorf("%s at offset %s: Eval = (%t, %v), want (%t, %v)", scope, window.offset, active, intensity, want > 0, want)
					}
				}
			}
		})
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	voiceFixture      = "../../e2e/fixtures/graph2otel-voice-coverage.yaml"
	teamsSiteID       = "dashboard/teams/variable/site/metric/teams.streams"
	teamsSitesID      = "dashboard/teams/variable/sites/metric/teams.streams"
	teamsStreams      = "teams_streams_total"
	teamsAvailability = "graph2otel_collector_availability"
)

func captureTeamsSiteInputs(t *testing.T, c catalogue, start time.Time) observation {
	t.Helper()
	raw, err := os.ReadFile(voiceFixture)
	if err != nil {
		t.Fatal(err)
	}
	// Opt in only for this capture. The ordinary voice fixture and its other
	// coverage checks run unchanged; this capture cannot qualify any panel.
	reg := runner.Catalog()
	bp, err := blueprint.Load(append(raw, []byte("\n    selfobs_collectors: {enabled: true}\n")...), reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics := otlp.NewMetrics("", "", "", true)
	metrics.Capture = true
	run := runner.New(runner.Sinks{OTLPMetrics: metrics}, reg, runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for i := range 181 {
		if err := run.RunOnce(ctx, start.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("site input tick %d: %v", i, err)
		}
	}
	var selected []otlp.MetricResource
	for _, frame := range metrics.Captured() {
		var instruments []otlp.Metric
		for _, m := range frame.Metrics {
			switch m.Name {
			case "teams.streams":
				// Only emitted string site labels can become options.
				m.Numbers = slices.DeleteFunc(slices.Clone(m.Numbers), func(p otlp.NumberPoint) bool {
					site, _ := p.Attrs["site"].(string)
					return site == ""
				})
			case "graph2otel.collector.availability":
				// Expected interval, other collectors and non-available points
				// cannot supply this voice tenant's Call Records root input.
				if m.Kind != otlp.MetricGauge {
					t.Fatalf("%s is not a native gauge", m.Name)
				}
				m.Numbers = slices.DeleteFunc(slices.Clone(m.Numbers), func(p otlp.NumberPoint) bool {
					return p.Attrs["io.m7kni.exporter.collector.name"] != "teams.call_records" || p.Value != 1
				})
			default:
				continue
			}
			instruments = append(instruments, m)
		}
		if len(instruments) != 0 {
			frame.Metrics = instruments
			selected = append(selected, frame)
		}
	}
	inputs, err := observed(c, voiceTenant, selected, nil)
	if err != nil {
		t.Fatal(err)
	}
	return inputs.observation
}

// Only the two pinned picker requirements use this scoped capture. In
// particular, a failed option witness must not fall back to generic matching.
func withTeamsSitePickers(c catalogue, inputs observation, fallback inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		choice, tenantMatcher := variableTenantUnbound, ".*"
		switch r.id {
		case teamsSiteID:
		case teamsSitesID:
			choice, tenantMatcher = variableTenantExact, "$tenant"
		default:
			return fallback(r)
		}
		if r.context == nil {
			return false, nil
		}
		sel, key, err := scopedVariablePlan(c, r.context.wrapper)
		if errors.Is(err, errScopedVariableUnsupported) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if sel.op != teamsStreams || sel.typ != vector || sel.window != "" || key != "site" ||
			!slices.Equal(sel.matchers, []matcher{{"tenant_id", "=~", tenantMatcher}}) {
			return false, nil
		}
		options, err := inputs.scopedLabelValues(c, r.context, voiceTenant, choice)
		if errors.Is(err, errScopedVariableUnsupported) {
			return false, nil
		}
		return len(options) != 0, err
	}
}

func checkTeamsSitePickerRemovals(t *testing.T, c catalogue, pending fs.FS, reqs []requirement, baseline inputWitness, inputs observation) {
	t.Helper()
	for _, tc := range []struct {
		name, series string
		wrongTenant  bool
		want         []string
	}{
		{"removed_call_records_availability", teamsAvailability, false, []string{teamsSitesID}},
		{"wrong_tenant_availability", teamsAvailability, true, []string{teamsSitesID}},
		{"removed_streams", teamsStreams, false, []string{teamsSiteID, teamsSitesID}},
		{"wrong_tenant_streams", teamsStreams, true, []string{teamsSiteID, teamsSitesID}},
	} {
		t.Run("actual_teams_site_input/"+tc.name, func(t *testing.T) {
			control := observation{points: maps.Clone(inputs.points)}
			delete(control.points, tc.series)
			if tc.wrongTenant {
				for _, row := range inputs.points[tc.series] {
					other := maps.Clone(row)
					other["tenant_id"] = fixtureTenant
					control.points[tc.series] = append(control.points[tc.series], other)
				}
			}
			// Change only the two picker branches. All other verdicts must
			// stay exactly as they were in the full ratchet.
			problems := checkPending(pending, reqs, withTeamsSitePickers(c, control, baseline))
			var ids []string
			for _, problem := range problems {
				msg := problem.Error()
				if !strings.HasSuffix(msg, ": uncovered and not pending in teams-call-metrics.json") {
					t.Fatal(problem)
				}
				id, _, _ := strings.Cut(msg, " (")
				ids = append(ids, id)
				t.Logf("site input control correctly failed: %v", problem)
			}
			slices.Sort(ids)
			if !slices.Equal(ids, tc.want) {
				t.Fatalf("unexpected uncovered inputs: got %v, want %v", ids, tc.want)
			}
		})
	}
}

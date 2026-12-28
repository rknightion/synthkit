// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestGraph2otelEntraSelection(t *testing.T) {
	const active = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	const held = "bbbbbbbb-bbbb-8bbb-abbb-bbbbbbbbbbbb"
	reg := Catalog()
	for _, decl := range []string{
		"    entra_signin: {enabled: false, unknown_field: true}\n",
		"    entra_apps: {enabled: false, unknown_field: true}\n",
	} {
		if _, err := blueprint.Load([]byte(graph2otelDecl+decl), reg); err == nil || !strings.Contains(err.Error(), "unknown_field") {
			t.Fatalf("strict load accepted or misdiagnosed %q: %v", decl, err)
		}
	}
	selected := loadGraph2otelCase(t, reg, "signin-selected", active, "    entra_signin: {enabled: true}\n    entra_directory: {enabled: true}\n    selfobs_collectors: {enabled: true}\n")
	control := loadGraph2otelCase(t, reg, "signin-disabled", held, `    entra_signin: {enabled: false}
    entra_risk: {enabled: true}
    entra_directory: {enabled: false}
    entra_apps: {enabled: true}
    entra_policy: {enabled: true}
    entra_governance: {enabled: true}
    selfobs_collectors: {enabled: true}
`)
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	run := New(Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	for _, bp := range []*blueprint.Resolved{selected, control} {
		if err := run.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for _, offset := range []time.Duration{0, 0, 1, 5, 10, 15, 35, 60} {
		if err := run.RunOnce(t.Context(), start.Add(offset*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	var censusPolls int
	gotIntervals := map[string]map[string]float64{active: {}, held: {}}
	for _, res := range metrics.Captured() {
		for _, m := range res.Metrics {
			switch {
			case m.Name == "graph2otel.collector.expected_interval":
				for _, p := range m.Numbers {
					id, _ := p.Attrs["tenant_id"].(string)
					if gotIntervals[id] == nil {
						t.Fatalf("interval for undeclared tenant: %v", p.Attrs)
					}
					gotIntervals[id][p.Attrs["io.m7kni.exporter.collector.name"].(string)] = p.Value
				}
			case strings.HasPrefix(m.Name, "graph2otel.collection.") || strings.HasPrefix(m.Name, "io.m7kni.exporter.collector."):
				t.Errorf("advertising an interval invented a completed poll: %s", m.Name)
			case strings.HasPrefix(m.Name, "entra."):
				if !maps.Equal(res.Attrs, map[string]any{"service.name": "graph2otel"}) {
					t.Errorf("Entra metric resource attributes: %v", res.Attrs)
				}
				for _, p := range m.Numbers {
					if m.Name == "entra.directory.objects.total" && p.Attrs["type"] == "service_principal" {
						// Three ordinary pairs, the agent blueprint and a resource principal.
						if p.Value != 5 {
							t.Errorf("service principal census = %v, want 5", p.Value)
						}
						censusPolls++
					}
					if p.Attrs["tenant_id"] != active {
						t.Errorf("Entra point outside selected tenant: %s %v", m.Name, p.Attrs)
					}
				}
				for _, p := range m.ExpHistograms {
					if p.Attrs["tenant_id"] != active {
						t.Errorf("Entra histogram outside selected tenant: %s %v", m.Name, p.Attrs)
					}
				}
				for _, p := range m.Histograms {
					t.Errorf("unexpected explicit Entra histogram: %s %v", m.Name, p.Attrs)
				}
			}
		}
	}
	if censusPolls != 6 {
		t.Errorf("directory snapshots = %d, want six distinct due ticks", censusPolls)
	}
	wantActive := map[string]float64{
		"entra.deleted_items": 1800, "entra.devices": 900, "entra.directory_counts": 300,
		"entra.domains": 900, "entra.groups": 300, "entra.licensing": 900,
		"entra.mfa_registration": 3600, "entra.organization": 900, "entra.privileged_groups": 300,
		"entra.signin_activity": 3600, "entra.syncerrors": 21600, "entra.users": 900,
		"entra.signins.interactive": 300, "entra.signins.non_interactive.blob": 300,
		"entra.signins.service_principal.blob": 300, "entra.signins.managed_identity.blob": 300,
		"entra.signins.microsoft_service_principal": 300, "entra.graph_activity": 300,
	}
	wantHeld := map[string]float64{
		"entra.risk": 900, "entra.app_ownership": 21600,
		"entra.conditional_access": 900, "entra.secure_score": 3600,
	}
	if !maps.Equal(gotIntervals[active], wantActive) || !maps.Equal(gotIntervals[held], wantHeld) {
		t.Errorf("selected intervals = %v, held intervals = %v", gotIntervals[active], gotIntervals[held])
	}
	seen := map[string]bool{}
	for _, res := range logs.Captured() {
		for _, record := range res.Records {
			if record.EventName == "graph2otel.startup" {
				continue
			}
			if !maps.Equal(res.Attrs, map[string]any{"service.name": "graph2otel", "graph2otel.event_domain": "entra"}) || record.Attrs["tenant_id"] != active {
				t.Fatalf("business event outside selected Entra envelope: %s %v %v", record.EventName, res.Attrs, record.Attrs)
			}
			seen[record.EventName] = true
		}
	}
	for _, want := range []string{"entra.signin", "entra.graph_activity", "entra.user_registration", "entra.app_signin_activity"} {
		if !seen[want] {
			t.Errorf("registered selection did not emit %s", want)
		}
	}
}

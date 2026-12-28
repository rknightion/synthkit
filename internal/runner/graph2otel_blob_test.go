// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestGraph2otelBlobDerivation(t *testing.T) {
	reg := Catalog()
	const tenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	const graph = "entra.graph_activity"
	const collector = "io.m7kni.exporter.collector.name"
	bp := loadGraph2otelCase(t, reg, "blob-derivation", "", `    tenant:
      id: `+tenant+`
      domain: tenant.example.com
      user_count: 512
      sites: [{name: office, country: GB, time_zone: UTC}]
    entra_signin: {enabled: true}
    selfobs_exporter: {enabled: true}
`)
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	r := New(Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	if err := r.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	emitted, gated := map[string]float64{}, map[string]float64{}
	read := 0
	// Sample each poll and the intervening cached export. The seeded tenant
	// supplies both timely records and delayed sign-ins over this hour.
	for i := range 24 {
		now := start.Add(time.Duration(i/2*5+i%2) * time.Minute)
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		age := map[string]float64{}
		observed := logs.Captured()
		for _, frame := range observed[read:] {
			for _, rec := range frame.Records {
				if rec.Attrs["ingest_transport"] != "blob" {
					continue
				}
				var name string
				switch rec.EventName {
				case graph:
					name = graph
				case "entra.signin":
					switch rec.Attrs["sign_in_event_types"] {
					case "nonInteractiveUser":
						name = "entra.signins.non_interactive.blob"
					case "managedIdentity":
						name = "entra.signins.managed_identity.blob"
					case "servicePrincipal":
						name = "entra.signins.service_principal.blob"
						if rec.Attrs["app_display_name"] == "Example Platform Service" {
							name = "entra.signins.microsoft_service_principal"
						}
					default:
						t.Fatalf("unexpected blob sign-in type: %v", rec.Attrs["sign_in_event_types"])
					}
				default:
					continue
				}
				elapsed := now.Sub(rec.Time)
				if elapsed > 20*time.Minute {
					gated[name]++
					continue
				}
				emitted[name]++
				if old, ok := age[name]; !ok || elapsed.Seconds() < old {
					age[name] = elapsed.Seconds()
				}
			}
		}
		read = len(observed)
		frames := metrics.Captured()
		if len(frames) != i+1 {
			t.Fatalf("tick %d: got %d metric resources", i, len(frames))
		}
		paths := map[string]bool{}
		got := map[string]map[string]float64{}
		for _, m := range frames[i].Metrics {
			if m.Name == "entra.graph_activity.endpoint_requests" {
				for _, p := range m.Numbers {
					paths[p.Attrs["normalized_path"].(string)] = true
				}
			}
			key, ok := strings.CutPrefix(m.Name, "graph2otel.blob.")
			if !ok {
				continue
			}
			if got[key] != nil {
				t.Fatalf("duplicate %s", m.Name)
			}
			got[key] = map[string]float64{}
			for _, p := range m.Numbers {
				name, _ := p.Attrs[collector].(string)
				if _, duplicate := got[key][name]; duplicate || name == "" || !maps.Equal(p.Attrs, map[string]any{"tenant_id": tenant, collector: name}) || !p.Time.Equal(now) {
					t.Fatalf("bad %s point: %+v", m.Name, p)
				}
				switch key {
				case "metric_emitted", "metric_gated":
					assertExporterCounter(t, m, p, start, now, "{record}")
				case "event_age", "endpoint_paths":
					unit := "s"
					if key == "endpoint_paths" {
						unit = "{path}"
					}
					if m.Kind != otlp.MetricGauge || m.Unit != unit || !p.Start.IsZero() {
						t.Fatalf("invalid %s gauge: %+v", key, p)
					}
				default:
					t.Fatalf("unconfigured blob diagnostic %s", m.Name)
				}
				got[key][name] = p.Value
			}
		}
		if i == 0 && len(got) == 0 {
			t.Fatal("missing blob diagnostics for active Graph and sign-in collectors")
		}
		wantPaths := map[string]float64{}
		if _, fresh := age[graph]; fresh {
			wantPaths[graph] = float64(len(paths))
		}
		for k, want := range map[string]map[string]float64{"metric_emitted": emitted, "metric_gated": gated, "event_age": age, "endpoint_paths": wantPaths} {
			if !maps.Equal(got[k], want) {
				t.Fatalf("tick %d: %s got %v, want %v", i, k, got[k], want)
			}
		}
	}
	if len(gated) == 0 || len(emitted) != 5 {
		t.Fatalf("expected delayed sign-ins and all five deriving collectors: gated %v, emitted %v", gated, emitted)
	}
}

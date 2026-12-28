// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestRegisteredTVMInventory(t *testing.T) {
	cat := pinnedCatalogue(t)
	start := time.Date(2026, 12, 21, 1, 13, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, settings string
		devices, apps  int
	}{
		{"independent", "    defender_tvm: {enabled: true}\n", 8, 1},
		{"empty roster", "    defender_tvm: {enabled: true}\n    device_count: 0\n", 0, 1},
		{"disabled", "    defender_tvm: {enabled: false}\n    entra_directory: {enabled: true}\n    defender_device_state: {enabled: true}\n", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := runner.Catalog()
			bp, err := blueprint.Load([]byte(`name: tvm-office
environments:
  - name: prod
integrations:
  graph2otel:
    tenant: {id: `+fixtureTenant+`, user_count: 10}
`+tc.settings), reg)
			if err != nil {
				t.Fatal(err)
			}
			metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
			metrics.Capture, logs.Capture = true, true
			run := runner.New(runner.Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				run.DrainQueues(ctx)
			})
			if err := run.AddBlueprint(bp); err != nil {
				t.Fatal(err)
			}
			for _, at := range []time.Time{start, start.Add(time.Hour), start.Add(6 * time.Hour)} {
				if err := run.RunOnce(t.Context(), at); err != nil {
					t.Fatal(err)
				}
			}
			got, err := observed(cat, fixtureTenant, metrics.Captured(), logs.Captured())
			if err != nil {
				t.Fatal(err)
			}
			for name, n := range map[string]int{"defender.software": 6 * tc.devices, "defender.secure_config": tc.devices, "defender.exposure_graph_node": tc.devices + 2*tc.apps, "defender.exposure_graph_edge": tc.apps, "defender.oauth_app": tc.apps} {
				if rows := len(got.records[name]); rows != 2*n {
					t.Errorf("%s: got %d records, want %d", name, rows, 2*n)
				}
			}
			for _, r := range catalogueRequirements(cat) {
				if r.signal.family != "defender-tvm" {
					continue
				}
				name := r.signal.name
				present := len(got.catalogue.metrics[name])+len(got.catalogue.logs[name]) > 0
				want := tc.devices > 0 || tc.apps > 0 && (strings.HasPrefix(name, "defender.exposure_graph") || strings.HasPrefix(name, "defender.oauth_app"))
				if present != want {
					t.Errorf("%s present=%t, want %t", name, present, want)
				}
				if !want {
					continue
				}
				covered, err := got.catalogue.catalogueWitness(r)
				if tc.devices == 0 && name == "defender.exposure_graph_node" {
					// An app-only census must fail the office device-key contract.
					if covered || err == nil || err.Error() != "missing attribute aad_device_id" {
						t.Fatalf("app-only nodes supplied a device key: %t, %v", covered, err)
					}
					continue
				}
				if err != nil || covered != (len(deviceCatalogueGaps[name]) == 0) {
					t.Errorf("%s: unexpected coverage %t: %v", name, covered, err)
				}
				if covered {
					without := got.withoutEvents(name)
					if r.signal.kind != "log" {
						without = got.withoutInstrument(cat, name)
					}
					if ok, err := without.catalogue.catalogueWitness(r); ok || err != nil {
						t.Errorf("%s removal: got %t, %v", name, ok, err)
					}
				}
			}
		})
	}
}

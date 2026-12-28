// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Cross-check the real producers independently of the per-collector input
// matrix. The same five switches affect different schedules. Unselectable
// sources keep polling throughout, including while every switch is off.
func TestGraph2otelStockCollectorAccounting(t *testing.T) {
	const name = "graph2otel-small-tenant"
	reg := Catalog()
	raw, err := os.ReadFile("../../blueprints/" + name + ".yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Add one SIP endpoint to exercise the health read as well as the list.
	data := strings.Replace(string(raw), "    voice:\n", "    voice:\n      sip_devices: [{key: lobby, site: North}]\n", 1)
	bp, err := blueprint.Load([]byte(data), reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	r := New(Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, Options{SendShards: 1})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	if err := r.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	areas := r.Graph2otelAreas()
	if len(areas) != 5 {
		t.Fatalf("got %d runtime areas", len(areas))
	}
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	roster := accountingRoster(t)
	type totals struct {
		collectorVolume
		polls, fetched, mapped, filtered, dropped, empty int
	}
	last := map[string]totals{}
	var atLog, requests int
	enabled := true
	for i, step := range []struct {
		minute        int
		active, quiet bool
	}{
		{0, false, false}, {1, true, false}, {2, true, false}, // First mute, off-grid edge, cache.
		{3, false, false}, {60, true, false}, {61, true, false}, // On-grid resume.
		{120, false, false}, {121, true, false}, // Warm a normal poll before resuming.
		{1560, true, true}, {3000, true, false}, // Daily sources, empty windows and partial scans.
	} {
		resume := !enabled && step.active
		if enabled != step.active {
			for _, a := range areas {
				if _, err := r.SetGraph2otelArea(t.Context(), name, a.Area, step.active); err != nil {
					t.Fatal(err)
				}
			}
			enabled = step.active
		}
		state := control.DefaultState()
		if step.quiet {
			state.VolumeMultiplier = 0
		}
		r.ApplyControl(state)
		now := start.Add(time.Duration(step.minute) * time.Minute)
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		frames := metrics.Captured()
		if len(frames) != i+1 {
			t.Fatalf("minute %d: %d metric frames", step.minute, len(frames))
		}
		var actualLogs, offeredLogs, actualPoints, offeredPoints, gotRequests, teams, sip int
		witnesses := map[string]int{}
		hunts := map[string]bool{}
		batches := logs.Captured()
		for _, b := range batches[atLog:] {
			for _, rec := range b.Records {
				witnesses[rec.EventName]++
				switch rec.EventName {
				case "graph2otel.startup":
					continue
				case "m365.team":
					teams++
				case "m365.teams.sip_device":
					sip++
				case "defender.secure_config", "defender.exposure_graph_node", "defender.exposure_graph_edge", "defender.vulnerability":
					hunts[rec.EventName] = true
				case "defender.oauth_app":
					hunts[rec.EventName+rec.Attrs["privilege_level"].(string)] = true
				case "defender.software":
					status, _ := rec.Attrs["end_of_support_status"].(string)
					hunts[rec.EventName+status] = true
				}
				actualLogs++
			}
		}
		atLog = len(batches)
		// The inventory is below the partition cap. Each nonempty query
		// cohort above requires a twin request in addition to its summary.
		requests += len(hunts)
		current := map[string]totals{}
		for _, m := range frames[i].Metrics {
			if strings.HasSuffix(m.Name, ".http.client.request.duration") {
				for _, h := range m.Histograms {
					gotRequests += int(h.Count)
				}
			}
			if (!strings.HasPrefix(m.Name, "graph2otel.") && !strings.HasPrefix(m.Name, "io.m7kni.exporter.")) || strings.HasPrefix(m.Name, "graph2otel.blob.") {
				actualPoints += len(m.Numbers) + len(m.Histograms) + len(m.ExpHistograms)
			}
			for _, p := range m.Numbers {
				c, _ := p.Attrs[entraCollectorKey].(string)
				if c == "" {
					continue
				}
				v := current[c]
				switch m.Name {
				case "graph2otel.collector.availability":
				case "graph2otel.collection.outcomes":
					v.polls += int(p.Value)
					if p.Attrs["result"] == "empty" {
						v.empty += int(p.Value)
					}
				case "graph2otel.record.outcomes":
					switch p.Attrs["outcome"] {
					case "fetched":
						v.fetched += int(p.Value)
					case "mapped":
						v.mapped += int(p.Value)
					case "filtered":
						v.filtered += int(p.Value)
					case "dropped":
						v.dropped += int(p.Value)
					}
				case "graph2otel.ingest.source_records", "graph2otel.ingest.emitted_points":
					// A source first visible after its muted window has no cold traffic.
					if p.Attrs["traffic_class"] == "cold_start_backfill" && (!startsWithBackfill(c) || i > 0 && last[c].polls == 0) {
						t.Errorf("minute %d: unexpected backfill from %s", step.minute, c)
					}
					switch p.Attrs["signal"] {
					case "metric":
						v.metrics += int(p.Value)
					case "log":
						v.logs += int(p.Value)
					default:
						v.source += int(p.Value)
					}
				default:
					continue
				}
				current[c] = v
			}
		}
		if enabled && len(current) != 177 || !enabled && (len(current) == 0 || len(current) >= 177) {
			t.Fatalf("minute %d: %d visible collectors", step.minute, len(current))
		}
		for c, v := range current {
			prev := last[c]
			reads := v.polls - prev.polls
			rows, points, events := v.source-prev.source, v.metrics-prev.metrics, v.logs-prev.logs
			if v.source != v.fetched || v.fetched != v.mapped+v.dropped+v.filtered || reads < 0 || reads > 1 || rows < 0 || events < 0 || points < 0 ||
				(reads == 0 || v.empty > prev.empty) && rows != 0 || reads == 0 && !resume && events+points != 0 {
				t.Errorf("minute %d: %s prior %+v now %+v", step.minute, c, prev, v)
			}
			if reads > 0 {
				requests += requestsPerRead(roster[c])
				switch c {
				case "intune.hardware_inventory":
					requests += (witnesses["intune.device_hardware"] + 19) / 20
				case "intune.endpoint_analytics":
					requests += (witnesses["intune.device_endpoint_analytics"] + 19) / 20
				case "intune.malware":
					requests += witnesses["intune.device_malware_state"]
				case "intune.scripts":
					requests += 3 // Windows, macOS and health scripts.
				case "entra.access_reviews":
					requests += 3 * witnesses["entra.access_review"]
				case "purview.ediscovery_case_health":
					requests += 10 // Four reads for each of two cases and two hold-source lists.
				case "defender.mdo_rules":
					// Six rules, seven policies, five referenced by enabled rules.
					if rows != 13 || v.filtered-prev.filtered != 5 || events != 8 {
						t.Errorf("minute %d: rule join fetched %d, filtered %d, offered %d logs", step.minute, rows, v.filtered-prev.filtered, events)
					}
				case "defender.mdo_policies":
					if rows != 7 || events != 7 {
						t.Errorf("minute %d: policy census fetched %d, offered %d logs", step.minute, rows, events)
					}
				case "m365.teams":
					requests += 3 * teams // Summary, apps and channels per team.
				case "teams.sip_devices":
					if sip != 1 || rows != 1 {
						t.Fatalf("minute %d: got %d SIP devices, %d rows", step.minute, sip, rows)
					}
					requests += sip // One health check per SIP device.
				}
			}
			offeredLogs += events
			offeredPoints += points
			last[c] = v
		}
		t.Logf("minute %d: active %d logs %d/%d points %d/%d requests %d/%d", step.minute, len(current), offeredLogs, actualLogs, offeredPoints, actualPoints, gotRequests, requests)
		if offeredLogs != actualLogs || offeredPoints > actualPoints || i == 0 && offeredPoints != actualPoints || gotRequests != requests {
			t.Errorf("minute %d: handoff or request count does not match the source observations", step.minute)
		}
	}
}

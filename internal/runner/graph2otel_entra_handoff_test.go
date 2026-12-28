// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const entraCollectorKey = "io.m7kni.exporter.collector.name"

type entraDelivery struct {
	at      time.Time
	metrics []otlp.Metric
	logs    []otlp.LogRecord
}

func entraHandoffRunner(t *testing.T) (*Runner, func(int, bool) entraDelivery) {
	t.Helper()
	const name = "blob-derivation"
	reg := Catalog()
	bp := loadGraph2otelCase(t, reg, name, "", `    tenant:
      id: aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa
      domain: tenant.example.com
      user_count: 512
      sites: [{name: office, country: GB, time_zone: UTC}]
    entra_signin: {enabled: true}
    selfobs_collectors: {enabled: true}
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
	active := true
	var mi, li int
	return r, func(minute int, on bool) entraDelivery {
		t.Helper()
		if active != on {
			row, err := r.SetGraph2otelArea(t.Context(), name, "entra-signin", on)
			if err != nil || !row.Pending {
				t.Fatalf("minute %d: toggle %+v (%v)", minute, row, err)
			}
			active = on
		}
		d := entraDelivery{at: start.Add(time.Duration(minute) * time.Minute)}
		if err := r.RunOnce(t.Context(), d.at); err != nil {
			t.Fatal(err)
		}
		ms, ls := metrics.Captured(), logs.Captured()
		for _, m := range ms[mi:] {
			d.metrics = append(d.metrics, m.Metrics...)
		}
		for _, l := range ls[li:] {
			for _, row := range l.Records {
				if strings.HasPrefix(row.EventName, "entra.") {
					d.logs = append(d.logs, row)
				}
			}
		}
		mi, li = len(ms), len(ls)
		if !on && len(d.logs) != 0 {
			t.Fatal("muted Entra area emitted logs")
		}
		return d
	}
}

// Sign-in events share one name across five collectors. The platform service
// and the tenant service both use the servicePrincipal event type.
func entraLogSource(r otlp.LogRecord) string {
	switch r.EventName {
	case "entra.directory_audit":
		return "entra.directory_audits"
	case "entra.signin":
		switch r.Attrs["sign_in_event_types"] {
		case "interactiveUser":
			return "entra.signins.interactive"
		case "nonInteractiveUser":
			return "entra.signins.non_interactive.blob"
		case "managedIdentity":
			return "entra.signins.managed_identity.blob"
		case "servicePrincipal":
			if r.Attrs["app_display_name"] == "Example Platform Service" {
				return "entra.signins.microsoft_service_principal"
			}
			return "entra.signins.service_principal.blob"
		}
	}
	return r.EventName
}

func TestGraph2otelMutedFirstWindow(t *testing.T) {
	_, tick := entraHandoffRunner(t)
	tick(0, false) // The first source window is consumed while muted.
	resumed := tick(15, true)
	const source = "entra.signins.interactive"
	var rows, logs int
	for _, record := range resumed.logs {
		if entraLogSource(record) == source {
			logs++
			if resumed.at.Sub(record.Time) >= 5*time.Minute {
				rows++
			}
		}
	}
	if rows == 0 || logs != rows+1 {
		t.Fatalf("want a scheduled window and a resume sample, got %d rows, %d logs", rows, logs)
	}
	counts := map[string]int{}
	for _, m := range resumed.metrics {
		if m.Name != "graph2otel.ingest.source_records" && m.Name != "graph2otel.ingest.emitted_points" {
			continue
		}
		for _, p := range m.Numbers {
			if p.Attrs[entraCollectorKey] != source {
				continue
			}
			if phase := p.Attrs["traffic_class"]; phase != "steady_state" {
				t.Errorf("%s: %s after a muted first window has phase %v, want steady_state", source, m.Name, phase)
			}
			if m.Name == "graph2otel.ingest.source_records" || p.Attrs["signal"] == "log" {
				counts[m.Name] += int(p.Value)
			}
		}
	}
	if counts["graph2otel.ingest.source_records"] != rows || counts["graph2otel.ingest.emitted_points"] != logs {
		t.Errorf("got %v, want %d scheduled rows and %d log handoffs", counts, rows, logs)
	}
}

func TestGraph2otelEntraResumeSourceRows(t *testing.T) {
	_, tick := entraHandoffRunner(t)
	first := tick(0, true)
	tick(1, false)
	// All ten sources are due at +15m. The youngest scheduled window ends
	// five minutes ago. The resume sample is less than one minute old.
	resume := tick(15, true)
	ordinary, edge := map[string]int{}, map[string]int{}
	for _, d := range []entraDelivery{first, resume} {
		for _, r := range d.logs {
			c := entraLogSource(r)
			age := d.at.Sub(r.Time)
			switch {
			case age >= 5*time.Minute:
				ordinary[c]++
			case d.at.Equal(resume.at) && age >= time.Second && age < time.Minute:
				edge[c]++
			default:
				t.Fatalf("%s: unexpected event age %s", c, age)
			}
		}
	}
	if len(edge) != 10 {
		t.Fatalf("expected a fresh sample per collector: %v", edge)
	}
	rows, offers, polls := map[string]float64{}, map[string]float64{}, map[string]float64{}
	outcomes := map[[2]string]float64{}
	for _, m := range resume.metrics {
		for _, p := range m.Numbers {
			c, _ := p.Attrs[entraCollectorKey].(string)
			switch m.Name {
			case "graph2otel.collection.outcomes":
				polls[c] += p.Value
			case "graph2otel.ingest.source_records":
				rows[c] += p.Value
			case "graph2otel.record.outcomes":
				outcomes[[2]string{c, p.Attrs["outcome"].(string)}] += p.Value
			case "graph2otel.ingest.emitted_points":
				if p.Attrs["signal"] == "log" {
					offers[c] += p.Value
				}
			}
		}
	}
	for _, c := range slices.Sorted(maps.Keys(edge)) {
		if edge[c] != 1 || polls[c] != 2 || offers[c] != float64(ordinary[c]+1) {
			t.Errorf("%s: polls %g, scheduled logs %d, resume logs %d, log handoffs %g", c, polls[c], ordinary[c], edge[c], offers[c])
		}
		n, ok := rows[c]
		fetched, mapped, emitted := outcomes[[2]string{c, "fetched"}], outcomes[[2]string{c, "mapped"}], outcomes[[2]string{c, "emitted"}]
		if !ok || n != float64(ordinary[c]) || fetched != n || mapped != n || emitted != n {
			t.Errorf("%s: source_records = %g, outcomes fetched/mapped/emitted = %g/%g/%g, want %d scheduled rows", c, n, fetched, mapped, emitted, ordinary[c])
		}
	}
}

func TestGraph2otelGraphActivityFreshHandoffs(t *testing.T) {
	const graph = "entra.graph_activity"
	run, tick := entraHandoffRunner(t)
	previous := map[string]float64{}
	order := map[string][]string{}
	var lastVolume, totalLogs float64
	for _, minute := range []int{0, 1, 5, 6, 10, 11, 12, 15} {
		if minute == 5 || minute == 6 {
			state := control.DefaultState()
			if minute == 5 {
				state.VolumeMultiplier = 0
			}
			run.ApplyControl(state)
		}
		// Mute across a scheduled read, resume off-grid with a single new
		// activity and read the standing series again before the next poll.
		active := minute != 6 && minute != 10
		d := tick(minute, active)
		if !active {
			for _, m := range d.metrics {
				if strings.HasPrefix(m.Name, graph+".") {
					t.Fatalf("minute %d: muted activity produced %s", minute, m.Name)
				}
			}
			continue
		}
		var logs int
		for _, r := range d.logs {
			if r.EventName == graph {
				logs++
			}
		}
		totalLogs += float64(logs)
		current := map[string]float64{}
		paths := map[string]bool{}
		blob := map[string]float64{}
		var volume, offeredLogs, emptyPolls float64
		fresh := 0
		for _, m := range d.metrics {
			if strings.HasPrefix(m.Name, graph+".") {
				var keys []string
				var observations float64
				record := func(attrs map[string]any, start, at time.Time, n float64) {
					t.Helper()
					key := m.Name + fmt.Sprint(attrs)
					if _, dup := current[key]; dup || !at.Equal(d.at) || start.IsZero() || n <= 0 || n < previous[key] {
						t.Fatalf("minute %d: duplicate, stale or regressed %s", minute, key)
					}
					observations += n
					current[key] = n
					keys = append(keys, key)
					if n > previous[key] {
						fresh++
					}
				}
				for _, p := range m.Numbers {
					record(p.Attrs, p.Start, p.Time, p.Value)
					if m.Name == graph+".endpoint_requests" {
						paths[p.Attrs["normalized_path"].(string)] = true
					}
				}
				for _, p := range m.ExpHistograms {
					record(p.Attrs, p.Start, p.Time, float64(p.Count))
				}
				if observations != totalLogs {
					t.Fatalf("minute %d: %s has %g cumulative observations for %g Graph logs", minute, m.Name, observations, totalLogs)
				}
				if old := order[m.Name]; len(keys) < len(old) || !slices.Equal(old, keys[:len(old)]) {
					t.Fatalf("minute %d: %s series lost or reordered", minute, m.Name)
				}
				order[m.Name] = keys
				continue
			}
			for _, p := range m.Numbers {
				if p.Attrs[entraCollectorKey] != graph {
					continue
				}
				switch m.Name {
				case "graph2otel.ingest.emitted_points":
					switch p.Attrs["signal"] {
					case "metric":
						volume += p.Value
					case "log":
						offeredLogs += p.Value
					}
				case "graph2otel.collection.outcomes":
					if p.Attrs["result"] == "empty" {
						emptyPolls += p.Value
					}
				case "graph2otel.blob.metric_emitted", "graph2otel.blob.endpoint_paths", "graph2otel.blob.event_age":
					blob[m.Name] = p.Value
				}
			}
		}
		if len(order) != 4 || len(current) < len(previous) || offeredLogs != totalLogs || blob["graph2otel.blob.metric_emitted"] != totalLogs {
			t.Fatalf("minute %d: incomplete Graph exports: series %d, log offers %g, logs %g, diagnostics %v", minute, len(current), offeredLogs, totalLogs, blob)
		}
		switch minute {
		case 0:
			if logs == 0 || len(order[graph+".request.duration"]) < 2 || len(order[graph+".response.size"]) < 2 {
				t.Fatal("need both GET and POST histogram series")
			}
		case 1, 5, 12:
			if logs != 0 || fresh != 0 || minute == 5 && emptyPolls != 1 {
				t.Fatalf("minute %d: expected cached values, logs %d, fresh %d, empty polls %g", minute, logs, fresh, emptyPolls)
			}
		case 11:
			if logs != 1 || fresh != 4 || fresh == len(current) {
				t.Fatalf("resume: logs %d, fresh %d of %d", logs, fresh, len(current))
			}
		}
		// A positive batch adds one blob counter, an age gauge and a lifetime
		// path gauge. Cached diagnostic counters add no handoff.
		diagnostics := 0
		if logs > 0 {
			diagnostics = 3
			if len(blob) != 3 || blob["graph2otel.blob.endpoint_paths"] != float64(len(paths)) {
				t.Errorf("minute %d: diagnostics %v, want %d lifetime paths", minute, blob, len(paths))
			}
		}
		if delta := volume - lastVolume; delta != float64(fresh+diagnostics) {
			t.Errorf("minute %d: Graph activity metric handoffs = %g, want %d changed series + %d diagnostics", minute, delta, fresh, diagnostics)
		}
		previous, lastVolume = current, volume
	}
}

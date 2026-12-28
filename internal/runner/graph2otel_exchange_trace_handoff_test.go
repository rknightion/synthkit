// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"maps"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/control"
)

// graph2otel a9f64b76 messagetrace.emitVolume offers both counters for
// each observed status. A missing size still seeds that status's byte total.
func TestGraph2otelExchangeTraceFreshHandoffs(t *testing.T) {
	const trace = "m365.message_trace"
	const tenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	reg := Catalog()
	bp := loadGraph2otelCase(t, reg, "mail-handoffs", "", `    tenant:
      id: `+tenant+`
      user_count: 100
      sites: [{name: office, country: GB, time_zone: UTC}]
    exchange_trace: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: true}
`)
	run, take := newGraph2otelWireCapture(t, reg)
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	messages, sizes := map[string]float64{}, map[string]float64{}
	var delivered, lastVolume float64
	// Quiet the second poll only. Then sample office hours until a poll
	// updates one delivery status while retaining another on the wire.
	for _, minute := range []int{0, 1, 10, 11, 20, 30, 40, 50, 60, 70, 80, 90, 100, 110, 120} {
		if minute == 10 || minute == 11 {
			s := control.DefaultState()
			if minute == 10 {
				s.VolumeMultiplier = 0
			}
			run.ApplyControl(s)
		}
		at := start.Add(time.Duration(minute) * time.Minute)
		if err := run.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		frames := take()
		touched := map[string]bool{}
		for _, batch := range graph2otelWireLogs(t, frames) {
			for _, row := range batch {
				if row.EventName != trace {
					continue
				}
				status := graph2otelString(row.Attributes, "status")
				touched[status] = true
				messages[status]++
				sizes[status] += pstnWireAttr(row.Attributes, "size").GetDoubleValue()
				delivered++
			}
		}
		if (minute == 0 && len(touched) == 0) || ((minute%10 != 0 || minute == 10) && len(touched) != 0) {
			t.Fatalf("minute %d: unexpected trace statuses %v", minute, touched)
		}
		var volume, logs, rows, empty, success float64
		got := map[string]map[string]float64{}
		for _, m := range graph2otelWireMetrics(t, frames) {
			switch m.Name {
			case trace + ".messages", trace + ".bytes":
				byStatus := map[string]float64{}
				var last string
				for _, p := range m.GetSum().GetDataPoints() {
					status := graph2otelString(p.Attributes, "status")
					if len(byStatus) > 0 && status <= last || p.TimeUnixNano != uint64(at.UnixNano()) || p.StartTimeUnixNano != uint64(start.Add(-25*time.Minute).UnixNano()) || graph2otelString(p.Attributes, "tenant_id") != tenant {
						t.Fatalf("minute %d: invalid %s status order, tenant or clock", minute, m.Name)
					}
					last = status
					byStatus[status] = p.GetAsDouble()
				}
				got[m.Name] = byStatus
			case "graph2otel.ingest.emitted_points", "graph2otel.ingest.source_records", "graph2otel.collection.outcomes":
				for _, p := range m.GetSum().GetDataPoints() {
					if graph2otelString(p.Attributes, "io.m7kni.exporter.collector.name") != trace {
						continue
					}
					switch m.Name {
					case "graph2otel.ingest.emitted_points":
						switch graph2otelString(p.Attributes, "signal") {
						case "metric":
							volume += p.GetAsDouble()
						case "log":
							logs += p.GetAsDouble()
						}
					case "graph2otel.ingest.source_records":
						rows += p.GetAsDouble()
					case "graph2otel.collection.outcomes":
						switch graph2otelString(p.Attributes, "result") {
						case "empty":
							empty += p.GetAsDouble()
						case "success":
							success += p.GetAsDouble()
						}
					}
				}
			}
		}
		if !maps.Equal(got[trace+".messages"], messages) || !maps.Equal(got[trace+".bytes"], sizes) {
			t.Fatalf("minute %d: cumulative counters %v, want messages %v and bytes %v", minute, got, messages, sizes)
		}
		if logs != delivered || rows != delivered || empty != float64(min(1, minute/10)) || success+empty != float64(1+minute/10) {
			t.Fatalf("minute %d: %g deliveries, %g log offers, %g source rows, %g successful and %g empty polls", minute, delivered, logs, rows, success, empty)
		}
		if delta := volume - lastVolume; delta != float64(2*len(touched)) {
			t.Errorf("minute %d: message trace metric handoffs = %g, want %d (%d of %d statuses observed)", minute, delta, 2*len(touched), len(touched), len(messages))
		}
		lastVolume = volume
		if len(touched) > 0 && len(touched) < len(messages) {
			return
		}
	}
	t.Fatal("fixture never observed a partial status update")
}

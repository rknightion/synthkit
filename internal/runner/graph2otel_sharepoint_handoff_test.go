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

func TestGraph2otelSharePointCollectorHandoffs(t *testing.T) {
	const tenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	const settings, storage = "m365.sharepoint_settings", "m365.storage"
	reg := Catalog()
	bp := loadGraph2otelCase(t, reg, "sharepoint-handoffs", "", `    tenant:
      id: `+tenant+`
      domain: tenant.example.com
      user_count: 2
      sites: [{name: office, country: GB, time_zone: UTC}]
    m365_sharepoint: {enabled: true}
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
	var read int
	var census map[[3]string]float64
	// One policy, two personal drives and one shared library. Jumping from
	// one to six hours coalesces the missed settings polls into one refresh.
	for i, step := range []struct {
		after                     time.Duration
		policyPolls, storagePolls float64
		policyLogs, driveLogs     int
	}{{0, 1, 1, 1, 3}, {time.Minute, 1, 1, 0, 0}, {time.Hour, 2, 1, 1, 0}, {6 * time.Hour, 3, 2, 1, 3}} {
		now := start.Add(step.after)
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		frames := logs.Captured()
		policyLogs, drives := 0, map[string]bool{}
		for _, frame := range frames[read:] {
			for _, rec := range frame.Records {
				if !rec.ObservedTime.Equal(now) || rec.Attrs["tenant_id"] != tenant {
					t.Fatalf("%s: invalid log time or tenant: %+v", step.after, rec)
				}
				switch rec.EventName {
				case settings:
					policyLogs++
				case "m365.drive_storage":
					id, _ := rec.Attrs["site_id"].(string)
					if id == "" || drives[id] {
						t.Fatalf("%s: missing or duplicate drive %q", step.after, id)
					}
					drives[id] = true
				default:
					t.Fatalf("unexpected event %s", rec.EventName)
				}
			}
		}
		read = len(frames)
		if policyLogs != step.policyLogs || len(drives) != step.driveLogs {
			t.Fatalf("%s: got %d settings and %d drive logs, want %d and %d", step.after, policyLogs, len(drives), step.policyLogs, step.driveLogs)
		}

		resources := metrics.Captured()
		if len(resources) != i+1 {
			t.Fatalf("%s: got %d metric resources", step.after, len(resources))
		}
		gauges := map[[3]string]float64{}
		want := map[[2]string]float64{
			{settings, "metric"}: 10 * step.policyPolls, {storage, "metric"}: 14 * step.storagePolls,
			{settings, "log"}: step.policyPolls, {storage, "log"}: 3 * step.storagePolls,
			// storage.go records the two latest tenant usage rows as well as the three drives.
			{settings, "source"}: step.policyPolls, {storage, "source"}: 5 * step.storagePolls,
		}
		for _, m := range resources[i].Metrics {
			for _, p := range m.Numbers {
				switch {
				case strings.HasPrefix(m.Name, "m365."):
					drive, _ := p.Attrs["drive_type"].(string)
					quota, _ := p.Attrs["quota_state"].(string)
					key := [3]string{m.Name, drive, quota}
					if _, dup := gauges[key]; dup || m.Kind != otlp.MetricGauge || !p.Time.Equal(now) || p.Attrs["tenant_id"] != tenant {
						t.Fatalf("%s: invalid standing gauge %v", step.after, key)
					}
					gauges[key] = p.Value
				case m.Name == "graph2otel.ingest.emitted_points" || m.Name == "graph2otel.ingest.source_records":
					collector, _ := p.Attrs["io.m7kni.exporter.collector.name"].(string)
					signal, _ := p.Attrs["signal"].(string)
					if m.Name == "graph2otel.ingest.source_records" {
						signal = "source"
					}
					key := [2]string{collector, signal}
					expected, ok := want[key]
					if !ok || p.Attrs["tenant_id"] != tenant || !p.Time.Equal(now) || !p.Start.Equal(start) {
						t.Fatalf("%s: invalid or duplicate %s point %+v", step.after, m.Name, p)
					}
					if p.Value != expected {
						t.Errorf("%s: %s cumulative %s count = %g, want %g", step.after, collector, signal, p.Value, expected)
					}
					delete(want, key)
				}
			}
		}
		if len(want) != 0 {
			t.Fatalf("%s: missing handoffs %v", step.after, want)
		}
		if i == 0 {
			// Ten settings, used and total bytes for each drive class and five quota buckets per class.
			settingsPoints := 0
			for key := range gauges {
				if strings.HasPrefix(key[0], "m365.sharepoint.") {
					settingsPoints++
				}
			}
			if settingsPoints != 10 || len(gauges) != 24 {
				t.Fatalf("unexpected gauge census: %v", gauges)
			}
			census = gauges
		} else if !maps.Equal(census, gauges) {
			t.Fatalf("%s: standing gauges changed: %v", step.after, gauges)
		}
	}
}

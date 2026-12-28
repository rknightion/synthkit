// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"archive/zip"
	"bytes"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// The healthy writer and successful report jobs still publish explicit
// zero counters. Blob diagnostics instead require actual derived records.
func checkMainExporter(t *testing.T, c catalogue, reqs []requirement, frames []otlp.MetricResource, in capture, baseline inputWitness, withCapture func(capture) inputWitness) {
	t.Helper()
	targets := map[string]string{
		"graph2otel.otlp.delivery.export_failures":      "464/C",
		"graph2otel.otlp.delivery.force_flush_failures": "465/A",
		"graph2otel.otlp.delivery.shutdown_failures":    "466/A",
		"graph2otel.otlp.logs.dropped_records":          "469/A",
		"graph2otel.report_job.bytes":                   "504/A",
		"graph2otel.report_job.throttle_exhausted":      "505/A",
		"graph2otel.blob.endpoint_paths":                "536/A",
		"graph2otel.blob.event_age":                     "537/A",
		"graph2otel.blob.metric_emitted":                "540/A",
		"graph2otel.blob.metric_gated":                  "540/B",
	}
	for _, frame := range frames {
		for _, m := range frame.Metrics {
			if targets[m.Name] == "" {
				continue
			}
			for _, p := range m.Numbers {
				if m.Name == "graph2otel.report_job.bytes" {
					report, _ := p.Attrs["report_name"].(string)
					if m.Kind != otlp.MetricGauge || m.Unit != "By" || !p.Start.IsZero() || p.Attrs["tenant_id"] != fixtureTenant || report == "" || len(p.Attrs) != 2 || !(p.Value > 0) || math.IsInf(p.Value, 0) || p.Value != math.Trunc(p.Value) {
						t.Fatalf("invalid report ZIP measurement %g at %s", p.Value, p.Time)
					}
				} else if strings.HasPrefix(m.Name, "graph2otel.blob.") {
					if !(p.Value > 0) || math.IsInf(p.Value, 0) || p.Attrs["tenant_id"] != fixtureTenant || p.Attrs["io.m7kni.exporter.collector.name"] == nil {
						t.Fatalf("%s: invalid blob reading %g at %s", m.Name, p.Value, p.Time)
					}
				} else if p.Value != 0 {
					t.Fatalf("%s: healthy capture recorded %g at %s, want zero", m.Name, p.Value, p.Time)
				}
			}
		}
	}
	for name, panel := range targets {
		t.Run("exporter_removal/"+name, func(t *testing.T) {
			removed := withCapture(in.withoutInstrument(c, name))
			want := map[string]bool{"catalogue/metric/" + name: true, "dashboard/main/panel-" + panel + "/metric/" + name: true}
			for _, r := range reqs {
				if !want[r.id] {
					continue
				}
				if ok, err := baseline(r); !ok || err != nil {
					t.Fatalf("%s: missing native input: %v", r.id, err)
				}
				if ok, err := removed(r); ok || err != nil {
					t.Fatalf("%s: removed input still witnessed or invalid: %t, %v", r.id, ok, err)
				}
				delete(want, r.id)
			}
			if len(want) != 0 {
				t.Fatalf("missing pinned exporter requirements %v", want)
			}
		})
	}
}

// Rebuild the first application report from the observed log rows. These
// fixture fields need no CSV quoting. Pin the bytes on the very same export
// as the dashboard selection, independently of the producer's ZIP helper.
func checkReportArchive(t *testing.T, start time.Time, metrics []otlp.MetricResource, logs []otlp.LogResource) {
	t.Helper()
	var csv strings.Builder
	csv.WriteString("DisplayName,ApplicationId,Platform,Publisher,InstalledDeviceCount,FailedDeviceCount,NotApplicableDeviceCount,NotInstalledDeviceCount,PendingInstallDeviceCount\n")
	apps := 0
	for _, frame := range logs {
		for _, r := range frame.Records {
			if r.EventName != "intune.app_install_status" || !r.ObservedTime.Equal(start) {
				continue
			}
			a := r.Attrs
			if a["tenant_id"] != fixtureTenant {
				t.Fatal("foreign report row")
			}
			fmt.Fprintf(&csv, "%s,%s,%s,%s,%s,%s,%s,%s,%s\n", a["app_name"], a["app_id"], a["platform_code"], a["publisher"], a["installed_device_count"], a["failed_device_count"], a["not_applicable_device_count"], a["not_installed_device_count"], a["pending_install_device_count"])
			apps++
		}
	}
	if apps != 4 {
		t.Fatalf("first report has %d apps, want four", apps)
	}
	var archive bytes.Buffer
	z := zip.NewWriter(&archive)
	entry, err := z.Create("export.csv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(csv.String())); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	var count int
	for _, frame := range metrics {
		for _, m := range frame.Metrics {
			if m.Name != "graph2otel.report_job.bytes" {
				continue
			}
			for _, p := range m.Numbers {
				if p.Time.Equal(start) && p.Attrs["report_name"] == "AppInstallStatusAggregate" {
					count++
					if p.Value != float64(archive.Len()) {
						t.Fatalf("first application report measured %g bytes, want %d", p.Value, archive.Len())
					}
				}
			}
		}
	}
	if count != 1 {
		t.Fatalf("first application report has %d ZIP measurements, want one", count)
	}
	t.Logf("panel 504/A: AppInstallStatusAggregate, %d apps, %d compressed bytes at %s", apps, archive.Len(), start)
}

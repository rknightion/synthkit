// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Build an independent single-entry ZIP from the captured synthetic
// catalogue. These fixture app names and ids need no CSV escaping.
func capturedReportSize(t *testing.T, csv string) float64 {
	t.Helper()
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	entry, err := z.Create("export.csv")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(csv)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return float64(buf.Len())
}

func TestGraph2otelReportArchiveBytes(t *testing.T) {
	const tenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	for _, count := range []int{0, 64} {
		t.Run(fmt.Sprintf("selected_%d", count), func(t *testing.T) {
			reg := Catalog()
			bp := loadGraph2otelCase(t, reg, "report-size", "", fmt.Sprintf(`    tenant:
      id: %s
      domain: tenant.example.com
      user_count: 64
      sites: [{name: office, country: GB, time_zone: UTC}]
    device_count: %d
    intune_config: {enabled: true}
    intune_updates: {enabled: true}
    intune_platform: {enabled: true}
    selfobs_exporter: {enabled: true}
`, tenant, count))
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
			var previous map[string]float64
			var read int
			for i, d := range []time.Duration{0, time.Minute, 6 * time.Hour} {
				now := start.Add(d)
				if err := r.RunOnce(t.Context(), now); err != nil {
					t.Fatal(err)
				}
				var csv strings.Builder
				csv.WriteString("DisplayName,ApplicationId,Platform,Publisher,InstalledDeviceCount,FailedDeviceCount,NotApplicableDeviceCount,NotInstalledDeviceCount,PendingInstallDeviceCount\n")
				frames := logs.Captured()
				apps := 0
				for _, frame := range frames[read:] {
					for _, rec := range frame.Records {
						if rec.EventName != "intune.app_install_status" {
							continue
						}
						a := rec.Attrs
						fmt.Fprintf(&csv, "%s,%s,%s,%s,%s,%s,%s,%s,%s\n", a["app_name"], a["app_id"], a["platform_code"], a["publisher"], a["installed_device_count"], a["failed_device_count"], a["not_applicable_device_count"], a["not_installed_device_count"], a["pending_install_device_count"])
						apps++
					}
				}
				read = len(frames)
				got, completed, source := map[string]float64{}, map[string]float64{}, map[string]float64{}
				states := map[string]float64{}
				var policyID, policy, version string
				for _, m := range metrics.Captured()[i].Metrics {
					for _, p := range m.Numbers {
						name, _ := p.Attrs["report_name"].(string)
						switch m.Name {
						case "graph2otel.report_job.bytes":
							if _, dup := got[name]; dup || name == "" || p.Value <= 0 || !p.Time.Equal(now) || !p.Start.IsZero() || m.Unit != "By" || m.Kind != otlp.MetricGauge || !maps.Equal(p.Attrs, map[string]any{"tenant_id": tenant, "report_name": name}) {
								t.Fatalf("invalid report bytes: %+v", p)
							}
							got[name] = p.Value
						case "graph2otel.report_job.jobs":
							if p.Attrs["result"] == "completed" {
								completed[name] = p.Value
							}
						case "graph2otel.ingest.source_records":
							c, _ := p.Attrs["io.m7kni.exporter.collector.name"].(string)
							source[c] += p.Value
						case "intune.feature_update_summary.devices":
							states[p.Attrs["update_deployment_state"].(string)] = p.Value
							policyID = p.Attrs["policy_id"].(string)
							policy = p.Attrs["policy_name"].(string)
							version = p.Attrs["feature_update_version"].(string)
						}
					}
				}
				if len(got) == 0 {
					t.Fatal("completed Intune reports missing measured ZIP bytes")
				}
				if i == 1 {
					if !maps.Equal(previous, got) || apps != 0 || completed["AppInstallStatusAggregate"] != 1 {
						t.Fatalf("cached export changed report: %v -> %v", previous, got)
					}
					continue
				}
				previous = got
				if apps != 4 || got["AppInstallStatusAggregate"] != capturedReportSize(t, csv.String()) {
					t.Fatalf("app report bytes %v for %d captured apps, want %v", got, apps, capturedReportSize(t, csv.String()))
				}
				if len(states) != 3 || !strings.Contains(version, ",") {
					t.Fatalf("incomplete feature policy: %v %q", states, version)
				}
				feature := fmt.Sprintf("PolicyId,PolicyName,FeatureUpdateVersion,CountDevicesInProgressStatus,CountDevicesErrorStatus,CountDevicesSuccessStatus\n%s,%s,\"%s\",%.0f,%.0f,%.0f\n", policyID, policy, version, states["in_progress"], states["error"], states["success"])
				if want := capturedReportSize(t, feature); got["FeatureUpdatePolicyStatusSummary"] != want {
					t.Fatalf("feature report bytes %v, want %v", got, want)
				}
				polls := float64(1 + i/2)
				for name := range got {
					if completed[name] != polls {
						t.Fatalf("unexpected ZIP for %s with %v completed jobs", name, completed[name])
					}
				}
				for _, c := range []string{"intune.feature_update_summary", "intune.quality_update_summary", "intune.driver_update_summary"} {
					if source[c] != polls {
						t.Fatalf("%s: got %v source rows, want one per refresh", c, source[c])
					}
				}
				for _, name := range []string{"QualityUpdatePolicyStatusSummary", "EpmAggregationReportByApplication", "EpmAggregationReportByPublisher", "EpmAggregationReportByUser"} {
					if got[name] == 0 {
						t.Fatalf("missing %s", name)
					}
				}
				if (got["FeatureUpdateDeviceState"] > 0) != (count > 0) || got["DriverUpdatePolicyStatusSummary"] != 0 {
					t.Fatalf("incomplete report size published or missing selected devices: %v", got)
				}
			}
		})
	}
}

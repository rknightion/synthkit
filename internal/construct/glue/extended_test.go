// SPDX-License-Identifier: AGPL-3.0-only

package glue

import (
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func TestExtendedMetrics(t *testing.T) {
	fx := &fixture.Set{Cloud: &fixture.Cloud{AccountID: "111122223333", Region: "us-east-1"}}
	render := func(enabled bool) *coretest.MetricCapture {
		t.Helper()
		c, err := Build(&Config{Jobs: []string{"batch"}, ExtendedMetrics: enabled}, fx)
		if err != nil {
			t.Fatal(err)
		}
		mc := &coretest.MetricCapture{}
		w := coretest.World(mc, nil, nil)
		w.Shape = shape.New("UTC", nil)
		if err := c.Tick(t.Context(), p0, w); err != nil {
			t.Fatal(err)
		}
		return mc
	}
	plain, extended := render(false), render(true)
	var legacy []coreSeries
	for _, s := range extended.All() {
		if s.Labels["name"] != "global" {
			legacy = append(legacy, s)
		}
	}
	if len(plain.All()) != 101 || dump(plain.All(), "") != dump(legacy, "") {
		t.Fatal("expected identical legacy outputs for 20 bases and info")
	}
	if got := len(extended.All()); got != 101+25*5 {
		t.Fatalf("got %d series, want 226", got)
	}

	// Remote write carries no unit label. Pin the raw name, unit and profile
	// against the sourced row and check the numerical scale at weekday noon.
	contract, err := os.ReadFile("../../../signals/cw.md")
	if err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		base, raw, unit, profile, typ, group string
		value                                float64
	}{
		{"aws_glue_1_jvm_heap_used", "glue.1.jvm.heap.used", "Bytes", "P35", "gauge", "", 3500000000.0},
		{"aws_glue_1_s3_filesystem_read_bytes", "glue.1.s3.filesystem.read_bytes", "Bytes", "P35", "gauge", "", 300000000.0},
		{"aws_glue_1_s3_filesystem_write_bytes", "glue.1.s3.filesystem.write_bytes", "Bytes", "P35", "gauge", "", 125000000.0},
		{"aws_glue_all_disk_available_gb", "glue.ALL.disk.available_GB", "Gigabytes", "P34", "gauge", "resource_utilization", 36},
		{"aws_glue_all_disk_used_gb", "glue.ALL.disk.used_GB", "Gigabytes", "P34", "gauge", "resource_utilization", 4},
		{"aws_glue_all_memory_heap_available", "glue.ALL.memory.heap.available", "Bytes", "P34", "gauge", "resource_utilization", 4500000000.0},
		{"aws_glue_all_memory_heap_used", "glue.ALL.memory.heap.used", "Bytes", "P34", "gauge", "resource_utilization", 3500000000.0},
		{"aws_glue_all_memory_non_heap_used", "glue.ALL.memory.non-heap.used", "Bytes", "P34", "gauge", "resource_utilization", 500000000.0},
		{"aws_glue_all_memory_total_used", "glue.ALL.memory.total.used", "Bytes", "P34", "gauge", "resource_utilization", 4000000000.0},
		{"aws_glue_driver_aggregate_jvm_gctime", "glue.driver.aggregate.jvmGCTime", "Count (U12 only)", "P35", "count", "", 5},
		{"aws_glue_driver_bytes_read", "glue.driver.bytesRead", "Bytes", "P33", "gauge", "resource_utilization", 500000000.0},
		{"aws_glue_driver_bytes_written", "glue.driver.bytesWritten", "Bytes", "P32", "gauge", "resource_utilization", 250000000.0},
		{"aws_glue_driver_disk_available_gb", "glue.driver.disk.available_GB", "Gigabytes", "P34", "gauge", "resource_utilization", 36},
		{"aws_glue_driver_disk_used_gb", "glue.driver.disk.used_GB", "Gigabytes", "P34", "gauge", "resource_utilization", 4},
		{"aws_glue_driver_files_read", "glue.driver.filesRead", "Count", "P33", "gauge", "resource_utilization", 50},
		{"aws_glue_driver_files_written", "glue.driver.filesWritten", "Count", "P32", "gauge", "resource_utilization", 25},
		{"aws_glue_driver_memory_heap_available", "glue.driver.memory.heap.available", "Bytes", "P34", "gauge", "resource_utilization", 4500000000.0},
		{"aws_glue_driver_memory_heap_used", "glue.driver.memory.heap.used", "Bytes", "P34", "gauge", "resource_utilization", 3500000000.0},
		{"aws_glue_driver_memory_non_heap_used", "glue.driver.memory.non-heap.used", "Bytes", "P34", "gauge", "resource_utilization", 500000000.0},
		{"aws_glue_driver_memory_total_used", "glue.driver.memory.total.used", "Bytes", "P34", "gauge", "resource_utilization", 4000000000.0},
		{"aws_glue_driver_records_read", "glue.driver.recordsRead", "Count", "P33", "gauge", "resource_utilization", 5000000.0},
		{"aws_glue_driver_records_written", "glue.driver.recordsWritten", "Count", "P32", "gauge", "resource_utilization", 2500000.0},
		{"aws_glue_driver_skewness_job", "glue.driver.skewness.job", "Count", "P34", "gauge", "job_performance", 0.25},
		{"aws_glue_driver_skewness_stage", "glue.driver.skewness.stage", "Count", "P34", "gauge", "job_performance", 0.5},
		{"aws_glue_succeed_all", "glue.succeed.ALL", "Count", "P34", "count", "error", 1},
	}
	for _, r := range rows {
		row := fmt.Sprintf("| %s | %s | %s | %s |", "`"+r.base+"`", "`"+r.raw+"`", r.unit, r.profile)
		metric := fmt.Sprintf("root: %s, type: gauge, unit: %s, profiles: [%s]", r.base, strings.ToLower(strings.Fields(r.unit)[0]), r.profile)
		if !strings.Contains(string(contract), metric) {
			t.Errorf("missing emitted metric declaration %s", metric)
		}
		if !strings.Contains(string(contract), row) {
			t.Errorf("missing contract row %s", row)
		}
		labels := map[string]string{"account_id": "111122223333", "region": "us-east-1", "job": "cloud/aws/glue", "namespace": "Glue", "name": "global", "dimension_JobName": "batch", "dimension_JobRunId": "ALL", "dimension_Type": r.typ}
		if r.group != "" {
			labels["dimension_ObservabilityGroup"] = r.group
		}
		switch r.profile {
		case "P32":
			labels["dimension_Sink"] = "ALL"
		case "P33":
			labels["dimension_Source"] = "ALL"
		}
		for _, suffix := range []string{"_sum", "_average", "_minimum", "_maximum", "_sample_count"} {
			want := r.value
			if suffix == "_sample_count" {
				want = 1
			}
			name := r.base + suffix
			got := extended.Find(name)
			if len(got) != 1 || got[0].Kind != promrw.KindGauge || !maps.Equal(got[0].Labels, labels) || got[0].Value != want {
				t.Errorf("%s (%s) got %+v, want %v with %v", name, r.unit, got, want, labels)
			}
		}
	}
}

func TestExtendedMetricsRemoteWriteOnly(t *testing.T) {
	fx := &fixture.Set{Cloud: &fixture.Cloud{CloudWatchExport: "otlp"}}
	if _, err := Build(&Config{}, fx); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(&Config{ExtendedMetrics: true}, fx); err == nil || !strings.Contains(err.Error(), "remote_write") {
		t.Fatalf("expected remote_write requirement, got %v", err)
	}
}

func TestExtendedPipelineSuccess(t *testing.T) {
	cfg := pipelineConfig()
	cfg.ExtendedMetrics = true
	c, err := Build(cfg, &fixture.Set{Cloud: coretest.Cloud(), Seed: "s"})
	if err != nil {
		t.Fatal(err)
	}
	values := tickSeries(t, c, shape.New("UTC", nil), 30, "aws_glue_succeed_all_sum", "orders-extract")
	var total float64
	for _, v := range values {
		total += v
	}
	if total != 6 {
		t.Fatalf("expected six successes for 5-minute schedule, got %v", values)
	}
}

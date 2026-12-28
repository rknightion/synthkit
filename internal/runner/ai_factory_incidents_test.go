// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

// The overlay schedules the shipped bundles with a quiet minute on each side.
// Check all witnesses every minute so moving one effect into a neighbour fails.
func TestAIFactoryIncidents(t *testing.T) {
	data, err := os.ReadFile("../../blueprints/ai-factory.yaml")
	if err != nil {
		t.Fatal(err)
	}
	windows, err := os.ReadFile("../../e2e/fixtures/ai-factory-incidents.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := Catalog()
	bad := bytes.Replace(data, []byte("cooling_fault_core_temp_c: 92"), []byte("cooling_fault_core_temp_c: 95"), 1)
	if _, err := blueprint.Load(bad, reg); err == nil || !strings.Contains(err.Error(), "below shutdown") {
		t.Fatalf("shutdown endpoint admission: %v", err)
	}
	res, err := blueprint.Load(append(data, windows...), reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	node, ok := res.GPU.Node("node:hgx-node-0000")
	if !ok {
		t.Fatal("missing serving node")
	}
	gpu := node.GPUs[0]
	prom, logs := &coretest.MetricCapture{}, &coretest.LogCapture{}
	native := otlp.NewMetrics("", "", "", true)
	native.Capture = true
	r := New(Sinks{Metrics: prom, Logs: logs, Traces: &coretest.TraceCapture{}, OTLPMetrics: native}, reg, Options{SendShards: 1, SendCapacity: 50000})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	}()
	start := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	var sum, count, healthyWatts float64
	var failures [2]float64
	// The scheduled minutes are deliberately independent of the overlay.
	want := func(active bool, incident, normal float64) float64 {
		if active {
			return incident
		}
		return normal
	}
	for minute := 0; minute <= 14; minute++ {
		at := start.Add(time.Duration(minute) * time.Minute)
		if err := r.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		rows := map[string][]promrw.Series{}
		for _, s := range prom.All() {
			if s.T.Equal(at) {
				rows[s.Name] = append(rows[s.Name], s)
			}
		}
		value := func(name string, labels ...string) float64 {
			t.Helper()
			var found []float64
		samples:
			for _, s := range rows[name] {
				for i := 0; i < len(labels); i += 2 {
					if s.Labels[labels[i]] != labels[i+1] {
						continue samples
					}
				}
				found = append(found, s.Value)
			}
			if len(found) != 1 {
				t.Fatalf("%v %s %v: want one sample, got %v", at, name, labels, found)
			}
			return found[0]
		}
		check := func(name string, got, want float64) {
			t.Helper()
			if got != want {
				t.Fatalf("%v %s = %g, want %g", at, name, got, want)
			}
		}
		// Slurm exports job state, not job throughput. Check the physical
		// effect on the same running allocation and the measured shelf draw.
		snap := fixture.GPUAllocationPlan(res.GPU, at, r.blueprintSet()[0].eng.Eval)
		points, err := fixture.GPUOperatingPoints(res.GPU, snap)
		if err != nil {
			t.Fatal(err)
		}
		training := "gpuworkload:batch-a/training-a"
		slow := minute == 3 || minute == 5 || minute == 7
		check("running", value("slurm_jobs_running", "instance", "batch-a"), 1)
		var held int
		for _, a := range snap.Allocations {
			if a.WorkloadKey == training {
				if !strings.HasPrefix(a.GPUKey, "gpu:nvl-node-0000/") && !strings.HasPrefix(a.GPUKey, "gpu:nvl-node-0001/") {
					t.Fatal(a)
				}
				held++
			}
		}
		if held != 8 {
			t.Fatalf("%v held %d training GPUs", at, held)
		}
		var job fixture.GPUWorkloadOperatingPoint
		for _, p := range points.Workloads {
			if p.WorkloadKey == training {
				job = p
			}
		}
		watts := value("rf_summary_metrics_power", "hostname", "shelf-1")
		if job.DemandUtilization <= 0 || job.EffectiveUtilization <= 0 || (job.EffectiveUtilization < job.DemandUtilization) != slow || slow && watts >= healthyWatts {
			t.Fatalf("%v training %+v watts %g (previous healthy %g)", at, job, watts, healthyWatts)
		}
		if !slow {
			healthyWatts = watts
		}
		for _, leaf := range []string{"backend-leaf-0", "backend-leaf-1"} {
			var occupancy []float64
			for _, resource := range native.Captured() {
				if resource.Attrs["net.host.name"] != leaf {
					continue
				}
				for _, m := range resource.Metrics {
					if m.Name != "nvswitch_interface_shared_buffer_port_tc_curr_occupancy" {
						continue
					}
					for _, p := range m.Numbers {
						if p.Time.Equal(at) && p.Attrs["interface"] == "swp1" {
							occupancy = append(occupancy, p.Value)
						}
					}
				}
			}
			if len(occupancy) != 1 || (occupancy[0] > 0) != (minute == 3 && leaf == "backend-leaf-0") {
				t.Fatalf("%v %s occupancy %v", at, leaf, occupancy)
			}
		}
		const md = "vast_view_metrics_ViewMetrics_read_md_latency"
		newSum, newCount := value(md+"_sum", "cluster", "storage-a"), value(md+"_count", "cluster", "storage-a")
		check("metadata latency", (newSum-sum)/(newCount-count), want(minute == 5, 1000, 100))
		sum, count = newSum, newCount
		check("domain", value("nmxm_domain_health_count", "name", "base", "parameter", "degraded"), want(minute == 7, 1, 0))
		check("GPUs", value("nmxm_gpu_health_count", "name", "base", "parameter", "degraded"), want(minute == 7, 72, 0))

		failed := minute == 1 || minute == 9
		var serving fixture.GPUWorkloadStatus
		for _, w := range snap.Workloads {
			if w.WorkloadKey == "gpuworkload:scheduler-a/serving-a" {
				serving = w
			}
		}
		if (serving.Phase == "failed") != failed || (serving.Phase == "running") == failed || serving.RetryPending != failed {
			t.Fatalf("%v serving %+v", at, serving)
		}
		if failed {
			if len(rows["vllm:num_requests_running"]) != 0 {
				t.Fatalf("%v failed replica still serving", at)
			}
		} else if value("vllm:num_requests_running", "model_name", "sample-chat", "namespace", "serving") <= 0 {
			t.Fatalf("%v expected active replica", at)
		}
		check("allocation", value("runai_allocated_gpu_count_per_gpu", "node", node.Node.Hostname, "gpu", "0"), want(failed, 0, 1))
		if minute == 1 {
			check("Xid", value("DCGM_FI_DEV_XID_ERRORS", "UUID", gpu.UUID, "err_code", "48"), 48)
		}
		var xid, identity, psu int
		for _, s := range logs.Streams {
			for _, l := range s.Lines {
				if !l.T.Equal(at) {
					continue
				}
				if s.Labels["instance"] == node.Node.Hostname && s.Labels["unit"] == "kernel" {
					if strings.HasPrefix(l.Body, "NVRM: Xid ") && strings.HasSuffix(l.Body, ": 48") {
						xid++
					}
					if strings.Contains(l.Body, gpu.UUID) {
						identity++
					}
				}
				if s.Labels["device"] == node.BMC.Name && strings.Contains(l.Body, "PSU0003") {
					psu++
				}
			}
		}
		check("kernel Xid", float64(xid), want(minute == 1, 1, 0))
		check("kernel UUID", float64(identity), want(minute == 1, 1, 0))
		check("supply event", float64(psu), want(minute == 9, 1, 0))
		check("supply", value("redfish_health", "host", node.BMC.Name, "device_type", "powersupply"), want(minute == 9, 1, 0))
		check("drain", value("devicestatus", "hostname", node.Node.Hostname), want(minute == 9, 1, 0))
		if minute == 9 {
			if len(rows["DCGM_FI_DEV_SM_CLOCK"]) != 0 {
				t.Fatal("drained node still publishes clocks")
			}
		} else {
			check("clock", value("DCGM_FI_DEV_SM_CLOCK", "UUID", gpu.UUID), want(minute == 11, 1500, 1980))
			core := value("DCGM_FI_DEV_GPU_TEMP", "UUID", gpu.UUID)
			if (core > 89) != (minute == 11) || core >= 95 {
				t.Fatalf("%v core %g", at, core)
			}
			check("idle clock", value("DCGM_FI_DEV_SM_CLOCK", "UUID", node.GPUs[1].UUID), 1980)
		}
		check("inlet", value("redfish_temperature", "host", node.BMC.Name, "type", "Inlet"), want(minute == 11, 35, 25))
		for i, prev := range failures {
			member := fmt.Sprintf("alloy-gateway-%d.ai-factory-pilot.svc:12345", i)
			queue := value("otelcol_exporter_queue_size", "instance", member, "data_type", "metrics")
			f := value("otelcol_exporter_send_failed_metric_points_total", "instance", member)
			if (queue > 0) != (minute == 13) || (f > prev) != (minute == 13) || f < prev {
				t.Fatalf("%v member %s queue %g failed %g -> %g", at, member, queue, prev, f)
			}
			failures[i] = f
		}
	}
}

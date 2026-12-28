// SPDX-License-Identifier: AGPL-3.0-only

// Package inferenceserving projects scheduled H100 workloads as vLLM scrapes.
package inferenceserving

import (
	"context"
	"fmt"
	"maps"
	"math"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/promrw"
	"github.com/rknightion/synthkit/internal/state"
)

// Config names the model served by the selected inference pods.
type Config struct {
	ServedModelName string `yaml:"served_model_name"` // Required vLLM model alias shared by these replicas.
}

type construct struct {
	topology *fixture.GPUTopology
	replicas map[string]*replica
	last     time.Time
}

type replica struct {
	labels    map[string]string
	totals    *state.State
	remainder float64
}

// New binds each independently scheduled inference workload to one serving pod.
func New(raw any, fx *fixture.Set) (core.Construct, error) {
	cfg, ok := raw.(*Config)
	if !ok || cfg == nil || strings.TrimSpace(cfg.ServedModelName) == "" || fx == nil || fx.GPU == nil || len(fx.GPU.Nodes()) == 0 {
		return nil, fmt.Errorf("inference_serving: served_model_name and GPU pool selection required")
	}
	sel := fx.GPU
	if err := fixture.RequireGPUCapabilities(sel, fixture.GPUCapabilities{UsableFramebuffer: true, NVLinkCorrelation: true}); err != nil {
		return nil, fmt.Errorf("inference_serving: %w", err)
	}
	nodes := map[string]bool{}
	for _, n := range sel.Nodes() {
		if n.KubernetesCluster == "" || n.Operating.Constraints == nil || n.Operating.Constraints.DriverVersion != "595.91.07" {
			return nil, fmt.Errorf("inference_serving: Kubernetes H100 HGX with driver 595.91.07 required")
		}
		for _, g := range n.GPUs {
			if g.UsableMemory.Bytes != 81081*1024*1024 {
				return nil, fmt.Errorf("inference_serving: unsupported H100 framebuffer")
			}
		}
		nodes[n.Key] = true
	}
	if err := fixture.RequireGPUFaultProfile(sel, "595.91.07"); err != nil {
		return nil, fmt.Errorf("inference_serving: %w", err)
	}
	c := &construct{topology: sel.Topology, replicas: map[string]*replica{}}
	for _, s := range sel.Topology.Schedulers {
		for _, w := range s.Workloads {
			if w.Role != "inference" {
				continue
			}
			for _, worker := range w.Workers {
				if !nodes[worker.NodeKey] {
					continue
				}
				pod := worker.Pod
				if len(w.Workers) != 1 || pod == nil {
					return nil, fmt.Errorf("inference_serving: %s requires one worker pod per replica", w.Key)
				}
				rate := w.Demand.RequestsPerSecondAtFullUtilization
				if rate <= 0 || rate*float64(len(worker.GPUKeys))*60 >= math.Exp2(53) {
					return nil, fmt.Errorf("inference_serving: %s requires positive, exactly countable request volume", w.Key)
				}
				c.replicas[w.Key] = &replica{labels: map[string]string{"model_name": cfg.ServedModelName, "engine": "0", "namespace": pod.Namespace, "pod": pod.Pod, "container": pod.Container}, totals: state.NewState()}
			}
		}
	}
	if len(c.replicas) == 0 {
		return nil, fmt.Errorf("inference_serving: selection has no scheduled inference pods")
	}
	return c, nil
}

func (*construct) Kind() string                { return "inference_serving" }
func (*construct) Signals() []core.SignalClass { return []core.SignalClass{core.Metrics} }
func (*construct) Interval() time.Duration     { return time.Minute }

// FailureModes exposes workload pressure and the shared GPU faults.
func FailureModes() []failuremode.Mode { return fixture.GPUFailureModes("inference_serving") }

func (c *construct) Tick(ctx context.Context, now time.Time, w *core.World) error {
	if w == nil || w.Metrics == nil {
		return nil
	}
	minute := now.UTC().Truncate(time.Minute)
	if minute.Before(c.last) {
		return fmt.Errorf("inference_serving: observation time moved backwards")
	}
	eval := func(at time.Time, mode, target string) (bool, float64) {
		if w.Shape == nil {
			return false, 0
		}
		return w.Shape.Eval(at, mode, target)
	}
	a := fixture.GPUAllocationPlan(c.topology, now, eval)
	physical, err := fixture.GPUOperatingPoints(c.topology, a)
	if err != nil {
		return err
	}
	held := map[string]bool{}
	for _, alloc := range a.Allocations {
		if alloc.State == "held" {
			held[alloc.WorkloadKey] = true
		}
	}
	pressure := map[string]float64{}
	for _, f := range a.Faults {
		if f.Mode == "vllm_kv_cache_exhaustion" {
			pressure[f.Target] = f.Intensity
		}
	}
	var out []promrw.Series
	for _, point := range physical.Workloads {
		r := c.replicas[point.WorkloadKey]
		if r == nil || !held[point.WorkloadKey] {
			continue
		}
		if minute.After(c.last) {
			r.observe(point, pressure[point.WorkloadKey])
		}
		out = append(out, r.totals.Collect(now)...)
	}
	c.last = minute
	return w.Metrics.Write(ctx, out)
}

// vLLM v0.30.0 vllm/v1/metrics/buckets.py. State appends +Inf.
var queueBounds = []float64{0.3, 0.5, 0.8, 1, 1.5, 2, 2.5, 5, 10, 15, 20, 30, 40, 50, 60, 120, 240, 480, 960, 1920, 7680}
var firstTokenBounds = []float64{0.001, 0.005, 0.01, 0.02, 0.04, 0.06, 0.08, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10, 20, 40, 80, 160, 640, 2560}

func (r *replica) observe(p fixture.GPUWorkloadOperatingPoint, pressure float64) {
	// Each sampled minute represents one minute of service. Preserve fractional
	// demand without fabricating requests across a missed tick or a lost pod.
	requests, frac := math.Modf(p.RequestsPerSecond*60 + r.remainder)
	r.remainder = frac
	cache := 0.9 * p.DemandUtilization
	queue := 0.01 + 0.04*p.DemandUtilization + 2*pressure
	r.totals.Set("vllm:kv_cache_usage_perc", r.labels, cache+(1-cache)*pressure)
	r.totals.Set("vllm:num_requests_running", r.labels, math.Ceil(p.RequestsPerSecond*2))
	r.totals.Set("vllm:num_requests_waiting", r.labels, math.Round(queue*p.RequestsPerSecond))
	success := maps.Clone(r.labels)
	success["finished_reason"] = "stop"
	r.totals.Add("vllm:request_success_total", success, requests)
	r.totals.Add("vllm:generation_tokens_total", r.labels, 64*requests)
	r.totals.ObserveWeighted("vllm:request_queue_time_seconds", r.labels, queueBounds, state.LEPromV3, queue, uint64(requests))
	r.totals.ObserveWeighted("vllm:time_to_first_token_seconds", r.labels, firstTokenBounds, state.LEPromV3, queue+0.05, uint64(requests))
}

// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/causal"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/shape"
	"go.yaml.in/yaml/v4"
)

func TestFailedHold(t *testing.T) {
	// A whole minute of refused connections. Each invocation makes two attempts.
	// The caller times out before the declared 225 ms and resends once, doubling
	// demand. Using the default duration distribution in the flow misses resends.
	text := failedHoldBlueprint()
	checkFailedHold(t, text, false)
}

func TestIdleHoldFailedRetry(t *testing.T) {
	checkFailedHold(t, strings.Replace(failedHoldBlueprint(), "hold_ms: 900", "hold_ms: 900\n        hold_ms_idle: 180", 1), true)
}

func failedHoldBlueprint() string {
	return strings.NewReplacer("hold_ms: 900", "hold_ms: 900\n        failed_hold_ms: 225",
		"intensity: 0.5", "intensity: 1",
		"    resources:", `    cluster:
      type: eks
      name: failed-hold-eks
      node_groups:
        - { name: general, instance_type: m6i.xlarge, desired: 2 }
    resources:`).Replace(lambdaCausalYAML) + `
workloads:
  - type: app
    name: caller
    runs_on: failed-hold-eks
    traffic: { off_peak_rps: 10, peak_rps: 10 }
    services:
      - name: gateway
        entry: true
        calls: [enrich-fn]
        call_policies: { enrich-fn: { timeout_ms: 200, retries: 1, retry_on: [timeout] } }
      - name: enrich-fn
        uses: [enrich-fn-concurrency]
        calls: [partner]
        call_policies: { partner: { retries: 1, retry_on: [connect], backoff_ms: 50 } }
      - { name: partner, uses: [partner-api] }
`
}

func checkFailedHold(t *testing.T, text string, idle bool) {
	t.Helper()
	reg, res, err := loadLambdaCausal(t, text)
	if err != nil {
		t.Fatalf("load declared failed_hold_ms: %v", err)
	}
	wi := res.Workloads[0]
	now := time.Date(2026, 10, 24, 9, 27, 0, 0, time.UTC)
	eng := shape.New("UTC", res.Incidents)
	var clk causal.Clock = eng
	if idle {
		clk = idleHoldClock{Engine: eng, offPeakEnd: now}
	}
	// The model and Lambda report mean attempt durations. The app draws each
	// attempt separately, so check its actual elapsed time below.
	const want = 225 + 12 + 50 + 12
	var doc blueprint.Decl
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	set := causal.Set{Envs: []causal.Declaration{{Env: "prod", Weight: 1, Resources: doc.Environments[0].Resources}}}
	set.Loads, err = wi.Config.(causal.LoadDeclarer).CausalLoads(set, "prod")
	if err != nil {
		t.Fatal(err)
	}
	model, err := causal.Compile(set)
	if err != nil {
		t.Fatal(err)
	}
	model.Advance(now, clk)
	o, ok := model.Occupancy("enrich-fn-concurrency", now)
	st, _ := model.State("enrich-fn-concurrency", now)
	if !ok || math.Abs(o.FailedRPS-20) > 1e-9 || o.FailedHoldMS != want || math.Abs(st.InUse-5.98) > 1e-9 {
		t.Fatalf("failed occupancy %+v in use %v, want 299 ms and 5.98 slots", o, st.InUse)
	}

	mc := &coretest.MetricCapture{}
	for _, ci := range res.Constructs {
		if ci.Kind != "lambda" {
			continue
		}
		cr, _ := reg.Construct(ci.Kind)
		fn, err := cr.Build(ci.Config, ci.Fixtures)
		if err != nil {
			t.Fatal(err)
		}
		fn.(causal.Advancer).AdvanceCausal(now, clk)
		if err := fn.Tick(context.Background(), now, &core.World{Shape: eng, Metrics: mc}); err != nil {
			t.Fatal(err)
		}
	}
	if got := lambdaFamilies(mc, "enrich-fn"); got.errors != 1200 || math.Abs(got.duration-want) > 1e-9 || got.concurrent != 6 {
		t.Fatalf("failed Lambda %+v, want 1200 errors averaging 299 ms and 6 concurrent", got)
	}

	wr, _ := reg.Workload(wi.Kind)
	w, err := wr.Build(wi.Config, core.Binding{Name: wi.Name, Seed: res.Name + ":" + wi.Name, Replicas: wi.Replicas, Env: wi.Env, Cluster: wi.Cluster, Calls: wi.Calls, Databases: wi.Databases})
	if err != nil {
		t.Fatal(err)
	}
	w.(causal.Advancer).AdvanceCausal(now, clk)
	led := ledger.New(eng, 0, 0)
	led.SetTickSeconds(15)
	led.AddMinter(w.Minter())
	batch := led.Mint(now)
	if len(batch) == 0 {
		t.Fatal("no requests")
	}
	for _, r := range batch {
		if len(r.Calls) != 6 {
			t.Fatalf("want two invocations with two attempts each, got %+v", r.Calls)
		}
		// The ledger rounds absolute endpoints to nanoseconds. Their
		// difference can be one nanosecond away from the exact interval.
		for _, i := range []int{0, 3} {
			h, a, b := r.Calls[i], r.Calls[i+1], r.Calls[i+2]
			if !h.TimedOut || (h.Duration-200*time.Millisecond).Abs() > time.Nanosecond || !a.Failed || !b.Failed {
				t.Fatalf("want timeout with two failed attempts, got %+v", r.Calls)
			}
			work := a.Offset - h.Offset
			backoff := b.Offset - a.Offset - a.Duration
			elapsed := b.Offset + b.Duration - h.Offset
			if (work-225*time.Millisecond).Abs() > time.Nanosecond || (backoff-50*time.Millisecond).Abs() > time.Nanosecond || (h.ServerDuration-elapsed).Abs() > time.Nanosecond {
				t.Fatalf("want 225 ms work plus both attempts and 50 ms backoff, got %+v", r.Calls)
			}
		}
	}
}

func TestFailedHoldValidation(t *testing.T) {
	for _, tc := range []struct{ kind, value, want string }{
		{"concurrency", "-1", "[0, hold_ms]"}, {"pool", "901", "[0, hold_ms]"},
		{"pool", ".nan", "finite"}, {"concurrency", ".inf", "finite"},
		{"queue", "0", "not a queue field"}, {"pool", "0", ""}, {"concurrency", "900", ""},
	} {
		kind := tc.kind
		if kind == "pool" {
			kind += "\n        acquire_timeout_ms: 500"
		}
		base, _, _ := strings.Cut(lambdaCausalYAML, "scenarios:")
		text := strings.Replace(base, "kind: concurrency", "kind: "+kind+"\n        failed_hold_ms: "+tc.value, 1)
		_, _, err := loadLambdaCausal(t, text)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), "failed_hold_ms") || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s failed_hold_ms %s: got %v, want %q", tc.kind, tc.value, err, tc.want)
		}
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/causal"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/loki"
	"go.yaml.in/yaml/v3"
)

type idleHoldClock struct {
	*shape.Engine
	offPeakEnd time.Time
}

func (c idleHoldClock) Factor(at time.Time, _ float64, _ bool) float64 {
	if at.After(c.offPeakEnd) {
		return 1.2
	}
	return .25
}

func TestIdleHold(t *testing.T) {
	text := strings.NewReplacer(
		"hold_ms: 900", "hold_ms: 900\n        hold_ms_idle: 300",
		"resource: enrich-fn-concurrency", "resource: enrich-fn-concurrency\n            logs: {memory_size_mb: 256, max_memory_used_mb: 80}",
		"        call_policies: { enrich-fn: { timeout_ms: 200, retries: 1, retry_on: [timeout] } }", "",
	).Replace(failedHoldBlueprint())
	reg, res, err := loadLambdaCausal(t, text)
	if err != nil {
		t.Fatalf("load hold_ms_idle: %v", err)
	}
	wi := res.Workloads[0]
	wr, _ := reg.Workload(wi.Kind)
	w, err := wr.Build(wi.Config, core.Binding{Name: wi.Name, Seed: res.Name + ":" + wi.Name, Replicas: wi.Replicas, Env: wi.Env, Cluster: wi.Cluster, Calls: wi.Calls, Databases: wi.Databases})
	if err != nil {
		t.Fatal(err)
	}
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
	var fn core.Construct
	for _, ci := range res.Constructs {
		if ci.Kind == "lambda" {
			cr, _ := reg.Construct(ci.Kind)
			fn, err = cr.Build(ci.Config, ci.Fixtures)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	if fn == nil {
		t.Fatal("missing Lambda")
	}
	eng := shape.New("UTC", res.Incidents)
	clk := idleHoldClock{Engine: eng, offPeakEnd: time.Date(2026, 10, 24, 9, 1, 0, 0, time.UTC)}
	for i, ms := range []int{450, 900} {
		now := clk.offPeakEnd.Add(time.Duration(i) * time.Minute)
		model.Advance(now, clk)
		st, ok := model.State("enrich-fn-concurrency", now)
		slots := float64(ms) * 10 / 1000
		if !ok || st.Demand != 10 || st.HoldMS != float64(ms) || math.Abs(st.InUse-slots) > 1e-9 {
			t.Fatalf("want 10 rps, %d ms, %g slots, got %+v", ms, slots, st)
		}
		fn.(causal.Advancer).AdvanceCausal(now, clk)
		mc := &coretest.MetricCapture{}
		logs := loki.New("", "", "", true)
		logs.Capture = true
		if err := fn.Tick(t.Context(), now, &core.World{Shape: eng, Metrics: mc, Logs: logs}); err != nil {
			t.Fatal(err)
		}
		if got := lambdaFamilies(mc, "enrich-fn"); got != (lambdaMinute{invocations: 600, duration: float64(ms), concurrent: math.Ceil(slots)}) {
			t.Fatalf("at %d ms, got %+v", ms, got)
		}
		if got := lambdaFamilies(mc, "legacy-fn"); got != (lambdaMinute{invocations: 120, duration: 50, concurrent: 1}) {
			t.Fatalf("unbound sibling changed: %+v", got)
		}
		reports := 0
		for _, s := range logs.Captured() {
			for _, line := range s.Lines {
				if strings.HasPrefix(line.Body, "REPORT ") {
					if !strings.Contains(line.Body, []string{"450.00 ms", "900.00 ms"}[i]) {
						t.Fatalf("wrong report: %s", line.Body)
					}
					reports++
				}
			}
		}
		if reports != 600 {
			t.Fatalf("got %d reports, want 600", reports)
		}
		w.(causal.Advancer).AdvanceCausal(now, clk)
		batch := w.Minter().Mint(now, 60, eng)
		if len(batch) != 600 {
			t.Fatalf("got %d calls, want 600", len(batch))
		}
		var total time.Duration
		for _, r := range batch {
			if len(r.Calls) != 2 {
				t.Fatalf("want holder and dependency, got %+v", r.Calls)
			}
			h, dep := r.Calls[0], r.Calls[1]
			total += h.Duration
			// The same draw scales pre-call work (10%) and own work
			// (the baseline minus 120 ms). The dependency is counted once.
			own := float64(dep.Offset-h.Offset) * 10 * float64(ms-120) / float64(ms)
			if math.Abs(float64(h.Duration-dep.Duration)-own) > 12 {
				t.Fatalf("wrong layout at %d ms: %+v", ms, r.Calls)
			}
		}
		if mean := float64(total) / float64(time.Millisecond) / 600; math.Abs(mean-float64(ms)) > .1*float64(ms) {
			t.Fatalf("caller mean %g ms, want near %d", mean, ms)
		}
	}
}

func TestIdleHoldAdmission(t *testing.T) {
	for _, tc := range []struct{ kind, value, want string }{
		{"concurrency", "0", "hold_ms_idle"}, {"concurrency", "901", "hold_ms_idle"}, {"concurrency", ".nan", "finite"},
		{"concurrency", "119", "latency_ms"}, {"concurrency", "120", ""}, {"concurrency", "900", ""},
		{"pool\n        acquire_timeout_ms: 500", "400", "not a pool field"}, {"queue", "400", "not a queue field"},
	} {
		text := strings.Replace(lambdaCausalYAML, "kind: concurrency", "kind: "+tc.kind+"\n        hold_ms_idle: "+tc.value, 1)
		_, _, err := loadLambdaCausal(t, text)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s idle %s: got %v, want %q", tc.kind, tc.value, err, tc.want)
		}
	}
	// 20 slots at a 30 ms pre-call hold could exceed 15,000 invocations/min.
	text := strings.NewReplacer("hold_ms: 900", "hold_ms: 900\n        hold_ms_idle: 300", "resource: enrich-fn-concurrency", "resource: enrich-fn-concurrency\n            logs: {memory_size_mb: 256, max_memory_used_mb: 80}").Replace(lambdaCausalYAML)
	reg, res, err := loadLambdaCausal(t, text)
	if err != nil {
		t.Fatal(err)
	}
	if err := buildLambda(reg, res); err == nil || !strings.Contains(err.Error(), "line budget") {
		t.Fatalf("unsafe logging accepted: %v", err)
	}
}

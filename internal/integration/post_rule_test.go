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
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	"go.yaml.in/yaml/v3"
)

func TestRuleAfterCalls(t *testing.T) {
	// Put the existing worker behind a gateway and instrument the store's own
	// demand. The store takes far longer than the validator's own work.
	base := strings.NewReplacer(
		"    resources:", `    resources:
      - {name: store-capacity, kind: concurrency, size: 100, hold_ms: 500, demand: {off_peak_rps: 2, peak_rps: 2, load: constant}}`,
		"        held_across: execution-dependency", "",
		"        hold_ms: 100", "        hold_ms: 1",
		"      - name: validation-function\n        type: worker\n        entry: true", `      - {name: gateway, type: worker, entry: true, error_rate: 0, calls: [validation-function]}
      - name: validation-function
        type: worker`,
		"uses: [execution-dependency]", "uses: [store-capacity, execution-dependency]",
	).Replace(handledLambdaYAML)
	const opt = "        rule_after_calls: completeness-rule\n"
	post := strings.Replace(base, "        calls:", opt+"        calls:", 1)
	for _, tc := range []struct {
		name, text       string
		attempts, stores int
		origin, store    otlp.StatusCode
	}{
		{"rejected", post, 1, 1, otlp.StatusUnset, otlp.StatusUnset},
		{"arrival", base, 1, 0, otlp.StatusUnset, otlp.StatusUnset},
		{"child fails", strings.Replace(post, "09:20", "09:00", 1), 1, 1, otlp.StatusError, otlp.StatusError},
		{"timeout resends", strings.Replace(post, "calls: [validation-function]", "calls: [validation-function], call_policies: {validation-function: {timeout_ms: 10, retries: 1, retry_on: [timeout]}}", 1), 2, 1, otlp.StatusError, otlp.StatusUnset},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := runner.Catalog()
			res, err := blueprint.Load([]byte(tc.text), reg)
			if err != nil {
				t.Fatalf("load rule timing fixture: %v", err)
			}
			now := time.Date(2026, 6, 15, 9, 5, 0, 0, time.UTC)
			var doc blueprint.Decl
			if err := yaml.Unmarshal([]byte(tc.text), &doc); err != nil {
				t.Fatal(err)
			}
			set := causal.Set{Envs: []causal.Declaration{{Env: "prod", Weight: 1, Resources: doc.Environments[0].Resources}}}
			set.Loads, err = res.Workloads[0].Config.(causal.LoadDeclarer).CausalLoads(set, "prod")
			if err != nil {
				t.Fatal(err)
			}
			model, err := causal.Compile(set)
			if err != nil {
				t.Fatal(err)
			}
			model.Advance(now, shape.New("UTC", res.Incidents))
			state, ok := model.State("store-capacity", now)
			if !ok || math.Abs(state.Demand-2*float64(tc.attempts*tc.stores)) > 1e-8 {
				t.Fatalf("store demand %v, want %d", state.Demand, 2*tc.attempts*tc.stores)
			}

			capture := &coretest.TraceCapture{}
			r := runner.New(runner.Sinks{Traces: capture, Metrics: &coretest.MetricCapture{}}, reg, runner.Options{})
			if err := r.AddBlueprint(res); err != nil {
				t.Fatal(err)
			}
			if err := r.RunOnce(context.Background(), now); err != nil {
				t.Fatal(err)
			}
			children := map[string][]otlp.Span{}
			var origins []otlp.Span
			roots := 0
			for _, resource := range capture.Resources {
				for _, sp := range resource.Spans {
					if sp.Kind == otlp.KindClient {
						children[sp.ParentID] = append(children[sp.ParentID], sp)
					}
					if resource.Attrs["service.name"] == "gateway" && sp.ParentID == "" {
						roots++
					}
					if resource.Attrs["service.name"] == "validation-function" && sp.Kind == otlp.KindServer {
						origins = append(origins, sp)
					}
				}
			}
			if roots == 0 || len(origins) != roots*tc.attempts {
				t.Fatalf("%d roots, %d validation attempts", roots, len(origins))
			}
			for _, origin := range origins {
				if origin.Status != tc.origin || len(children[origin.SpanID]) != tc.stores {
					t.Fatalf("wrong rejection status or store calls: %+v children %+v", origin, children[origin.SpanID])
				}
				if tc.origin == otlp.StatusUnset && (origin.Attrs["fixture.code"] != "RECORD_INCOMPLETE" || origin.Attrs["error.type"] != nil || origin.StatusMsg != "") {
					t.Fatalf("missing handled 422: %+v", origin)
				}
				for _, store := range children[origin.SpanID] {
					if store.Name != "call dependency-node" || store.TraceID != origin.TraceID || store.Status != tc.store || !store.End.After(store.Start) || store.Start.Before(origin.Start) || store.End.After(origin.End.Add(time.Nanosecond)) {
						t.Fatalf("store call not covered by validation: %+v child %+v", origin, store)
					}
				}
			}
		})
	}
}

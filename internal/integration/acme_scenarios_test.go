// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Drive the loaded effects through the live hook. The scheduled case instead
// uses the shipped incident clock, including its two-minute window.
func TestAcmeRequestScenarios(t *testing.T) {
	bp, err := blueprint.Load([]byte(exReadText(t, "../../blueprints/acme-ai-platform.yaml")), runner.Catalog())
	if err != nil {
		t.Fatal(err)
	}
	const gen = "acme-backend-api-content-gen"
	for _, tc := range []struct {
		name, node, sibling, slow, failure string
		status                             int
	}{
		{"backend_latency_storm", gen, "acme-backend-api-auth", "generation-work", "", 0},
		{"assist_outage", gen, "acme-backend-api-auth", "generation-work", "generation-rule", 500},
		{"bad_deploy_major", gen, "acme-backend-api-auth", "generation-work", "generation-rule", 500},
		{"knowledge_retrieval_meltdown", "acme-live-assistant", "opensearch-vectors", "document-read", "retrieval-rule", 500},
		{"db_collab_saturation", "collab-editor-cs", "acme-backend-api-auth", "editor-query", "", 0},
		{"ai_gateway_brownout", gen, "acme-backend-api-auth", "generation-work", "content-runtime", 429},
		{"agentcore_capacity_constraint", gen, "acme-backend-api-auth", "generation-work", "content-runtime", 429},
		{"ambient", gen, "acme-backend-api-auth", "generation-work", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prefix := "acme-authoring-"
			if tc.node == "acme-live-assistant" {
				prefix = "acme-live-assist-"
			}
			var wi blueprint.WorkloadInstance
			for _, candidate := range bp.Workloads {
				if candidate.Kind == "app" && candidate.Env.Name == "PRD" && strings.HasPrefix(candidate.Name, prefix) {
					wi = candidate
				}
			}
			if wi.Name == "" {
				t.Fatal("missing production app", prefix)
			}
			w, control := documentWorkload(t, wi), documentWorkload(t, wi)
			eng, healthy := shape.New("UTC", nil), shape.New("UTC", nil)
			start := time.Date(2026, 10, 21, 12, 4, 0, 0, time.UTC)
			if tc.name == "ambient" {
				start = start.Add(-5 * time.Minute)
				eng = shape.New("UTC", bp.Incidents)
			}
			var effects []blueprint.EffectDecl
			for _, scenario := range bp.Scenarios {
				if scenario.Name == tc.name {
					effects = scenario.Effects
				}
			}
			for tick := range 4 {
				now := start.Add(time.Duration(tick) * time.Minute)
				active := tick == 1 || tick == 2
				eng.Live = func(mode string) []shape.LiveFailure {
					var out []shape.LiveFailure
					for _, e := range effects {
						if active && e.Mode == mode {
							out = append(out, shape.LiveFailure{Enabled: true, Scope: e.Target, Intensity: e.Intensity})
						}
					}
					return out
				}
				got := w.Minter().Mint(now, 60, eng)
				base := control.Minter().Mint(now, 60, healthy)
				if len(got) == 0 || len(got) != len(base) {
					t.Fatalf("tick %d volume %d, control %d", tick, len(got), len(base))
				}
				seen := map[string]bool{}
				retries := 0
				for i, r := range got {
					for j, c := range r.Calls {
						if c.Target == tc.sibling {
							if j >= len(base[i].Calls) || base[i].Calls[j].Target != tc.sibling || c.Fault != nil || c.Duration != base[i].Calls[j].Duration {
								t.Fatalf("tick %d: unrelated %s changed", tick, c.Target)
							}
							seen[c.Target] = true
						}
						if c.Target != tc.node {
							continue
						}
						if !active {
							if c.Fault != nil || c.Failed || c.Duration != base[i].Calls[j].Duration {
								t.Fatalf("tick %d: %s did not match healthy call: %+v", tick, c.Target, c)
							}
							seen[c.Target] = true
							continue
						}
						if c.Attempt > 0 {
							retries++
							continue
						}
						if c.Fault == nil {
							t.Fatalf("tick %d: %s missing cause", tick, c.Target)
						}
						resource, mode, status := tc.slow, "dependency_slow", 0
						if c.Failed {
							resource, status, mode = tc.failure, tc.status, "rule_regression"
							if status == 429 {
								mode = "concurrency_reduced"
							}
							if status == 0 || c.StatusCode != status {
								t.Fatalf("tick %d: unexpected failure %+v", tick, c)
							}
						} else if c.Duration <= base[i].Calls[j].Duration {
							t.Fatalf("tick %d: no slowdown on %s", tick, c.Target)
						}
						if c.Fault.Resource != resource+"-prd" || c.Fault.Mode != mode {
							t.Fatalf("tick %d: wrong cause %+v", tick, c.Fault)
						}
						if !seen[resource] {
							checkAcmeProjection(t, w, eng, now, r, c, status)
							seen[resource] = true
						}
					}
				}
				if !seen[tc.sibling] || !active && !seen[tc.node] || active && (!seen[tc.slow] || tc.failure != "" && !seen[tc.failure] || tc.status == 429 && retries == 0) {
					t.Fatalf("tick %d: missing scenario evidence, saw %v and %d retries", tick, seen, retries)
				}
			}
		})
	}
}

// A slow success and an HTTP 429 leave SERVER status unset. Join the
// duration or response code to the originating log instead of inventing
// a span error. A 500 must also name the cause on that same span.
func checkAcmeProjection(t *testing.T, w core.Workload, eng *shape.Engine, now time.Time, r *ledger.Request, c ledger.Call, status int) {
	t.Helper()
	logs, traces := &coretest.LogCapture{}, &coretest.TraceCapture{}
	world := coretest.World(&coretest.MetricCapture{}, logs, traces)
	// Keep projection draws out of the paired request streams.
	world.Shape = shape.New("UTC", nil)
	world.Shape.Live = eng.Live
	if err := w.ProjectBatch(context.Background(), now, world, []*ledger.Request{r}); err != nil {
		t.Fatal(err)
	}
	var span, line bool
	for _, res := range traces.Resources {
		if res.Attrs["service.name"] != c.Target {
			continue
		}
		for _, sp := range res.Spans {
			if sp.TraceID != r.TraceID || sp.SpanID != c.PeerSpanID || sp.Kind != otlp.KindServer {
				continue
			}
			span = sp.End.Sub(sp.Start) == c.Duration
			if status != 0 {
				span = span && sp.Attrs["http.response.status_code"] == status
			}
			if status == 500 {
				span = span && sp.Status == otlp.StatusError && strings.Contains(sp.StatusMsg, c.Fault.Resource)
			}
		}
	}
	for _, st := range logs.Streams {
		if st.Labels["service_name"] != c.Target {
			continue
		}
		for _, ln := range st.Lines {
			var body map[string]any
			if err := json.Unmarshal([]byte(ln.Body), &body); err != nil {
				t.Fatal(err)
			}
			for k, v := range ln.Meta {
				body[k] = v
			}
			if body["trace_id"] == r.TraceID && body["span_id"] == c.PeerSpanID && body["fault_resource"] == c.Fault.Resource && body["fault_mode"] == c.Fault.Mode && body["error_message"] == c.Fault.Message && (status == 0 || body["http_status"] == strconv.Itoa(status)) {
				line = true
			}
		}
	}
	if !span || !line {
		t.Fatalf("%v %s %s: matched span=%t log=%t", now, c.Target, c.Fault.Resource, span, line)
	}
	t.Logf("%v %s: %s %s, duration %v, status %d", now, c.Target, c.Fault.Resource, c.Fault.Mode, c.Duration, c.StatusCode)
}

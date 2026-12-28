// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func documentWorkload(t *testing.T, wi blueprint.WorkloadInstance) core.Workload {
	t.Helper()
	wr, _ := runner.Catalog().Workload(wi.Kind)
	w, err := wr.Build(wi.Config, core.Binding{Name: wi.Name, Env: wi.Env, Cluster: wi.Cluster, Databases: wi.Databases})
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// Compare identical clock and request draws with and without a production-only slowdown.
// Non-production clients share the blueprint but must never see the production fault.
func TestDocumentStoreClients(t *testing.T) {
	res, err := blueprint.Load([]byte(exReadText(t, "../../blueprints/acme-ai-platform.yaml")), runner.Catalog())
	if err != nil {
		t.Fatal(err)
	}
	callers := map[string]bool{"acme-backend-api-auth": true, "acme-backend-api-content-gen": true, "acme-live-assistant": true, "acme-datagen-analysis": true, "acme-datagen-extraction-api": true}
	start := time.Date(2026, 10, 21, 10, 0, 0, 0, time.UTC)
	for _, env := range []string{"PRD", "DEV1"} {
		for _, minute := range []int{0, 6, 12} {
			now := start.Add(time.Duration(minute) * time.Minute)
			slow := env == "PRD" && minute == 6
			means := map[string]float64{}
			counts := map[string]int{}
			endpoint := ""
			for _, wi := range res.Workloads {
				if wi.Kind != "app" || wi.Env.Name != env {
					continue
				}
				w := documentWorkload(t, wi)
				tc := &coretest.TraceCapture{}
				world := coretest.World(&coretest.MetricCapture{}, &coretest.LogCapture{}, tc)
				world.Shape = shape.New("UTC", []string{"dependency_slow@10:05/5m#1@document-read-prd"})
				batch := w.Minter().Mint(now, 120, world.Shape)
				control := documentWorkload(t, wi).Minter().Mint(now, 120, shape.New("UTC", nil))
				if len(batch) == 0 || len(batch) != len(control) {
					t.Fatalf("%s volume %d vs %d", wi.Name, len(batch), len(control))
				}
				if err := w.ProjectBatch(context.Background(), now, world, batch[:1]); err != nil {
					t.Fatal(err)
				}
				spans := map[string]otlp.Span{}
				services := map[string]string{}
				for _, r := range tc.Resources {
					for _, sp := range r.Spans {
						if sp.Name == "call documentdb-store" {
							spans[sp.SpanID] = sp
							services[sp.SpanID], _ = r.Attrs["service.name"].(string)
						}
					}
				}
				for j, r := range batch {
					if len(r.Calls) != len(control[j].Calls) {
						t.Fatal("slowdown changed route")
					}
					for i, c := range r.Calls {
						before := control[j].Calls[i]
						if c.Target != "documentdb-store" {
							if !callers[c.Target] && c.Duration != before.Duration {
								t.Fatalf("unrelated %s duration changed", c.Target)
							}
							continue
						}
						caller, parent, elapsed := services[batch[0].Calls[i].SpanID], r.SpanID, r.Duration
						baseline := control[j].Duration
						if k := c.ParentHopIndex; k >= 0 {
							p := r.Calls[k]
							caller, parent, elapsed = p.Target, p.PeerSpanID, p.Duration
							baseline = control[j].Calls[k].Duration
						}
						if !callers[caller] {
							t.Fatalf("unexpected document caller %q", caller)
						}
						if j == 0 {
							sp, ok := spans[c.SpanID]
							if !ok || services[c.SpanID] != caller || sp.Kind != otlp.KindClient || sp.ParentID != parent || sp.End.Sub(sp.Start) != c.Duration || sp.Attrs["db.system.name"] != "mongodb" || sp.Attrs["db.namespace"] != "app" {
								t.Fatalf("missing document client identity or parent for %s", caller)
							}
							host, _ := sp.Attrs["server.address"].(string)
							if !strings.HasPrefix(host, "acme-docdb-"+strings.ToLower(env)+".cluster-") || !strings.HasSuffix(host, ".us-west-2.docdb.amazonaws.com") || (endpoint != "" && host != endpoint) {
								t.Fatalf("%s document endpoint %q vs %q", caller, host, endpoint)
							}
							endpoint = host
						}
						delta := c.Duration - before.Duration
						if slow {
							if delta <= 0 || c.Fault == nil || c.Fault.Resource != "document-read-prd" || math.Abs(float64(elapsed-baseline-delta)) > 3 {
								t.Fatalf("%s store delta %v, caller delta %v, fault %+v", caller, delta, elapsed-baseline, c.Fault)
							}
						} else if delta != 0 || elapsed != baseline || c.Fault != nil {
							t.Fatalf("%s/%s at %v saw unexpected fault or latency change", env, caller, now)
						}
						counts[caller]++
						means[caller] += float64(c.Duration) / float64(time.Millisecond)
					}
				}
			}
			for caller := range callers {
				mean := means[caller] / float64(counts[caller])
				want := 5.0
				if slow {
					want = 30
				}
				if counts[caller] == 0 || mean < want*0.5 || mean > want*1.5 {
					t.Fatalf("%s/%s at %v: %d calls, mean %.2f ms, want about %.0f", env, caller, now, counts[caller], mean, want)
				}
			}
		}
	}
}

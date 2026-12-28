// SPDX-License-Identifier: AGPL-3.0-only

package webservice

import (
	"maps"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/shape"
)

// hopStatusMinter pins the only hop's outcome before the ledger publishes the batch.
type hopStatusMinter struct {
	ledger.Minter
	failed int
}

func (m hopStatusMinter) Mint(now time.Time, seconds float64, eng *shape.Engine) []*ledger.Request {
	batch := m.Minter.Mint(now, seconds, eng)
	for i, req := range batch {
		req.Calls[0].Failed = i < m.failed
	}
	return batch
}

func TestClientSpanMetricsRareStatusLatency(t *testing.T) {
	const (
		totalCalls = 10_000
		okStatus   = "STATUS_CODE_OK"
		errStatus  = "STATUS_CODE_ERROR"
	)
	cases := []struct {
		name      string
		failed    int
		wantDraws map[string]float64
	}{
		{"rare_error", 10, map[string]float64{okStatus: 199, errStatus: 1}},
		{"rare_success", 9_990, map[string]float64{okStatus: 1, errStatus: 199}},
		{"all_success", 0, map[string]float64{okStatus: 200}},
		{"all_error", totalCalls, map[string]float64{errStatus: 200}},
	}
	for _, source := range []string{"tempo", "beyla"} {
		for _, tc := range cases {
			t.Run(source+"/"+tc.name, func(t *testing.T) {
				rate := totalCalls / time.Minute.Seconds()
				cfg := &Config{
					Tracing:   true,
					Traffic:   Traffic{OffPeakRPS: rate, PeakRPS: rate},
					Endpoints: []Endpoint{{Route: "GET /checkout", P95ms: 100}},
				}
				if source == "beyla" {
					cfg.Observability = &struct {
						Beyla *BeylaObs `yaml:"beyla"`
					}{Beyla: &BeylaObs{Context: "ebpf_only"}}
				}
				binding := testBinding(nil)
				binding.Calls = []fixture.CallTarget{{Kind: "service", Service: "payments", ParentHop: -1}}
				w, err := build(cfg, binding)
				if err != nil {
					t.Fatal(err)
				}

				mc := &coretest.MetricCapture{}
				world := coretest.World(mc, nil, nil)
				world.Ledger = ledger.New(world.Shape, totalCalls, 0)
				world.Ledger.SetTickSeconds(time.Minute.Seconds())
				world.Ledger.AddMinter(hopStatusMinter{Minter: w.Minter(), failed: tc.failed})
				now := time.Date(2026, 6, 15, 13, 0, 0, 0, time.UTC)
				if got := len(world.Ledger.Mint(now)); got != totalCalls {
					t.Fatalf("minted %d requests, want %d", got, totalCalls)
				}
				if err := w.Tick(t.Context(), now, world); err != nil {
					t.Fatal(err)
				}

				byStatus := func(metric string) map[string]float64 {
					got := make(map[string]float64)
					for _, s := range mc.Find(metric) {
						if s.Labels["source"] == source && s.Labels["span_kind"] == "SPAN_KIND_CLIENT" &&
							s.Labels["span_name"] == "POST /payments" {
							got[s.Labels["status_code"]] += s.Value
						}
					}
					return got
				}
				wantCalls := make(map[string]float64)
				if tc.failed < totalCalls {
					wantCalls[okStatus] = float64(totalCalls - tc.failed)
				}
				if tc.failed > 0 {
					wantCalls[errStatus] = float64(tc.failed)
				}
				if got := byStatus("traces_spanmetrics_calls_total"); !maps.Equal(got, wantCalls) {
					t.Fatalf("CLIENT call counts = %v, want %v", got, wantCalls)
				}
				if got := byStatus("traces_spanmetrics_latency_count"); !maps.Equal(got, tc.wantDraws) {
					t.Errorf("CLIENT latency observations = %v, want %v", got, tc.wantDraws)
				}
			})
		}
	}
}

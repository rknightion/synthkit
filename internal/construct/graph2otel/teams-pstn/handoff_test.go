// SPDX-License-Identifier: AGPL-3.0-only

package teamspstn

import (
	"fmt"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type phoneOffers struct {
	*reportRuntimeCapture
	tick        *common.Tick
	wire, fresh []string
}

func (o *phoneOffers) Metric(m otlp.Metric) {
	for _, p := range m.Numbers {
		collector := pstnCollector
		var key string
		switch m.Name {
		case "teams.pstn.calls":
			key = p.Attrs["call_type"].(string)
		case "teams.pstn.minutes":
			key = "minutes"
		case "teams.direct_routing.calls", "teams.direct_routing.network_effectiveness_ratio":
			collector = directRoutingCollector
			key = p.Attrs["trunk_fqdn"].(string)
			if m.Kind == otlp.MetricGauge {
				key = "ratio/" + key
			}
		default:
			o.t.Fatalf("unexpected metric %s", m.Name)
		}
		point := fmt.Sprintf("%s=%g", key, p.Value)
		o.wire = append(o.wire, point)
		if h := o.tick.Polls.Offered(); h != nil {
			if h != o.tick.Handoffs[collector] {
				o.t.Fatalf("wrong collector for %s", point)
			}
			o.fresh = append(o.fresh, point)
		}
	}
}

func TestPhoneReportFreshSeries(t *testing.T) {
	base := time.Date(2026, 1, 12, 14, 0, 0, 0, time.UTC)
	_, project := NewReportFamily()
	at := func(minute int) time.Time { return base.Add(time.Duration(minute) * time.Minute) }
	call := func(id string, minute int, phone callfacts.PhoneCall) *callfacts.Call {
		phone.ReportID = id
		return &callfacts.Call{Start: at(minute), End: at(minute + 1), Phone: &phone}
	}
	routing := func(id, trunk string, minute int) *callfacts.Call {
		return call(id, minute, callfacts.PhoneCall{Route: callfacts.DirectRouting, TrunkFQDN: trunk, RoutingResult: &callfacts.RoutingResult{Successful: true, SIPCode: 200}})
	}
	in := callfacts.PhoneCall{Route: callfacts.CallingPlan, Inbound: true}
	out := callfacts.PhoneCall{Route: callfacts.CallingPlan}
	through := at(-60)
	check := func(minute int, batch callfacts.Batch, wire, fresh []string, rows ...int) {
		t.Helper()
		tick := &common.Tick{Now: at(minute), Polls: &common.PollBatch{}, Handoffs: map[string]*common.Handoff{}}
		if batch.Edge != nil {
			tick.AreaMode = common.AreaResumed
		}
		batch.Source = callfacts.SourceBatch{Origin: at(-60), From: through, Through: tick.Now}
		through = tick.Now
		got := &phoneOffers{reportRuntimeCapture: &reportRuntimeCapture{newReportCapture(t)}, tick: tick}
		tick.Emitter = got
		if err := project(t.Context(), tick, &batch); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got.wire, wire) {
			t.Errorf("minute %d: wire %v, want %v", minute, got.wire, wire)
		}
		if !slices.Equal(got.fresh, fresh) {
			t.Errorf("minute %d: fresh %v, want %v", minute, got.fresh, fresh)
		}
		if len(tick.Polls.Completed()) != len(rows) {
			t.Fatalf("minute %d: unexpected poll count", minute)
		}
		for i, n := range rows {
			c := []string{pstnCollector, directRoutingCollector}[i]
			if h := tick.Handoffs[c]; h == nil || h.Rows != n {
				t.Errorf("minute %d: expected %d scheduled rows for %s", minute, n, c)
			}
		}
	}
	const a, b = "a.example.test", "b.example.test"
	initial := []string{"user_in=1", "user_out=1", "minutes=2", a + "=1", b + "=1", "ratio/" + a + "=1", "ratio/" + b + "=1"}
	check(0, callfacts.Batch{Calls: []*callfacts.Call{call("out", -16, out), call("in", -16, in), routing("b", b, -16), routing("a", a, -16)}}, initial, initial, 2, 2)
	// Between polls the other trunk's standing ratio remains visible.
	check(2, callfacts.Batch{Edge: &callfacts.Cohort{Calls: []*callfacts.Call{routing("edge", a, 1)}}},
		[]string{"user_in=1", "user_out=1", "minutes=2", a + "=2", b + "=1", "ratio/" + a + "=1", "ratio/" + b + "=1"}, []string{a + "=2", "ratio/" + a + "=1"})
	// A zero-duration row still observes the minutes counter. Two routing
	// attempts for the same trunk yield one fresh counter and one fresh ratio.
	zero := call("zero", -11, in)
	zero.End = zero.Start
	partial := []string{"user_in=2", "user_out=1", "minutes=2", a + "=2", b + "=3", "ratio/" + b + "=1"}
	check(5, callfacts.Batch{Calls: []*callfacts.Call{zero, routing("b2", b, -11)}, Edge: &callfacts.Cohort{Calls: []*callfacts.Call{routing("b3", b, 4)}}},
		partial, []string{"user_in=2", "minutes=2", b + "=3", "ratio/" + b + "=1"}, 1, 1)
	check(6, callfacts.Batch{}, partial, nil)
	check(10, callfacts.Batch{}, partial[:5], nil, 0, 0)
}

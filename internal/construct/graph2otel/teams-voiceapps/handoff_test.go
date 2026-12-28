// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"maps"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type voiceOffers struct {
	voiceRecording
	tick  *common.Tick
	check func(string, float64, bool)
}

func (o *voiceOffers) Metric(m otlp.Metric) {
	if m.Name == "teams.call_queue.count" {
		return
	}
	o.voiceRecording.Metric(m)
	h := o.tick.Polls.Offered()
	fresh := h != nil && h == o.tick.Handoffs[voiceCollector]
	for _, p := range m.Numbers {
		dim := "queue"
		if m.Name == "teams.auto_attendant.calls" {
			dim = "voice_outcome"
		}
		key := m.Name + "/" + p.Attrs[dim].(string)
		o.check(key, p.Value, fresh)
	}
	for _, p := range m.Histograms {
		o.check(m.Name+"/"+p.Attrs["queue"].(string), float64(p.Count), fresh)
	}
}

func TestVAACFreshSeries(t *testing.T) {
	w := voiceWorld(t)
	site := w.Sites[0].ID
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers:    []voicefacts.NumberSpec{{E164: w.PhoneRanges[0].Numbers[0], Route: callfacts.CallingPlan, AppKey: "menu"}},
		Attendants: []voicefacts.AttendantSpec{{Key: "menu", Name: "Main menu", SiteID: site, MenuQueueKeys: []string{"orders", "help"}}},
		Queues:     []voicefacts.QueueSpec{{Key: "help", Name: "Help", SiteID: site}, {Key: "orders", Name: "Orders", SiteID: site}},
	})
	ingress := inv.ServiceNumbers()[0]
	a, b := ingress.Routes[0].Queue.ID, ingress.Routes[1].Queue.ID
	base := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	call := func(route, minute, seconds int, id string) *callfacts.Call {
		start := base.Add(time.Duration(minute) * time.Minute)
		return serviceCall(ingress, ingress.Routes[route], start, start.Add(time.Duration(seconds)*time.Second), id)
	}
	_, project := NewProjection(inv, nil, nil)
	const aa, wait, answer, abandon = "teams.auto_attendant.calls", "teams.call_queue.wait_time", "teams.call_queue.answer_rate", "teams.call_queue.abandon_rate"
	const transferred, terminated = aa + "/transferred", aa + "/terminated"
	all := []string{aa, wait, answer, abandon}
	check := func(minute int, batch callfacts.Batch, order []string, wire map[string]float64, fresh []string, rows int) {
		t.Helper()
		tick := &common.Tick{World: w, Now: base.Add(time.Duration(minute) * time.Minute), Polls: &common.PollBatch{}, Handoffs: map[string]*common.Handoff{}}
		if batch.Edge != nil {
			tick.AreaMode = common.AreaResumed
		}
		got, offers := map[string]float64{}, map[string]bool{}
		out := &voiceOffers{tick: tick, check: func(k string, value float64, bound bool) {
			if _, dup := got[k]; dup {
				t.Fatalf("duplicate point %s", k)
			}
			got[k] = value
			if bound {
				offers[k] = true
			}
		}}
		tick.Emitter = out
		if err := project(t.Context(), tick, &batch); err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, m := range out.metrics {
			names = append(names, m.Name)
		}
		if !slices.Equal(slices.Compact(names), order) || !maps.Equal(got, wire) {
			t.Fatalf("minute %d: wire %v %v, want %v %v", minute, names, got, order, wire)
		}
		want := map[string]bool{}
		for _, key := range fresh {
			want[key] = true
		}
		if !maps.Equal(offers, want) {
			t.Errorf("minute %d: fresh VAAC points %v, want %v", minute, offers, want)
		}
		h := tick.Handoffs[voiceCollector]
		if h == nil && rows != 0 || h != nil && h.Rows != rows {
			t.Errorf("minute %d: want %d scheduled rows", minute, rows)
		}
	}
	// Both queues have no agents, so new legs repeat the same rate values.
	standing := map[string]float64{transferred: 2, terminated: 1, wait + "/" + a: 1, wait + "/" + b: 1, answer + "/" + a: 0, answer + "/" + b: 0, abandon + "/" + a: 1, abandon + "/" + b: 1}
	check(0, callfacts.Batch{Calls: []*callfacts.Call{call(0, -19, 30, "a"), call(1, -18, 30, "b"), call(0, -17, 2, "short")}}, all, standing, slices.Collect(maps.Keys(standing)), 5)
	standing[transferred], standing[wait+"/"+a] = 3, 2
	check(2, callfacts.Batch{Edge: &callfacts.Cohort{Calls: []*callfacts.Call{call(0, 1, 30, "edge")}}}, all, standing, []string{transferred, wait + "/" + a, answer + "/" + a, abandon + "/" + a}, 0)
	check(3, callfacts.Batch{}, all[2:], map[string]float64{answer + "/" + a: 0, answer + "/" + b: 0, abandon + "/" + a: 1, abandon + "/" + b: 1}, nil, 0)
	// Ordinary and resume legs for B refresh the same series once.
	standing = map[string]float64{transferred: 5, terminated: 1, wait + "/" + a: 2, wait + "/" + b: 3, answer + "/" + b: 0, abandon + "/" + b: 1}
	check(5, callfacts.Batch{Calls: []*callfacts.Call{call(1, -11, 30, "due")}, Edge: &callfacts.Cohort{Calls: []*callfacts.Call{call(1, 4, 30, "coincident")}}}, all, standing, []string{transferred, wait + "/" + b, answer + "/" + b, abandon + "/" + b}, 2)
	delete(standing, answer+"/"+b)
	delete(standing, abandon+"/"+b)
	check(10, callfacts.Batch{}, all[:2], standing, nil, 0)
}

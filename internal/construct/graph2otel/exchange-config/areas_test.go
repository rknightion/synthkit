// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig_test

import (
	"reflect"
	"testing"
	"time"

	exchange "github.com/rknightion/synthkit/internal/construct/graph2otel/exchange-config"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type exchangeEmission struct {
	common.Emitter // Unexpected products (startup or process metrics) fail the test.
	logs           []otlp.LogRecord
	metrics        []otlp.Metric
	collectors     []common.Collector
}

func (e *exchangeEmission) Log(transport common.Transport, row otlp.LogRecord) {
	if transport != common.TransportExchangeOnline {
		panic("Exchange inventory was emitted on the wrong transport")
	}
	e.logs = append(e.logs, row)
}
func (e *exchangeEmission) Metric(m otlp.Metric) { e.metrics = append(e.metrics, m) }
func (e *exchangeEmission) CollectorInterval(c common.Collector) {
	e.collectors = append(e.collectors, c)
}

func TestExchangeResumesCurrentInventoryWithoutMovingCadence(t *testing.T) {
	selected := tenant(t, 2)
	n := 1
	topology, err := common.ResolveTopology("fictional sibling fixture", common.TenantConfig{UserCount: &n})
	if err != nil {
		t.Fatal(err)
	}
	sibling := topology.NewWorld()
	cfg := exchange.Config{Enabled: true}
	newFamily := func(w *common.World) common.Family {
		t.Helper()
		f, err := cfg.Build(w)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	tick := func(f common.Family, w *common.World, now time.Time, mode common.AreaMode) exchangeEmission {
		t.Helper()
		var out exchangeEmission
		if err := f.Emit(t.Context(), &common.Tick{World: w, Now: now, AreaMode: mode, Emitter: &out}); err != nil {
			t.Fatal(err)
		}
		return out
	}
	f, other := newFamily(selected), newFamily(sibling)
	base := tick(f, selected, start, common.AreaNormal)
	otherBase := tick(other, sibling, start, common.AreaNormal)
	// Require every standing twin, including rows with historical attributes.
	wantRows := map[string]int{
		"m365.exchange_accepted_domain": 1, "m365.exchange_dkim_config": 1,
		"m365.exchange_audit_config": 1, "m365.exchange_org_config": 1,
		"m365.exchange_connector": 2, "m365.exchange_mailbox": 2,
	}
	for _, row := range base.logs {
		wantRows[row.EventName]--
		if !row.Time.IsZero() || !row.ObservedTime.IsZero() { // The shared emitter supplies observation time.
			t.Fatalf("inventory projector assigned a record time: %+v", row)
		}
		if row.EventName == "m365.exchange_mailbox" && row.Attrs["when_mailbox_created"] == nil {
			t.Fatalf("fixture did not exercise a mailbox source date: %+v", row)
		}
	}
	for name, remaining := range wantRows {
		if remaining != 0 {
			t.Fatalf("baseline row count differs for %s by %d", name, remaining)
		}
	}
	if len(base.metrics) != 8 || len(base.collectors) != 6 || otherBase.logs[0].Attrs["domain"] != sibling.Domain || sibling.Domain == selected.Domain {
		t.Fatal("fixture did not establish the standing gauge set, collector roster and distinct bindings")
	}

	check := func(got, baseline exchangeEmission, now time.Time, logs, gauges, intervals bool) {
		t.Helper()
		var want exchangeEmission
		if logs {
			want.logs = baseline.logs
		}
		if gauges {
			for _, m := range baseline.metrics {
				points := append([]otlp.NumberPoint(nil), m.Numbers...)
				for i := range points {
					points[i].Time = now
				}
				m.Numbers = points
				want.metrics = append(want.metrics, m)
			}
		}
		if intervals {
			want.collectors = baseline.collectors
		}
		if !reflect.DeepEqual(got.logs, want.logs) {
			t.Fatalf("%s: got %d rows, want %d exact current inventory rows with untouched source dates", now, len(got.logs), len(want.logs))
		}
		if !reflect.DeepEqual(got.metrics, want.metrics) || !reflect.DeepEqual(got.collectors, want.collectors) {
			t.Fatalf("%s: got %d instruments and %d intervals, want %d standing instruments at this tick and %d intervals", now, len(got.metrics), len(got.collectors), len(want.metrics), len(want.collectors))
		}
	}

	hour := start.Add(time.Hour)
	resume := hour.Add(10 * time.Second)
	// Cross a regular hourly attempt while muted. The spy intentionally does
	// not discard anything: the leaf can avoid rendering it in the first place.
	muted := tick(f, selected, hour, common.AreaMuted)
	resumed := tick(f, selected, resume, common.AreaResumed)
	check(resumed, base, resume, true, true, true)
	check(muted, base, hour, false, false, false)
	check(tick(other, sibling, hour, common.AreaNormal), otherBase, hour, true, true, true)
	check(tick(other, sibling, resume, common.AreaNormal), otherBase, resume, false, false, true)

	for _, now := range []time.Time{resume, resume.Add(-time.Second)} {
		check(tick(f, selected, now, common.AreaResumed), base, now, false, false, false)
	}
	for _, step := range []struct {
		at           time.Time
		mode         common.AreaMode
		logs, gauges bool
	}{
		{hour.Add(20 * time.Second), common.AreaNormal, false, false},
		{hour.Add(time.Minute), common.AreaNormal, false, true},
		{hour.Add(time.Hour - time.Second), common.AreaNormal, false, true},
		{hour.Add(time.Hour), common.AreaResumed, true, true},
		{hour.Add(2 * time.Hour), common.AreaNormal, true, true},
	} {
		check(tick(f, selected, step.at, step.mode), base, step.at, step.logs, step.gauges, true)
	}
}

func TestExchangeCompletedPolls(t *testing.T) {
	for _, users := range []int{0, 2} {
		w := tenant(t, users)
		f, err := (exchange.Config{Enabled: true}).Build(w)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct {
			minute int
			mode   common.AreaMode
			due    bool
		}{
			{0, common.AreaNormal, true},
			{1, common.AreaNormal, false},
			{60, common.AreaMuted, true},
			{61, common.AreaResumed, false},
			{120, common.AreaResumed, true},
			{120, common.AreaNormal, false},
		} {
			now := start.Add(time.Duration(step.minute) * time.Minute)
			polls := &common.PollBatch{}
			if err := f.Emit(t.Context(), &common.Tick{World: w, Now: now, AreaMode: step.mode, Emitter: &exchangeEmission{}, Polls: polls}); err != nil {
				t.Fatal(err)
			}
			want := map[string]common.PollResult{}
			if step.due {
				want = map[string]common.PollResult{
					"m365.exchange_accepted_domains": common.PollSuccess,
					"m365.exchange_dkim":             common.PollSuccess,
					"m365.exchange_audit_config":     common.PollSuccess,
					"m365.exchange_org_config":       common.PollSuccess,
					"m365.exchange_connectors":       common.PollSuccess,
					"m365.exchange_mailboxes":        common.PollSuccess,
				}
				if users == 0 {
					want["m365.exchange_mailboxes"] = common.PollEmpty
				}
			}
			for _, p := range polls.Completed() {
				expected, ok := want[p.Collector]
				delete(want, p.Collector)
				if !ok || p.Result != expected || !p.Finished.Equal(now) || p.Duration <= 0 || p.Watermark != nil {
					t.Errorf("%v unexpected snapshot completion %+v", now, p)
				}
			}
			if len(want) != 0 {
				t.Errorf("missing Exchange completed polls at %v: %v", now, want)
			}
		}
	}
}

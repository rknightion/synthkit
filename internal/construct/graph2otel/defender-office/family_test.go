// SPDX-License-Identifier: AGPL-3.0-only

package defenderoffice_test

import (
	"reflect"
	"testing"
	"time"

	office "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-office"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Issue 915 replaces the single interval stub with scheduled Office inventory.
func TestOfficeBuild(t *testing.T) {
	off, err := (office.Config{}).Build()
	if err != nil || !reflect.DeepEqual(off, common.Family{}) {
		t.Fatalf("disabled family: %+v %v", off, err)
	}
	family, err := (office.Config{Enabled: true}).Build()
	if err != nil || len(family.Collectors) != 5 || !reflect.DeepEqual(family.Signals, []core.SignalClass{core.OTLPLogs, core.OTLPMetrics}) || family.Emit == nil || family.AccountPolls != nil || family.AfterPolls != nil {
		t.Fatalf("inventory family: %+v %v", family, err)
	}
	world, _, _ := sharedEpisode(t)
	start := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	for _, delta := range []time.Duration{0, time.Minute, time.Hour} {
		out := &capture{t: t}
		tick := &common.Tick{World: world, Now: start.Add(delta), Emitter: out, Polls: &common.PollBatch{}}
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(out.intervals, family.Collectors) {
			t.Fatal("missing registered intervals")
		}
		totals := map[string]float64{}
		for _, m := range out.metrics {
			for _, p := range m.Numbers {
				if !p.Time.Equal(tick.Now) || m.Kind != otlp.MetricGauge {
					t.Fatal("stale or non-gauge posture")
				}
				totals[m.Name] += p.Value
			}
		}
		if !reflect.DeepEqual(totals, map[string]float64{
			"defender.mdo.policies": 7, "defender.mdo.protection_enabled": 13,
			"defender.mdo.rules": 6, "defender.mdo.rules.conditions": 5,
			"defender.mdo.rules.unscoped": 1, "defender.mdo.unreferenced_policies": 2,
			"defender.allow_block_list.entries": 2, "defender.allow_block_list.expiring_soon": 1,
			"defender.allow_block_list.non_expiring_allow": 1, "defender.allow_block_list.spoof_entries": 1,
		}) {
			t.Fatalf("posture totals: %v", totals)
		}
		if delta == time.Minute {
			if len(out.logs) != 0 || len(tick.Polls.Completed()) != 0 {
				t.Fatal("cached export repeated a snapshot or completion")
			}
			continue
		}
		if len(tick.Polls.Completed()) != 5 || len(out.logs) != 18 {
			t.Fatalf("got %d polls and %d twins", len(tick.Polls.Completed()), len(out.logs))
		}
		for _, r := range out.logs {
			if !r.Time.IsZero() || out.transports[r.EventName] != common.TransportExchangeOnline {
				t.Fatalf("wrong snapshot clock or transport for %s", r.EventName)
			}
			if r.EventName == "defender.mdo_rule" && r.Attrs["state"] == "Disabled" && r.Severity != otlp.SeverityWarn {
				t.Fatal("disabled rule needs WARN")
			}
		}
	}
}

func TestOfficeEpisodes(t *testing.T) {
	world, episode, _ := sharedEpisode(t)
	start := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	row := office.EpisodeObservation{Episode: episode, Received: start.Add(-15 * time.Minute), Status: "Quarantined"}
	family, err := (office.Config{Enabled: true}).BuildWithEpisodes(func(tenant string, from, to time.Time) []office.EpisodeObservation {
		if tenant != world.TenantID || to.Sub(from) != 15*time.Minute {
			t.Fatal("wrong source scope")
		}
		return []office.EpisodeObservation{row, row}
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, delta := range []time.Duration{0, 5 * time.Minute, 15 * time.Minute, 24 * time.Hour} {
		out := &capture{t: t}
		tick := &common.Tick{World: world, Now: start.Add(delta), Emitter: out, Polls: &common.PollBatch{}}
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		results := map[string]common.PollResult{}
		for _, p := range tick.Polls.Completed() {
			if p.Watermark != nil || p.Finished != tick.Now || results[p.Collector] != "" {
				t.Fatalf("bad completion %+v", p)
			}
			results[p.Collector] = p.Result
		}
		counts := map[string]int{}
		for _, r := range out.logs {
			counts[r.EventName]++
			if r.EventName == "defender.email" || r.EventName == "defender.quarantine" {
				if r.Attrs["network_message_id"] != string(episode.NetworkID()) || r.Attrs["internet_message_id"] != string(episode.InternetID()) || r.Attrs["recipient_email_address"] != nil || r.Attrs["recipient_address"] != nil {
					t.Fatal("incorrect message projection")
				}
			}
		}
		switch delta {
		case 0:
			if len(results) != 10 || results["defender.email"] != common.PollSuccess || results["defender.email_post_delivery"] != common.PollEmpty || counts["defender.email"] != 1 || counts["defender.quarantine"] != 1 {
				t.Fatalf("first poll: %v %v", counts, results)
			}
		case 5 * time.Minute:
			if len(results) != 0 || len(out.logs) != 0 || len(out.metrics) != 11 {
				t.Fatal("intervening sample must replay only gauges")
			}
		case 15 * time.Minute:
			if results["defender.email"] != common.PollEmpty || counts["defender.email"] != 0 || counts["defender.quarantine"] != 1 || results["defender.quarantine"] != common.PollSuccess {
				t.Fatalf("repeated event or missing stock: %v %v", counts, results)
			}
		case 24 * time.Hour:
			if results["defender.quarantine"] != common.PollEmpty || counts["defender.quarantine"] != 0 || len(out.metrics) != 10 {
				t.Fatal("expired stock retained")
			}
		}
	}
}

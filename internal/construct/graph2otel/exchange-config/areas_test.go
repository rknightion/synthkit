// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig_test

import (
	"maps"
	"reflect"
	"slices"
	"strings"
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
	want := common.TransportExchangeOnline
	if row.EventName == "m365.mailbox_usage" {
		want = common.TransportGraph
	}
	if transport != want {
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
		"m365.exchange_audit_bypass": 1, "m365.exchange_connection_filter_policy": 1,
		"m365.exchange_outbound_spam_policy": 1, "m365.exchange_remote_domain": 1, "m365.exchange_transport_rule": 3,
		"m365.inbox_rule": 1, "m365.mailbox_delegation": 2, "m365.mailbox_usage": 2,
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
	if len(base.metrics) != 26 || len(base.collectors) != 14 || otherBase.logs[0].Attrs["domain"] != sibling.Domain || sibling.Domain == selected.Domain {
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

	hourly := func(base exchangeEmission) exchangeEmission {
		var rows []otlp.LogRecord
		for _, row := range base.logs {
			if strings.HasPrefix(row.EventName, "m365.exchange_") {
				rows = append(rows, row)
			}
		}
		base.logs = rows
		return base
	}
	hour := start.Add(time.Hour)
	resume := hour.Add(10 * time.Second)
	// Cross a regular hourly attempt while muted. The spy intentionally does
	// not discard anything: the leaf can avoid rendering it in the first place.
	muted := tick(f, selected, hour, common.AreaMuted)
	resumed := tick(f, selected, resume, common.AreaResumed)
	check(resumed, base, resume, true, true, true)
	check(muted, base, hour, false, false, false)
	check(tick(other, sibling, hour, common.AreaNormal), hourly(otherBase), hour, true, true, true)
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
		want := base
		if step.mode == common.AreaNormal {
			want = hourly(base)
		}
		check(tick(f, selected, step.at, step.mode), want, step.at, step.logs, step.gauges, true)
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
			{360, common.AreaMuted, true},
			{361, common.AreaResumed, false},
			{720, common.AreaNormal, true},
		} {
			now := start.Add(time.Duration(step.minute) * time.Minute)
			polls := &common.PollBatch{}
			if err := f.Emit(t.Context(), &common.Tick{World: w, Now: now, AreaMode: step.mode, Emitter: &exchangeEmission{}, Polls: polls}); err != nil {
				t.Fatal(err)
			}
			want := map[string]common.PollResult{}
			if step.due {
				want = map[string]common.PollResult{
					"m365.exchange_accepted_domains":  common.PollSuccess,
					"m365.exchange_dkim":              common.PollSuccess,
					"m365.exchange_audit_config":      common.PollSuccess,
					"m365.exchange_org_config":        common.PollSuccess,
					"m365.exchange_connectors":        common.PollSuccess,
					"m365.exchange_mailboxes":         common.PollSuccess,
					"m365.exchange_audit_bypass":      common.PollSuccess,
					"m365.exchange_connection_filter": common.PollSuccess,
					"m365.exchange_remote_domains":    common.PollSuccess,
					"m365.exchange_outbound_spam":     common.PollSuccess,
					"m365.exchange_transport_rules":   common.PollSuccess,
				}
				if users == 0 {
					want["m365.exchange_mailboxes"] = common.PollEmpty
					want["m365.exchange_audit_bypass"] = common.PollEmpty
				}
				if step.minute%360 == 0 {
					for _, name := range []string{"m365.inbox_rules", "m365.mailbox_usage", "m365.mailbox_delegation"} {
						want[name] = common.PollSuccess
						if users == 0 {
							want[name] = common.PollEmpty
						}
					}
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

func TestExchangeReportCoverageAndJoins(t *testing.T) {
	w := tenant(t, 260)
	f, err := (exchange.Config{Enabled: true}).Build(w)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range f.Collectors {
		interval, transport := time.Hour, common.TransportExchangeOnline
		switch c.Name {
		case "m365.mailbox_usage":
			transport = common.TransportGraph
			interval = 6 * time.Hour
		case "m365.inbox_rules", "m365.mailbox_delegation":
			interval = 6 * time.Hour
		}
		if c.Interval != interval || c.Transport != transport {
			t.Errorf("wrong registration %+v", c)
		}
	}
	users := map[string]common.User{}
	for _, u := range w.Users {
		users[u.UPN] = u
	}
	// The pin sorts before limiting fan-out. Exclude the largest 10 addresses.
	addresses := slices.Sorted(maps.Keys(users))
	for _, offset := range []time.Duration{0, 6 * time.Hour} {
		var out exchangeEmission
		now := start.Add(offset)
		if err := f.Emit(t.Context(), &common.Tick{World: w, Now: now, Emitter: &out}); err != nil {
			t.Fatal(err)
		}
		b := batch{metrics: map[string]otlp.Metric{}}
		for _, m := range out.metrics {
			b.Metric(m)
		}
		for _, prefix := range []string{"m365.inbox_rules", "m365.mailbox.delegation"} {
			if b.total(prefix+".mailboxes_total") != 260 || b.total(prefix+".mailboxes_covered") != 250 {
				t.Fatal("cap obscured the true census for " + prefix)
			}
		}
		var bytes float64
		var rules, grants, warning int
		seen := map[string]bool{}
		for _, r := range out.logs {
			a := r.Attrs
			switch r.EventName {
			case "m365.mailbox_usage":
				upn := a["user_principal_name"].(string)
				if seen[upn] || users[upn].DisplayName != a["display_name"] {
					t.Fatalf("bad usage join %q", upn)
				}
				seen[upn] = true
				used := a["storage_used_bytes"].(float64)
				bytes += used
				if used >= a["issue_warning_quota"].(float64) {
					warning++
				}
				date, err := time.Parse(time.DateOnly, a["last_activity_date"].(string))
				if err != nil || a["days_inactive"] != now.Sub(date).Hours()/24 {
					t.Fatal("stale usage report")
				}
			case "m365.inbox_rule":
				upn := a["primary_smtp_address"].(string)
				if !slices.Contains(addresses[:250], upn) || a["mailbox_owner_id"] != users[upn].ID {
					t.Fatal("rule outside covered roster")
				}
				rules++
			case "m365.mailbox_delegation":
				upn, trustee := a["mailbox"].(string), a["trustee"].(string)
				if !slices.Contains(addresses[:250], upn) || users[trustee].ID == "" || trustee == upn || a["trustee_kind"] != "delegated" {
					t.Fatal("invalid delegated permission")
				}
				if (a["kind"] == "send_as") != (a["access_control_type"] == "Allow") || (a["kind"] == "full_access") != (a["deny"] == "false") {
					t.Fatal("permission fields crossed cmdlets")
				}
				grants++
			case "m365.exchange_connection_filter_policy":
				if a["arrays_truncated"] != true || len(a["ip_block_list"].([]string)) != 100 || a["ip_block_list_count"] != "120" || b.total("m365.exchange.connection_filter.ip_block_list_length") != 120 {
					t.Fatal("truncation changed the measured list size")
				}
			}
		}
		if rules == 0 || grants == 0 || b.total("m365.inbox_rules.rules") != float64(rules) || b.total("m365.mailbox.delegation.assignments") != float64(grants+500) {
			t.Fatal("rule or delegation counts disagree with twins and implicit grants")
		}
		const quota = "m365.mailbox_usage.quota_status.mailboxes"
		if len(seen) != 260 || bytes != b.total("m365.mailbox_usage.storage_used_bytes") || b.total(quota) != 260 || len(b.metrics[quota].Numbers) != 5 || warning == 0 {
			t.Fatal("usage totals do not cover all mailboxes")
		}
		for _, p := range b.metrics[quota].Numbers {
			if p.Attrs["quota_state"] == "warning_issued" && p.Value != float64(warning) {
				t.Fatal("warning count disagrees with quota thresholds")
			}
		}
	}
}

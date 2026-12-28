// SPDX-License-Identifier: AGPL-3.0-only

package m365audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type auditCapture struct {
	common.Emitter // Only audit logs and declared intervals are expected.
	t              *testing.T
	transport      common.Transport
	records        []otlp.LogRecord
	intervals      []common.Collector
}

func (c *auditCapture) CollectorInterval(collector common.Collector) {
	c.intervals = append(c.intervals, collector)
}

func (c *auditCapture) Log(transport common.Transport, record otlp.LogRecord) {
	c.t.Helper()
	if transport != c.transport {
		c.t.Fatalf("log transport = %q, want %q", transport, c.transport)
	}
	c.records = append(c.records, record)
}

func auditWorld(t *testing.T) *common.World {
	t.Helper()
	count := 400
	topology, err := common.ResolveTopology("fictional-audit-proof", common.TenantConfig{UserCount: &count})
	if err != nil {
		t.Fatal(err)
	}
	return topology.NewWorld()
}

func TestBuildDisabledAudit(t *testing.T) {
	family, err := (Config{}).Build()
	if err != nil {
		t.Fatal(err)
	}
	if len(family.Collectors) != 0 || len(family.Signals) != 0 || family.Emit != nil || family.AccountPolls != nil || family.AfterPolls != nil {
		t.Fatal("disabled audit family owns metadata or callbacks")
	}
}

func TestAuditQueryNativeRecords(t *testing.T) {
	verifyStream(t, "", common.Collector{
		Name: "m365.unified_audit", Transport: common.TransportAuditQuery, Interval: 30 * time.Minute,
	}, time.Hour)
}

func TestCancelledEmptyAuditWindowCanRetry(t *testing.T) {
	family, err := (Config{Enabled: true, Transport: common.TransportAuditQuery}).Build()
	if err != nil {
		t.Fatal(err)
	}
	tick := &common.Tick{
		Now:   time.Date(2026, 12, 7, 13, 1, 0, 0, time.UTC),
		World: &common.World{}, Shape: shape.New("UTC", nil),
		Emitter: &auditCapture{t: t, transport: common.TransportAuditQuery}, Polls: &common.PollBatch{},
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := family.Emit(ctx, tick); !errors.Is(err, context.Canceled) || len(tick.Polls.Completed()) != 0 {
		t.Fatalf("cancelled poll: err=%v completions=%v", err, tick.Polls.Completed())
	}
	if err := family.Emit(t.Context(), tick); err != nil {
		t.Fatal(err)
	}
	polls := tick.Polls.Completed()
	if len(polls) != 1 || polls[0].Result != common.PollEmpty || polls[0].Watermark == nil ||
		!polls[0].Watermark.Equal(time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("retry should complete the same scheduled empty window: %+v", polls)
	}
}

func TestProjectionRejectsOtherTransports(t *testing.T) {
	if _, err := (Config{Enabled: true, Transport: common.TransportGraph}).Build(); err == nil {
		t.Fatal("generic Graph transport accepted as audit evidence")
	}
}

func TestActivityNativeRecords(t *testing.T) {
	verifyStream(t, common.TransportO365Activity, common.Collector{
		Name: "m365.activity", Transport: common.TransportO365Activity, Interval: 10 * time.Minute,
	}, 5*time.Minute)
}

func verifyStream(t *testing.T, transport common.Transport, collector common.Collector, lag time.Duration) {
	t.Helper()
	family, err := (Config{Enabled: true, Transport: transport}).Build()
	if err != nil {
		t.Fatal(err)
	}
	if family.Emit == nil || family.AccountPolls != nil || family.AfterPolls != nil || !slices.Equal(family.Collectors, []common.Collector{collector}) {
		t.Fatalf("collector registration = %+v, want %+v", family.Collectors, collector)
	}
	world := auditWorld(t)
	users := make(map[string]string, len(world.Users))
	for _, u := range world.Users {
		users[u.UPN] = u.ID
	}
	capture := &auditCapture{t: t, transport: collector.Transport}
	eng := shape.New("UTC", nil)
	tick := &common.Tick{World: world, Shape: eng, Emitter: capture}
	emit := func(now time.Time, want common.PollResult) []otlp.LogRecord {
		t.Helper()
		tick.Now = now
		tick.Polls = &common.PollBatch{}
		capture.records, capture.intervals = nil, nil
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(capture.intervals, []common.Collector{collector}) {
			t.Fatalf("audit intervals at %s = %v, want only %+v", now, capture.intervals, collector)
		}
		polls := tick.Polls.Completed()
		if want == "" {
			if len(polls) != 0 {
				t.Fatalf("intervening tick completed polls: %+v", polls)
			}
		} else if len(polls) != 1 || polls[0].Collector != collector.Name || polls[0].Result != want ||
			polls[0].Finished != now || polls[0].Duration <= 0 || polls[0].Watermark == nil || !polls[0].Watermark.Equal(now.Add(-lag)) {
			t.Fatalf("polls at %s = %+v, want one %s with watermark %s", now, polls, want, now.Add(-lag))
		}
		return capture.records
	}

	poll := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	ids := map[string]bool{}
	seenWorkload := map[string]bool{}
	guid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	for range 4 {
		records := emit(poll, common.PollSuccess)
		if len(records) == 0 {
			t.Fatalf("no m365.audit records on business-hours poll %s", poll)
		}
		for _, r := range records {
			end := poll.Add(-lag)
			if r.EventName != "m365.audit" || !r.Time.After(end.Add(-collector.Interval)) || r.Time.After(end) {
				t.Fatalf("wrong native event name or source window: %q at %s (poll %s)", r.EventName, r.Time, poll)
			}
			if r.Severity != otlp.SeverityInfo {
				t.Fatalf("ordinary audit record severity = %d", r.Severity)
			}
			id, _ := r.Attrs["id"].(string)
			if !guid.MatchString(id) || ids[id] {
				t.Fatalf("missing or reused fresh event GUID %q", id)
			}
			ids[id] = true
			upn, _ := r.Attrs["user_id"].(string)
			if key, ok := users[upn]; !ok || r.Attrs["user_key"] != key {
				t.Fatalf("actor does not join the shared tenant directory: %v", r.Attrs)
			}
			workload, _ := r.Attrs["workload"].(string)
			seenWorkload[workload] = true
			var operation, recordType, recordTypeID, result string
			switch workload {
			case "SharePoint", "OneDrive":
				operation, recordType, recordTypeID, result = "FileAccessed", "SharePointFileOperation", "6", "Success"
			case "Exchange":
				operation, recordType, recordTypeID = "MailItemsAccessed", "ExchangeItemAggregated", "50"
			case "MicrosoftTeams":
				if collector.Transport != common.TransportAuditQuery {
					t.Fatal("default activity subscriptions do not include Teams")
				}
				operation, recordType, result = "TeamsUserSignedOut", "MicrosoftTeams", "Successful"
			default:
				t.Fatalf("unexpected audit workload %q", workload)
			}
			want := map[string]any{
				"id": id, "operation": operation, "record_type": recordType,
				"service": workload, "workload": workload, "user_id": upn,
				"user_key": users[upn], "user_type": "Regular",
			}
			if result != "" {
				want["result_status"] = result
			}
			if collector.Transport == common.TransportO365Activity {
				want["record_type_id"], want["user_type_id"], want["organization_id"] = recordTypeID, "0", world.TenantID
			}
			if !maps.Equal(r.Attrs, want) || r.Body != fmt.Sprintf("%s by %s [%s]", operation, upn, workload) {
				t.Fatalf("wrong audit body, attribution or optional metadata: %q %+v", r.Body, r.Attrs)
			}
		}
		for _, repeat := range []time.Time{poll, poll.Add(time.Minute)} {
			if got := emit(repeat, ""); len(got) != 0 {
				t.Fatalf("repeated or intervening tick %s re-emitted %d events", repeat, len(got))
			}
		}
		poll = poll.Add(collector.Interval)
	}
	wantWorkloads := 3
	if collector.Transport == common.TransportAuditQuery {
		wantWorkloads++
	}
	if len(seenWorkload) != wantWorkloads {
		t.Fatalf("missing ordinary workloads: got %v, want %d kinds", seenWorkload, wantWorkloads)
	}
	eng.SetVolumeMultiplier(0)
	if got := emit(poll, common.PollEmpty); len(got) != 0 {
		t.Fatalf("volume pause still emitted %d events", len(got))
	}
	if !slices.Equal(family.Signals, []core.SignalClass{core.OTLPMetrics, core.OTLPLogs}) {
		t.Fatalf("audit family signals = %v, want native OTLP metrics and logs", family.Signals)
	}
}

func TestAuditActivitySubscriptions(t *testing.T) {
	for _, tc := range []struct {
		general, directory bool
	}{
		{false, false}, {true, false}, {false, true}, {true, true},
	} {
		cfg := Config{Enabled: true, ActivityGeneral: tc.general, ActivityDirectory: tc.directory}
		if _, err := cfg.Build(); (err != nil) != (tc.general || tc.directory) {
			t.Fatalf("query accepted an Activity-only option or rejected defaults: %v", err)
		}
		cfg.Transport = common.TransportO365Activity
		family, err := cfg.Build()
		if err != nil {
			t.Fatal(err)
		}
		capture := &auditCapture{t: t, transport: cfg.Transport}
		tick := &common.Tick{
			World: auditWorld(t), Now: time.Date(2026, 12, 1, 10, 10, 0, 0, time.UTC),
			Shape: shape.New("UTC", nil), Emitter: capture,
		}
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		var seenGeneral, seenDirectory bool
		for _, r := range capture.records {
			switch r.Attrs["workload"] {
			case "MicrosoftTeams":
				seenGeneral = true
			case "AzureActiveDirectory":
				seenDirectory = true
			}
		}
		if seenGeneral != tc.general || seenDirectory != tc.directory {
			t.Fatalf("subscriptions %+v produced general=%t directory=%t", tc, seenGeneral, seenDirectory)
		}
	}
}

// The runner fingerprints the JSON of the typed declaration at startup.
// Before audit transport selection, only Enabled contributed bytes.
func TestAuditStartupDeclaration(t *testing.T) {
	for _, tc := range []struct {
		config Config
		want   string
	}{
		{Config{}, `{"Enabled":false}`},
		{Config{Enabled: true}, `{"Enabled":true}`},
		{Config{Enabled: true, Transport: common.TransportAuditQuery}, `{"Enabled":true,"Transport":"audit_query"}`},
		{Config{Enabled: true, Transport: common.TransportO365Activity, ActivityGeneral: true}, `{"Enabled":true,"Transport":"o365_activity","ActivityGeneral":true}`},
		{Config{Enabled: true, Transport: common.TransportO365Activity, ActivityDirectory: true}, `{"Enabled":true,"Transport":"o365_activity","ActivityDirectory":true}`},
	} {
		got, err := json.Marshal(tc.config)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want {
			t.Errorf("audit startup declaration = %s, want %s", got, tc.want)
		}
	}
}

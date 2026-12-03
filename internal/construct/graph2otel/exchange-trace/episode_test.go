// SPDX-License-Identifier: AGPL-3.0-only

package exchangetrace_test

import (
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/graph2otel/exchange-trace"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/ledger"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestTraceProjectsExplicitEpisode(t *testing.T) {
	world := mailWorld(t)
	left := messagefacts.Member{TenantID: world.TenantID, UserID: world.Users[0].ID}
	right := messagefacts.Member{TenantID: world.TenantID, UserID: world.Users[1].ID}
	third := messagefacts.Member{TenantID: world.TenantID, UserID: world.Users[2].ID}
	episode := mailEpisode(t, world, left, right, third)
	now := time.Date(2026, 1, 6, 13, 2, 0, 0, time.UTC)
	end := now.Truncate(10 * time.Minute).Add(-15 * time.Minute)
	received := end.Add(-123456700 * time.Nanosecond).Format("2006-01-02T15:04:05.0000000Z")
	size := 1250.0
	failed := exchangetrace.EpisodeObservation{Episode: episode, Recipient: left, Received: received, Status: "Failed", Size: &size}
	unknown := exchangetrace.EpisodeObservation{Episode: episode, Recipient: right, Received: received, Status: "Unmapped"}
	unstatedSize := 350.0
	unstated := exchangetrace.EpisodeObservation{Episode: episode, Recipient: third, Received: received, Size: &unstatedSize}
	calls := 0
	f := mailTraceFamily(t, func(tenant string, from, to time.Time) []exchangetrace.EpisodeObservation {
		calls++
		if tenant != world.TenantID || !from.Equal(to.Add(-10*time.Minute)) {
			t.Fatalf("unexpected tenant or source window: %q %s %s", tenant, from, to)
		}
		if to.Equal(end) {
			return []exchangetrace.EpisodeObservation{failed, unknown, failed, unstated}
		}
		// A later report with the same trace ID is still a duplicate inside the
		// overlap retention window, even with a different received time.
		failed.Received = to.Format(time.RFC3339)
		return []exchangetrace.EpisodeObservation{failed}
	})
	first := emitTrace(t, f, world, now)
	if len(first.logs) != 3 {
		t.Fatalf("got %d trace rows, want three explicit recipients after trace-ID dedupe", len(first.logs))
	}
	for i, member := range []messagefacts.Member{left, right} {
		r := first.logs[i]
		delivery, _ := episode.Delivery(member)
		wantStatus, wantSeverity := "Failed", otlp.SeverityWarn
		if i == 1 {
			wantStatus, wantSeverity = "Unmapped", otlp.SeverityInfo
		}
		if r.EventName != "m365.message_trace" || first.transports[i] != common.TransportExchangeOnline || r.Severity != wantSeverity || !r.Time.Equal(end.Add(-123456700*time.Nanosecond)) {
			t.Fatalf("wrong event envelope: %+v", r)
		}
		a := r.Attrs
		if a["internet_message_id"] != string(episode.InternetID()) || a["message_trace_id"] != string(delivery.TraceID) || a["recipient_address"] != delivery.Recipient.Address || a["sender_address"] != episode.Sender().Address || a["received_time"] != received || a["status"] != wantStatus {
			t.Fatalf("wrong episode projection: %+v", a)
		}
		for _, key := range []string{"network_message_id", "from_ip", "to_ip", "subject"} {
			if _, ok := a[key]; ok {
				t.Fatalf("trace emitted unsupported or unobserved attribute %q", key)
			}
		}
		if got, ok := a["size"]; ok != (i == 0) || (ok && got != size) {
			t.Fatalf("wrong observed size: %v", got)
		}
	}
	for _, key := range []string{"status", "subject"} {
		if _, present := first.logs[2].Attrs[key]; present {
			t.Errorf("missing source attribute %q should be absent from the log: %+v", key, first.logs[2].Attrs)
		}
	}
	if first.logs[0].Attrs["message_trace_id"] == first.logs[1].Attrs["message_trace_id"] {
		t.Fatal("trace IDs collapsed across recipients")
	}
	assertEpisodeCounters(t, first.metrics)
	for _, delta := range []time.Duration{time.Minute, 10 * time.Minute} {
		next := emitTrace(t, f, world, now.Add(delta))
		if len(next.logs) != 0 {
			t.Fatalf("at +%s got %d additional rows", delta, len(next.logs))
		}
		assertEpisodeCounters(t, next.metrics)
	}
	if calls != 2 {
		t.Fatalf("source read %d times, want once per due window", calls)
	}
}

func TestTraceRejectsUnassociatedObservations(t *testing.T) {
	world := mailWorld(t)
	foreign := *world // Deliberately keep all directory IDs and addresses equal.
	foreign.TenantID = ledger.NewEventGUID()
	member := messagefacts.Member{TenantID: world.TenantID, UserID: world.Users[0].ID}
	otherMember := messagefacts.Member{TenantID: world.TenantID, UserID: world.Users[1].ID}
	foreignMember := messagefacts.Member{TenantID: foreign.TenantID, UserID: member.UserID}
	sender := &messagefacts.Member{TenantID: world.TenantID, UserID: world.Users[2].ID}
	foreignSender := &messagefacts.Member{TenantID: foreign.TenantID, UserID: sender.UserID}
	newEpisode := func(w *common.World, s *messagefacts.Member, r messagefacts.Member) messagefacts.Episode {
		t.Helper()
		e, err := messagefacts.New(w, ledger.NewEventGUID(), s, r)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	first, second := newEpisode(world, sender, member), newEpisode(world, sender, member)
	foreignEpisode := newEpisode(&foreign, foreignSender, foreignMember)
	now := time.Date(2026, 1, 6, 13, 2, 0, 0, time.UTC)
	end := now.Truncate(10 * time.Minute).Add(-15 * time.Minute)
	f := mailTraceFamily(t, func(_ string, from, to time.Time) []exchangetrace.EpisodeObservation {
		valid := exchangetrace.EpisodeObservation{Episode: first, Recipient: member, Received: to.Format(time.RFC3339)}
		lookalike, outside, malformed, missing, unassociated, wrongRecipient, crossTenant := valid, valid, valid, valid, valid, valid, valid
		lookalike.Episode = second
		outside.Received = from.Format(time.RFC3339)
		malformed.Received = "not a source timestamp"
		missing.Episode = messagefacts.Episode{}
		unassociated.Recipient = otherMember
		wrongRecipient.Episode = foreignEpisode
		crossTenant.Episode, crossTenant.Recipient = foreignEpisode, foreignMember
		return []exchangetrace.EpisodeObservation{outside, malformed, missing, unassociated, wrongRecipient, crossTenant, valid, lookalike}
	})
	got := emitTrace(t, f, world, now)
	if len(got.logs) != 2 {
		t.Fatalf("got %d rows, want only the two explicitly associated episodes", len(got.logs))
	}
	for i, episode := range []messagefacts.Episode{first, second} {
		r := got.logs[i]
		delivery, _ := episode.Delivery(member)
		a := r.Attrs
		if a["internet_message_id"] != string(episode.InternetID()) || a["message_trace_id"] != string(delivery.TraceID) || !r.Time.Equal(end) || r.Severity != otlp.SeverityInfo {
			t.Fatalf("lookalike mail falsely joined or sourced time/severity changed: %+v", r)
		}
		if a["sender_address"] != world.Users[2].UPN || a["recipient_address"] != world.Users[0].UPN {
			t.Fatalf("expected identical non-key fields for both episodes: %+v", a)
		}
		for _, key := range []string{"status", "subject"} {
			if _, present := a[key]; present {
				t.Fatalf("missing source attribute %q should be absent from the log: %+v", key, a)
			}
		}
	}
	if first.InternetID() == second.InternetID() || got.logs[0].Attrs["message_trace_id"] == got.logs[1].Attrs["message_trace_id"] {
		t.Fatal("lookalike episodes did not retain distinct identity")
	}
	if len(got.metrics) != 2 {
		t.Fatalf("got %d counters, want 2", len(got.metrics))
	}
	for _, m := range got.metrics {
		want := map[string]float64{"m365.message_trace.messages": 2, "m365.message_trace.bytes": 0}
		value, known := want[m.Name]
		if !known || len(m.Numbers) != 1 || m.Numbers[0].Value != value {
			t.Fatalf("invalid or foreign observations changed the counters: %+v", m)
		}
		if status, present := m.Numbers[0].Attrs["status"]; present {
			t.Errorf("%s: missing source status should be absent, got %q", m.Name, status)
		}
	}
}

func assertEpisodeCounters(t *testing.T, metrics []otlp.Metric) {
	t.Helper()
	want := map[string]map[string]float64{
		"m365.message_trace.messages": {"": 1, "Failed": 1, "Unmapped": 1},
		"m365.message_trace.bytes":    {"": 350, "Failed": 1250, "Unmapped": 0},
	}
	for _, m := range metrics {
		statuses, ok := want[m.Name]
		if !ok || len(m.Numbers) != len(statuses) || !m.Monotonic || m.Temporality != otlp.TemporalityCumulative || m.Kind != otlp.MetricSum {
			t.Fatalf("unexpected counter: %+v", m)
		}
		for _, p := range m.Numbers {
			raw, present := p.Attrs["status"]
			status, _ := raw.(string)
			wantAttrs := 0
			if status != "" {
				wantAttrs = 1
			}
			if value, ok := statuses[status]; !ok || p.Value != value || present != (status != "") || len(p.Attrs) != wantAttrs {
				t.Errorf("unexpected counter point for %s: %+v", m.Name, p)
			}
			delete(statuses, status)
		}
		delete(want, m.Name)
	}
	if len(want) != 0 {
		t.Fatalf("missing counters: %+v", want)
	}
}

func TestTraceProjectionDoesNotSupplyEpisodes(t *testing.T) {
	if f := exchangetrace.NewProjection(nil); f.Emit != nil || len(f.Collectors)+len(f.Signals) != 0 {
		t.Fatal("a nil source registered an episode projection")
	}
	world := mailWorld(t)
	f := mailTraceFamily(t, func(_ string, _, _ time.Time) []exchangetrace.EpisodeObservation { return nil })
	now := time.Date(2026, 1, 6, 13, 2, 0, 0, time.UTC)
	for _, at := range []time.Time{now, now.Add(10 * time.Minute), now.Add(time.Hour)} {
		if got := emitTrace(t, f, world, at); len(got.logs)+len(got.metrics) != 0 {
			t.Fatalf("empty source produced product telemetry at %s: %+v", at, got)
		}
	}
}

type capture struct {
	common.Emitter
	logs       []otlp.LogRecord
	transports []common.Transport
	metrics    []otlp.Metric
}

func (c *capture) Log(tr common.Transport, r otlp.LogRecord) {
	c.transports = append(c.transports, tr)
	c.logs = append(c.logs, r)
}

func (c *capture) Metric(m otlp.Metric)             { c.metrics = append(c.metrics, m) }
func (*capture) CollectorInterval(common.Collector) {}

func mailWorld(t *testing.T) *common.World {
	t.Helper()
	count := 3
	world, err := common.NewWorld("explicit-trace", common.TenantConfig{UserCount: &count})
	if err != nil {
		t.Fatal(err)
	}
	return world
}

func mailEpisode(t *testing.T, world *common.World, recipients ...messagefacts.Member) messagefacts.Episode {
	t.Helper()
	e, err := messagefacts.New(world, ledger.NewEventGUID(), nil, recipients...)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func mailTraceFamily(t *testing.T, src exchangetrace.EpisodeSource) common.Family {
	t.Helper()
	f := exchangetrace.NewProjection(src)
	if f.Emit == nil {
		t.Fatal("explicit source did not prepare a trace projection")
	}
	return f
}

func emitTrace(t *testing.T, f common.Family, world *common.World, now time.Time) *capture {
	t.Helper()
	e := &capture{}
	if err := f.Emit(t.Context(), &common.Tick{Now: now, World: world, Shape: shape.New("UTC", nil), Emitter: e}); err != nil {
		t.Fatal(err)
	}
	return e
}

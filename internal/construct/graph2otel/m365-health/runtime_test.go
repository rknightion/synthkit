// SPDX-License-Identifier: AGPL-3.0-only

package m365health

import (
	"reflect"
	"slices"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestFamilySnapshotExportsAndSourceCompletions(t *testing.T) {
	f, err := (Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	world := &common.World{Seed: 241}
	emit := func(at time.Time, want map[string]common.PollResult) *snapshotCapture {
		t.Helper()
		out := &snapshotCapture{t: t, at: at}
		batch := new(common.PollBatch)
		if err := f.Emit(t.Context(), &common.Tick{World: world, Now: at, Emitter: out, Polls: batch}); err != nil {
			t.Fatal(err)
		}
		got := map[string]common.PollResult{}
		for _, p := range batch.Completed() {
			if _, seen := got[p.Collector]; seen || p.Watermark != nil || p.Finished != at || p.Duration <= 0 {
				t.Fatalf("invalid completion at %v: %+v", at, p)
			}
			got[p.Collector] = p.Result
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("completions at %v: got %v, want %v", at, got, want)
		}
		return out
	}
	all := map[string]common.PollResult{
		"m365.servicehealth": common.PollSuccess, "m365.servicemessages": common.PollSuccess,
		"m365.collaboration_activity": common.PollEmpty,
	}
	noPolls := map[string]common.PollResult{}
	start := latestSlot(world.Seed, time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC), issueEvery)
	cold := emit(start.Add(5*time.Minute), all)
	open := cold.byEvent("m365.service_health_issue")
	if len(open) != 1 || !open[0].Time.IsZero() || open[0].Attrs["is_resolved"] != "false" || len(cold.byEvent("m365.service_health_post")) != 0 {
		t.Fatalf("cold poll did not prime with an open issue: %+v", cold.logs)
	}
	cached := emit(start.Add(6*time.Minute), noPolls)
	if len(cached.logs) != 0 || len(cold.gauges) == 0 || !reflect.DeepEqual(cached.gauges, cold.gauges) {
		t.Fatal("non-due tick did not export exactly the cached gauge values without source logs")
	}

	resume := start.Add(48 * time.Hour)
	resumed := emit(resume, all)
	end := start.Add(6*time.Hour + 7*time.Minute)
	closed := resumed.byEvent("m365.service_health_issue")
	if len(closed) != 1 || closed[0].Attrs["id"] != open[0].Attrs["id"] || closed[0].Attrs["is_resolved"] != "true" || !closed[0].Time.Equal(end) {
		t.Fatalf("paused snapshot did not return the linked closure at its original time: %+v", closed)
	}
	posts := resumed.byEvent("m365.service_health_post")
	if len(posts) != 2 || !posts[0].Time.Equal(start.Add(20*time.Minute)) || !posts[1].Time.Equal(end.Add(2*time.Minute)) {
		t.Fatalf("paused snapshot did not return both posts at their original times: %+v", posts)
	}
	for _, post := range posts {
		if post.Attrs["issue_id"] != open[0].Attrs["id"] {
			t.Fatalf("unlinked post: %+v", post)
		}
	}

	backdated := emit(start.Add(30*time.Minute), noPolls)
	if len(backdated.logs) != 0 || len(backdated.gauges) != 0 {
		t.Fatal("backdated call replayed source logs or exported a future snapshot")
	}
	next := emit(resume.Add(15*time.Minute), map[string]common.PollResult{"m365.servicehealth": common.PollSuccess})
	if len(next.logs) != 0 || len(next.gauges) == 0 || !reflect.DeepEqual(next.gauges, resumed.gauges) {
		t.Fatal("healthy service snapshot did not succeed without replaying logs or changing values")
	}
}

type snapshotCapture struct {
	t      *testing.T
	at     time.Time
	logs   []otlp.LogRecord
	gauges []otlp.Metric
}

func (c *snapshotCapture) byEvent(event string) (records []otlp.LogRecord) {
	for _, r := range c.logs {
		if r.EventName == event {
			records = append(records, r)
		}
	}
	return records
}

func (c *snapshotCapture) Log(transport common.Transport, r otlp.LogRecord) {
	c.t.Helper()
	if transport != common.TransportGraph || !r.ObservedTime.IsZero() {
		c.t.Fatalf("invalid source log handoff: %s %+v", transport, r)
	}
	c.logs = append(c.logs, r)
}

func (c *snapshotCapture) Metric(m otlp.Metric) {
	c.t.Helper()
	m.Numbers = slices.Clone(m.Numbers)
	for i, p := range m.Numbers {
		if !p.Time.Equal(c.at) || !p.Start.IsZero() || m.Kind != otlp.MetricGauge {
			c.t.Fatalf("%s is not an observation at %v: %+v", m.Name, c.at, p)
		}
		m.Numbers[i].Time = time.Time{}
	}
	c.gauges = append(c.gauges, m)
}

func (c *snapshotCapture) StartupLog(otlp.LogRecord)        { c.t.Fatal("unexpected startup log") }
func (c *snapshotCapture) ProcessMetric(otlp.Metric)        { c.t.Fatal("unexpected process metric") }
func (*snapshotCapture) CollectorInterval(common.Collector) {}
func (*snapshotCapture) SeriesTotal()                       {}

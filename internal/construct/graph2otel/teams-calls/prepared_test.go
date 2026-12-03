// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"context"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestPreparedBridgeSharesSourceAndProjectsWireNames(t *testing.T) {
	ctx := context.Background()
	seats := 400
	w, err := common.NewWorld("prepared-call-wire", common.TenantConfig{UserCount: &seats, Sites: []common.SiteConfig{{
		Name: "campus", Country: "US", TimeZone: "UTC", PhoneCount: 4,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	inventory := workloadInventory(t, w, false)
	attendant := inventory.Attendants()[0].App.ID
	// A bounded fixture's explicit inbound demand exercises both consumers.
	profile := WorkloadProfile{EmployeeStartsPerSeatBusyHour: .045, OfferedInboundPerBusyHour: 18, ServiceInboundShare: 1}
	bridge := common.NewPrepared(NewPreparation(inventory, &profile))
	var oneBatch *callfacts.Batch
	var routed int
	first := bridge.Project(func(_ context.Context, _ *common.Tick, b *callfacts.Batch) error {
		oneBatch = b
		for _, c := range b.Calls {
			if c.Phone != nil && c.Phone.VoiceApp != nil && c.Phone.VoiceApp.Attendant.ID == attendant {
				routed++
			}
		}
		return nil
	})
	_, project := NewProjection()
	second := bridge.Project(func(ctx context.Context, tick *common.Tick, b *callfacts.Batch) error {
		if oneBatch != b {
			t.Fatal("independent projections did not receive the same prepared batch")
		}
		return project(ctx, tick, b)
	})
	start := time.Date(2026, 2, 2, 10, 0, 0, 0, time.UTC)
	var emitted int
	for now := start; !now.After(start.Add(90 * time.Minute)); now = now.Add(time.Minute) {
		receiver := &captureLogs{t: t}
		tick := &common.Tick{World: w, Now: now, Emitter: receiver}
		if err := bridge.Prepare(ctx, tick); err != nil {
			t.Fatal(err)
		}
		if err := first(ctx, tick); err != nil {
			t.Fatal(err)
		}
		if err := second(ctx, tick); err != nil {
			t.Fatal(err)
		}
		var want int
		for _, v := range oneBatch.Versions {
			want += 1 + len(v.Record.Roster)
			for range v.Record.DatedStreams() {
				want++
			}
		}
		if len(receiver.records) != want {
			t.Fatalf("tick %v: logged %d records from %d records in prepared versions", now, len(receiver.records), want)
		}
		for _, log := range receiver.records {
			if log.Time.After(now.Add(-17 * time.Minute)) {
				t.Errorf("%s log time %v is not far enough before collection time %v", log.EventName, log.Time, now)
			}
		}
		emitted += len(receiver.records)
	}
	if emitted < 20 || routed < 5 {
		t.Fatalf("no meaningful projection evidence: %d logs; %d routed calls", emitted, routed)
	}
}

type captureLogs struct {
	common.Emitter
	t       *testing.T
	records []otlp.LogRecord
}

func (c *captureLogs) Log(transport common.Transport, log otlp.LogRecord) {
	c.t.Helper()
	if transport != common.TransportGraph {
		c.t.Errorf("unexpected call record transport %q", transport)
	}
	switch log.EventName {
	case "teams.call", "teams.call_stream", "teams.call_participant":
	default:
		c.t.Errorf("unexpected wire event name %q", log.EventName)
	}
	c.records = append(c.records, log)
}

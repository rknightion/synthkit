// SPDX-License-Identifier: AGPL-3.0-only

package exchangetrace_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	exchangetrace "github.com/rknightion/synthkit/internal/construct/graph2otel/exchange-trace"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type traceOffers struct {
	capture
	tick        *common.Tick
	wire, fresh []string
}

func (o *traceOffers) Metric(m otlp.Metric) {
	for _, p := range m.Numbers {
		status := "-"
		if raw, ok := p.Attrs["status"]; ok {
			status = raw.(string)
		}
		point := fmt.Sprintf("%s/%s=%g", m.Name, status, p.Value)
		o.wire = append(o.wire, point)
		if h := o.tick.Polls.Offered(); h != nil && h == o.tick.Handoffs["m365.message_trace"] {
			o.fresh = append(o.fresh, point)
		}
	}
}

func TestTraceFreshStatusHandoffs(t *testing.T) {
	w := mailWorld(t)
	recipient := messagefacts.Member{TenantID: w.TenantID, UserID: w.Users[0].ID}
	base := time.Date(2026, 1, 6, 13, 0, 0, 0, time.UTC)
	reads := 0
	f := mailTraceFamily(t, func(_ string, _, to time.Time) []exchangetrace.EpisodeObservation {
		reads++
		row := func(status string, size *float64) exchangetrace.EpisodeObservation {
			return exchangetrace.EpisodeObservation{Episode: mailEpisode(t, w, recipient), Recipient: recipient, Received: to.Format(time.RFC3339), Status: status, Size: size}
		}
		switch reads {
		case 1:
			return []exchangetrace.EpisodeObservation{row("Failed", new(70.0)), row("", new(10.0)), row("Delivered", new(40.0))}
		case 2:
			missing := row("", nil)
			return []exchangetrace.EpisodeObservation{missing, missing, row("Failed", new(0.0))}
		default:
			return nil
		}
	})
	check := func(minute, rows int, wire, fresh []string) {
		t.Helper()
		tick := &common.Tick{Now: base.Add(time.Duration(minute) * time.Minute), World: w, Shape: shape.New("UTC", nil), Polls: &common.PollBatch{}, Handoffs: map[string]*common.Handoff{}}
		if minute == 20 {
			tick.Shape.SetVolumeMultiplier(0)
		}
		out := &traceOffers{tick: tick}
		tick.Emitter = out
		if err := f.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(out.wire, wire) {
			t.Errorf("minute %d: wire %v, want %v", minute, out.wire, wire)
		}
		if !slices.Equal(out.fresh, fresh) {
			t.Errorf("minute %d: fresh trace points %v, want %v", minute, out.fresh, fresh)
		}
		polls := tick.Polls.Completed()
		if minute%10 != 0 {
			if len(polls)+len(out.logs)+len(tick.Handoffs) != 0 {
				t.Fatal("cached read repeated observations")
			}
			return
		}
		want := common.PollSuccess
		if rows == 0 {
			want = common.PollEmpty
		}
		h := tick.Handoffs["m365.message_trace"]
		if len(polls) != 1 || polls[0].Result != want || h == nil || h.Rows != rows || len(out.logs) != rows {
			t.Fatalf("minute %d: wanted %s with %d rows and logs", minute, want, rows)
		}
	}
	const messages = "m365.message_trace.messages/"
	const bytes = "m365.message_trace.bytes/"
	first := []string{messages + "-=1", messages + "Delivered=1", messages + "Failed=1", bytes + "-=10", bytes + "Delivered=40", bytes + "Failed=70"}
	check(0, 3, first, first)
	check(1, 0, first, nil)
	// The pinned mapper seeds both counters for an accepted status even
	// when the byte delta is zero or the source omitted Size.
	next := []string{messages + "-=2", messages + "Delivered=1", messages + "Failed=2", bytes + "-=10", bytes + "Delivered=40", bytes + "Failed=70"}
	check(10, 2, next, []string{next[0], next[2], next[3], next[5]})
	check(20, 0, next, nil)
	check(30, 0, next, nil)
	if reads != 3 {
		t.Fatalf("source reads %d, want three", reads)
	}
}

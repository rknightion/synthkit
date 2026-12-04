// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
)

func TestGraph2otelCallsResumeEdgeNativeWire(t *testing.T) {
	const (
		tenant = "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb"
		peer   = "dddddddd-dddd-8ddd-addd-dddddddddddd"
		area   = "teams-calls-voice"
	)
	reg := Catalog()
	r, take := newGraph2otelWireCapture(t, reg)
	oracle, takeOracle := newGraph2otelWireCapture(t, reg)
	decl := graph2otelDecl + authoredVoiceTenant + `    teams_calls: {enabled: true}
    teams_call_workload: {employee_starts_per_seat_busy_hour: 30}
`
	add := func(r *Runner, text string) {
		t.Helper()
		bp, err := blueprint.Load([]byte(text), reg)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
	}
	add(r, decl+"    teams_network: {enabled: true}\n")
	add(r, strings.NewReplacer("graph-smoke", "calls-peer", tenant, peer).Replace(decl))
	add(oracle, decl+"    teams_network: {enabled: true}\n")

	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	set := func(on, pending bool) {
		t.Helper()
		row, err := r.SetGraph2otelArea(t.Context(), "graph-smoke", area, on)
		if err != nil || row.RequestedEnabled != on || row.Pending != pending || row.EffectiveEnabled != (on != pending) {
			t.Fatalf("set %s on=%t: %+v (%v)", area, on, row, err)
		}
	}
	version := func(row *logspb.LogRecord) int64 {
		for _, kv := range row.GetAttributes() {
			if kv.GetKey() == "version" {
				return kv.GetValue().GetIntValue()
			}
		}
		return 0
	}
	// Independent source IDs are deliberately fresh on both runners. Use the
	// actual source times and version to compare their ordinary publications.
	key := func(row *logspb.LogRecord) string {
		a := row.GetAttributes()
		return graph2otelString(a, "start_time") + "/" + graph2otelString(a, "end_time") + "/" + strconv.FormatInt(version(row), 10)
	}
	seen := map[string]bool{}
	var edgeID string
	var withheld int
	run := func(minute int, edge bool) (target, sibling int) {
		t.Helper()
		now := at.Add(time.Duration(minute) * time.Minute)
		for _, runner := range []*Runner{r, oracle} {
			if err := runner.RunOnce(t.Context(), now); err != nil {
				t.Fatal(err)
			}
		}
		var want, got []string
		for _, records := range graph2otelWireLogs(t, takeOracle()) {
			for _, row := range records {
				if row.GetEventName() == "teams.call" {
					want = append(want, key(row))
				}
			}
		}
		var batch []*logspb.LogRecord
		var edgeCall *logspb.LogRecord
		for _, records := range graph2otelWireLogs(t, take()) {
			for _, row := range records {
				name := row.GetEventName()
				if edge && (name == "graph2otel.startup" || name == "teams.ip_phone_policy") {
					t.Fatalf("off-grid resume emitted %s", name)
				}
				if name != "teams.call" && name != "teams.call_stream" && name != "teams.call_participant" {
					continue
				}
				a := row.GetAttributes()
				id := graph2otelString(a, "call_id")
				if id == "" || row.GetObservedTimeUnixNano() != uint64(now.UnixNano()) {
					t.Fatalf("at %s: wrong %s call ID or observation time: %q/%d", now, name, id, row.GetObservedTimeUnixNano())
				}
				switch graph2otelString(a, "tenant_id") {
				case peer:
					if name == "teams.call" {
						sibling++
					}
				case tenant:
					if !edge && id == edgeID {
						t.Fatalf("%s re-offered edge call %q as %s", now, id, name)
					}
					if name == "teams.call" {
						target++
						got = append(got, key(row))
						if edge {
							edgeCall = row
						}
					}
					batch = append(batch, row)
				default:
					t.Fatal("call projection lost its tenant attribution")
				}
			}
		}
		if edge {
			// An employee-only workload with no PSTN or app demand has one
			// record candidate, shared by its call, stream and roster rows.
			if target != 1 || sibling != 0 || len(want) != 0 {
				t.Fatalf("off-grid resume calls: target=%d peer=%d always-on=%d, want 1/0/0", target, sibling, len(want))
			}
			callAttrs := edgeCall.GetAttributes()
			start, startErr := time.Parse(time.RFC3339Nano, graph2otelString(callAttrs, "start_time"))
			end, endErr := time.Parse(time.RFC3339Nano, graph2otelString(callAttrs, "end_time"))
			duration := end.Sub(start)
			if startErr != nil || endErr != nil || start.Before(now.Add(-5*time.Minute)) || end.After(now) ||
				duration < 5*time.Second || duration > 5*time.Minute || edgeCall.GetTimeUnixNano() != uint64(start.UnixNano()) {
				t.Fatalf("edge has invalid recent source window: start=%s end=%s dispatch=%s", start, end, now)
			}
			var streams, participants int
			for _, row := range batch {
				a := row.GetAttributes()
				id := graph2otelString(a, "call_id")
				if edgeID == "" {
					edgeID = id
				}
				if id != edgeID || seen[id] {
					t.Fatalf("edge %s carries unexpected or previously published ID %q", row.GetEventName(), id)
				}
				if version(row) != 1 {
					t.Fatalf("edge %s is not a first version", row.GetEventName())
				}
				switch row.GetEventName() {
				case "teams.call_stream":
					streams++
					mediaStart, startErr := time.Parse(time.RFC3339Nano, graph2otelString(a, "start_time"))
					mediaEnd, endErr := time.Parse(time.RFC3339Nano, graph2otelString(a, "end_time"))
					if startErr != nil || endErr != nil || mediaStart.Before(start) || !mediaEnd.After(mediaStart) ||
						mediaEnd.After(end) || row.GetTimeUnixNano() != uint64(mediaStart.UnixNano()) {
						t.Fatalf("edge media source window %s to %s or native stamp %d invalid for call %s to %s", mediaStart, mediaEnd, row.GetTimeUnixNano(), start, end)
					}
				case "teams.call_participant":
					participants++
					if row.GetTimeUnixNano() != uint64(start.UnixNano()) {
						t.Fatalf("edge roster native stamp %d does not match call start %s", row.GetTimeUnixNano(), start)
					}
				}
			}
			if streams == 0 || participants < 2 {
				t.Fatalf("edge call lacks assessed streams or roster: %d/%d", streams, participants)
			}
		} else if minute >= 60 && minute <= 70 {
			withheld += len(want)
			if len(batch) != 0 {
				t.Fatalf("%s delivered %d muted call records", now, len(batch))
			}
		} else {
			slices.Sort(got)
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Fatalf("%s changed ordinary call versions versus always-on:\ngot %v\nwant %v", now, got, want)
			}
		}
		for _, row := range batch {
			seen[graph2otelString(row.GetAttributes(), "call_id")] = true
		}
		return target, sibling
	}

	var ordinary, peerWhileMuted, after int
	for minute := range 60 {
		if minute == 52 {
			set(false, true)
			set(true, false) // Coalesced before any off dispatch.
		}
		n, _ := run(minute, false)
		ordinary += n
		if minute == 0 && n != 0 {
			t.Fatal("cold startup emitted call records")
		}
	}
	set(false, true)
	set(false, true)
	for minute := 60; minute <= 70; minute++ {
		_, n := run(minute, false)
		peerWhileMuted += n
	}
	set(true, true)
	set(true, true)
	r.ApplyControl(control.State{VolumeMultiplier: 1, DisabledBlueprints: []string{"graph-smoke"}})
	run(71, false)
	if rows := r.Graph2otelAreas(); !slices.ContainsFunc(rows, func(row control.Graph2otelAreaStatus) bool {
		return row.Blueprint == "graph-smoke" && row.Area == area && row.Pending && row.BlockedBy == "blueprint_disabled"
	}) {
		t.Fatalf("disabled blueprint consumed the pending edge: %+v", rows)
	}
	r.ApplyControl(control.State{VolumeMultiplier: 1})
	run(72, true)
	set(true, false)
	run(72, false) // Same production timestamp cannot repeat the edge.
	for minute := 73; minute <= 90; minute++ {
		n, _ := run(minute, false)
		after += n
	}
	if ordinary == 0 || withheld == 0 || peerWhileMuted == 0 || after == 0 {
		t.Fatalf("ordinary records before/withheld/active peer/after = %d/%d/%d/%d", ordinary, withheld, peerWhileMuted, after)
	}
}

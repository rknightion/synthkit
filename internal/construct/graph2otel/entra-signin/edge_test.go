// SPDX-License-Identifier: AGPL-3.0-only

package entrasignin_test

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	entrasignin "github.com/rknightion/synthkit/internal/construct/graph2otel/entra-signin"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestEntraResumeRespectsSourceLimits(t *testing.T) {
	base := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	dispatch := func(f common.Family, w *common.World, minute int, mode common.AreaMode, volume float64) *capture {
		t.Helper()
		engine := &shape.Engine{}
		engine.SetVolumeMultiplier(volume)
		out := &capture{metrics: make(map[string]otlp.Metric)}
		if err := f.Emit(t.Context(), &common.Tick{World: w, Now: base.Add(time.Duration(minute) * time.Minute), Shape: engine, AreaMode: mode, Emitter: out}); err != nil {
			t.Fatal(err)
		}
		return out
	}

	world, err := common.NewWorld("entra-cap", common.TenantConfig{UserCount: new(2000)})
	if err != nil {
		t.Fatal(err)
	}
	selected, ordinary := entrasignin.NewProjection(), entrasignin.NewProjection()
	dispatch(selected, world, 0, common.AreaMuted, 0)
	dispatch(ordinary, world, 0, common.AreaNormal, 0)
	due := dispatch(ordinary, world, 5, common.AreaNormal, 100)
	resumed := dispatch(selected, world, 5, common.AreaResumed, 100)
	counts := map[string]int{}
	for _, rec := range due.logs {
		counts[entraStreamKey(rec)]++
	}
	if counts["entra.graph_activity"] != 10_000 || len(counts) != 6 {
		t.Fatalf("fixture must reach the Graph source cap with all six streams: %v", counts)
	}
	wantKinds := map[string]bool{}
	for kind, count := range counts {
		if count < 10_000 {
			wantKinds[kind] = true
		}
	}
	if len(wantKinds) == 0 || len(resumed.logs) != len(due.logs)+len(wantKinds) {
		t.Fatalf("ordinary/edge rows %d/%d; want exactly %d extra eligible non-full source rows", len(due.logs), len(resumed.logs), len(wantKinds))
	}
	assertSameEntraFacts(t, resumed.logs[:len(due.logs)], due.logs)
	assertEntraEdge(t, resumed.logs[len(due.logs):], base.Add(5*time.Minute), resumed.logs[:len(due.logs)], wantKinds)
	assertEntraActiveFacts(t, resumed, base, map[int]*capture{5: resumed})

	empty := *world
	empty.Users = nil
	for _, tc := range []struct {
		name   string
		world  *common.World
		volume float64
		want   int
	}{
		{"zero volume", world, 0, 0},
		{"no users", &empty, 1, 4},
		{"no office", &common.World{TenantID: world.TenantID, Seed: world.Seed, Domain: world.Domain}, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := entrasignin.NewProjection()
			dispatch(f, tc.world, 0, common.AreaMuted, 0)
			out := dispatch(f, tc.world, 1, common.AreaResumed, tc.volume)
			if len(out.logs) != tc.want {
				t.Fatalf("resume produced %d source rows, want %d", len(out.logs), tc.want)
			}
			for _, rec := range out.logs {
				for _, attr := range []string{"user_id", "user_principal_name", "user_principal_object_id", "scopes"} {
					if _, ok := rec.Attrs[attr]; ok {
						t.Errorf("app-only input emitted %s: %+v", attr, rec)
					}
				}
				if rec.Attrs["service_principal_id"] == nil || rec.Attrs["sign_in_event_types"] == "nonInteractiveUser" || rec.source != common.TransportBlob {
					t.Fatalf("app-only input created an unsupported row: %+v", rec)
				}
			}
			assertEntraActiveFacts(t, out, base, map[int]*capture{1: out})
		})
	}
}

func entraStreamKey(rec capturedLog) string {
	if rec.EventName == "entra.graph_activity" {
		return rec.EventName
	}
	return rec.EventName + "/" + key(rec.Attrs, "sign_in_event_types", "app_display_name")
}

func assertEntraEdge(t *testing.T, logs []capturedLog, now time.Time, prior []capturedLog, wantKinds map[string]bool) {
	t.Helper()
	if len(logs) != len(wantKinds) {
		t.Fatalf("resume at %v produced %d events; want %d new source rows", now, len(logs), len(wantKinds))
	}
	ids := map[string]bool{}
	times := map[time.Time]bool{}
	for _, rec := range prior {
		ids[entraEventID(rec)], times[rec.Time] = true, true
	}
	kinds := map[string]bool{}
	grid := now.Truncate(5 * time.Minute)
	for _, rec := range logs {
		kind := entraStreamKey(rec)
		if kinds[kind] || !wantKinds[kind] {
			t.Fatalf("unexpected or duplicate edge stream %q", kind)
		}
		kinds[kind] = true
		id := entraEventID(rec)
		if common.CanonicalTenantID(id) != id || ids[id] || times[rec.Time] || rec.Body == "" {
			t.Fatalf("edge row is not a new complete source observation: %+v", rec)
		}
		ids[id] = true
		lag := 10 * time.Minute
		transport := common.TransportBlob
		slowBlob := true
		switch {
		case rec.EventName == "entra.graph_activity":
			lag, slowBlob = 5*time.Minute, false
		case rec.Attrs["sign_in_event_types"] == "interactiveUser":
			lag, slowBlob, transport = 15*time.Minute, false, common.TransportGraph
		}
		to := grid.Add(-lag)
		inWindow := func(to time.Time) bool { return rec.Time.After(to.Add(-5*time.Minute)) && !rec.Time.After(to) }
		if rec.source != transport || (!inWindow(to) && !(slowBlob && inWindow(to.Add(-8*time.Minute)))) {
			t.Fatalf("edge time %v or transport %s is outside the original %s model at %v", rec.Time, rec.source, kind, now)
		}
	}
}

// Reconcile every cumulative point to the visible rows, by dimension and in
// dispatch order. Muted facts are deliberately absent from the oracle inputs.
func assertEntraActiveFacts(t *testing.T, out *capture, base time.Time, batches map[int]*capture) {
	t.Helper()
	type observations struct {
		start  time.Time
		values []int64
	}
	want := map[string]map[string]observations{}
	add := func(name, labels string, at time.Time, v int64) {
		if want[name] == nil {
			want[name] = map[string]observations{}
		}
		o := want[name][labels]
		if o.start.IsZero() {
			o.start = at.Truncate(5 * time.Minute)
		}
		o.values = append(o.values, v)
		want[name][labels] = o
	}
	labels := map[string][]string{
		"entra.signin.count":                     strings.Fields("result conditional_access_status risk_level_during_sign_in client_app_used"),
		"entra.graph_activity.requests":          strings.Fields("request_method response_status_code identity_type is_replay"),
		"entra.graph_activity.endpoint_requests": strings.Fields("normalized_path request_method response_status_class"),
		"entra.graph_activity.request.duration":  {"request_method"},
		"entra.graph_activity.response.size":     {"request_method"},
	}
	var minutes []int
	for minute := range batches {
		minutes = append(minutes, minute)
	}
	slices.Sort(minutes)
	now := base.Add(time.Duration(minutes[len(minutes)-1]) * time.Minute)
	for _, minute := range minutes {
		for _, rec := range batches[minute].logs {
			at, a := rec.Time, rec.Attrs
			if base.Add(time.Duration(minute)*time.Minute).Sub(at) > 20*time.Minute || rec.source == common.TransportGraph {
				continue
			}
			if rec.EventName == "entra.signin" {
				result := "success"
				if a["status_error_code"].(int64) != 0 {
					result = "failure"
				}
				add("entra.signin.count", result+"|"+key(a, labels["entra.signin.count"][1:]...), at, 1)
				continue
			}
			method := a["request_method"].(string)
			path := strings.Fields(rec.Body)[1]
			if a["identity_type"] == "user" {
				path = strings.Replace(path, a["user_id"].(string), "{id}", 1)
			}
			add("entra.graph_activity.endpoint_requests", fmt.Sprintf("%s|%s|%dxx", path, method, a["response_status_code"].(int64)/100), at, 1)
			add("entra.graph_activity.requests", key(a, labels["entra.graph_activity.requests"]...), at, 1)
			add("entra.graph_activity.request.duration", method, at, a["duration_ms"].(int64))
			add("entra.graph_activity.response.size", method, at, a["response_size_bytes"].(int64))
		}
	}
	if len(out.metrics) != len(want) || out.metricCalls != len(want) {
		t.Fatalf("got %d instruments in %d emissions, want %d in single emissions", len(out.metrics), out.metricCalls, len(want))
	}
	for name, groups := range want {
		m := out.metrics[name]
		for _, p := range m.Numbers {
			k := key(p.Attrs, labels[name]...)
			o := groups[k]
			delete(groups, k)
			if p.Value != float64(len(o.values)) || len(o.values) == 0 || !p.Start.Equal(o.start) || !p.Time.Equal(now) || len(p.Attrs) != len(labels[name]) {
				t.Fatalf("%s: sum point %v does not match %d active facts from %v", name, p, len(o.values), o.start)
			}
		}
		for _, p := range m.ExpHistograms {
			k := key(p.Attrs, labels[name]...)
			o := groups[k]
			delete(groups, k)
			if len(o.values) == 0 || p.Count != uint64(len(o.values)) || !p.Start.Equal(o.start) || !p.Time.Equal(now) || len(p.Attrs) != len(labels[name]) || !p.HasMinMax || p.Min != float64(slices.Min(o.values)) || p.Max != float64(slices.Max(o.values)) {
				t.Fatalf("%s: histogram point %v does not match %d active facts from %v", name, p, len(o.values), o.start)
			}
			if p.Scale < 20 {
				bucket := func(v float64) float64 { return math.Ceil(math.Ldexp(math.Log2(v), int(p.Scale)+1)) - 1 }
				if bucket(p.Max)-bucket(p.Min) < 160 {
					t.Fatalf("%s histogram dropped scale prematurely: %d", name, p.Scale)
				}
			}
			counts := p.Positive.BucketCounts
			if p.Scale > 20 || len(counts) == 0 || counts[0] == 0 || counts[len(counts)-1] == 0 || m.Kind != otlp.MetricExponentialHistogram {
				t.Fatalf("%s histogram has invalid scale, offset or kind: %+v", name, p)
			}
			assertBuckets(t, p, o.values)
		}
		if len(groups) != 0 {
			t.Fatalf("%s is missing %d active dimensions", name, len(groups))
		}
	}
}

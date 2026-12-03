// SPDX-License-Identifier: AGPL-3.0-only

package entrasignin_test

import (
	"context"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	entrasignin "github.com/rknightion/synthkit/internal/construct/graph2otel/entra-signin"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capturedLog struct {
	source common.Transport
	otlp.LogRecord
}

type capture struct {
	common.Emitter
	logs      []capturedLog
	metrics   map[string]otlp.Metric
	intervals int
}

func (c *capture) Log(source common.Transport, rec otlp.LogRecord) {
	c.logs = append(c.logs, capturedLog{source, rec})
}
func (c *capture) Metric(m otlp.Metric)               { c.metrics[m.Name] = m }
func (c *capture) CollectorInterval(common.Collector) { c.intervals++ }

func TestProjectionTenantFence(t *testing.T) {
	newWorld := func(seed, domain string) *common.World {
		t.Helper()
		world, err := common.NewWorld(seed, common.TenantConfig{Domain: domain, UserCount: new(2000)})
		if err != nil {
			t.Fatal(err)
		}
		return world
	}
	first := newWorld("signin-first", "first.example.org")
	foreign := newWorld("signin-second", "second.example.org")
	malformed := *first
	malformed.TenantID = "not-a-tenant-id"
	base := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	due := base.Add(5 * time.Minute)
	firstUsers := make(map[string]bool, len(first.Users))
	for _, user := range first.Users {
		firstUsers[user.ID] = true
	}

	for _, tc := range []struct {
		name  string
		world *common.World
		at    time.Time
		cold  bool
	}{
		{name: "foreign due tick", world: foreign, at: due},
		{name: "malformed ID on due tick", world: &malformed, at: due},
		{name: "missing world on repeated tick", at: base},
		{name: "malformed ID cannot bind first", world: &malformed, at: base, cold: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			family := entrasignin.NewProjection()
			engine := &shape.Engine{}
			emit := func(world *common.World, now time.Time) (*capture, error) {
				out := &capture{metrics: make(map[string]otlp.Metric)}
				err := family.Emit(context.Background(), &common.Tick{World: world, Shape: engine, Now: now, Emitter: out})
				return out, err
			}
			graphCount := func(out *capture) uint64 {
				var count uint64
				for _, point := range out.metrics["entra.graph_activity.request.duration"].ExpHistograms {
					count += point.Count
				}
				return count
			}
			var before uint64
			if !tc.cold {
				out, err := emit(first, base)
				if err != nil || graphCount(out) == 0 {
					t.Fatalf("first admitted world did not emit Graph activity: %v", err)
				}
				before = graphCount(out)
			}

			out, err := emit(tc.world, tc.at)
			if err == nil || out.intervals != 0 || len(out.metrics) != 0 || len(out.logs) != 0 {
				t.Errorf("rejected world: err=%v, %d intervals, %d metrics, %d logs; want error and no output", err, out.intervals, len(out.metrics), len(out.logs))
				for _, log := range out.logs {
					if id, ok := log.Attrs["user_id"].(string); ok && log.EventName == "entra.graph_activity" {
						t.Logf("delegated Graph activity from rejected world: user belongs to first world=%v, URI=%v", firstUsers[id], log.Attrs["request_uri"])
						break
					}
				}
			}

			// A separately supplied world for the same tenant must still get
			// the due window, even when it retries the exact rejected instant.
			retry := *first
			retry.TenantID = strings.ToUpper(first.TenantID)
			retryAt := tc.at
			if tc.world == nil {
				retryAt = due
			}
			out, err = emit(&retry, retryAt)
			if err != nil || out.intervals != len(family.Collectors) {
				t.Errorf("admitted retry: err=%v, %d intervals, want %d", err, out.intervals, len(family.Collectors))
			}
			var graphLogs uint64
			for _, log := range out.logs {
				if log.EventName == "entra.graph_activity" {
					graphLogs++
					if id, ok := log.Attrs["user_id"].(string); ok && !firstUsers[id] {
						t.Error("admitted retry emitted a user outside the bound world")
					}
					if uri := fmt.Sprint(log.Attrs["request_uri"]); !strings.HasPrefix(uri, "https://graph."+first.Domain+"/") {
						t.Errorf("admitted retry emitted a different domain: %s", uri)
					}
				}
			}
			if got := graphCount(out); graphLogs == 0 || got != before+graphLogs {
				t.Errorf("admitted retry: %d Graph logs, cumulative native count %d, prior %d", graphLogs, got, before)
			}
		})
	}
}

func TestEntraSignInAndGraphActivityProjection(t *testing.T) {
	world, err := common.NewWorld("entra-test", common.TenantConfig{UserCount: new(2000)})
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := (entrasignin.Config{}).Build()
	if err != nil || disabled.Emit != nil || len(disabled.Signals)+len(disabled.Collectors) != 0 {
		t.Fatalf("disabled family registered something: %+v, %v", disabled, err)
	}
	family, err := (entrasignin.Config{Enabled: true}).BuildProjection()
	if err != nil {
		t.Fatal(err)
	}
	wantCadences := map[string]string{
		"entra.signins.interactive": "graph/5m0s", "entra.signins.non_interactive.blob": "blob/5m0s",
		"entra.signins.service_principal.blob": "blob/5m0s", "entra.signins.managed_identity.blob": "blob/5m0s",
		"entra.signins.microsoft_service_principal": "blob/5m0s", "entra.graph_activity": "blob/5m0s",
	}
	for _, c := range family.Collectors {
		if got := fmt.Sprintf("%s/%s", c.Transport, c.Interval); wantCadences[c.Name] != got {
			t.Errorf("unexpected or duplicate collector %+v", c)
		}
		delete(wantCadences, c.Name)
	}
	if len(wantCadences) != 0 {
		t.Errorf("missing registered sources: %v", wantCadences)
	}

	users := map[string]string{}
	for _, user := range world.Users {
		users[user.ID] = user.UPN
	}
	eng := &shape.Engine{}
	base := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	seenEvents, seenSlices, seenIDs := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var metrics map[string]otlp.Metric
	var sawLateBlob bool
	wantSignin, wantRequests, wantEndpoints := map[string]float64{}, map[string]float64{}, map[string]float64{}
	wantHist := map[string][]int64{}
	for i := range 181 {
		now := base.Add(time.Duration(i) * time.Minute)
		out := capture{metrics: make(map[string]otlp.Metric)}
		tick := &common.Tick{World: world, Shape: eng, Now: now, Emitter: &out}
		if err := family.Emit(context.Background(), tick); err != nil {
			t.Fatal(err)
		}
		metrics = out.metrics
		for _, log := range out.logs {
			a := log.Attrs
			seenEvents[log.EventName] = true
			if log.Time.IsZero() || !log.Time.Before(now) || now.Sub(log.Time) > 30*time.Minute || log.Body == "" {
				t.Fatalf("bad event envelope: %+v at %v", log, now)
			}
			if now.Minute()%5 != 0 {
				t.Fatalf("%s emitted between polls at %v", log.EventName, now)
			}
			for _, key := range []string{"id", "request_id"} {
				if id, ok := a[key].(string); ok {
					if common.CanonicalTenantID(id) != id || id[14] != '4' || seenIDs[id] {
						t.Fatalf("non-fresh %s %q", key, id)
					}
					seenIDs[id] = true
				}
			}
			if upn, ok := a["user_principal_name"].(string); ok && users[fmt.Sprint(a["user_id"])] != upn {
				t.Fatalf("sign-in principal does not join to world: %v", log)
			}
			switch log.EventName {
			case "entra.signin":
				slice, ok := a["sign_in_event_types"].(string)
				if !ok || slice == "" || strings.Contains(slice, ",") {
					t.Fatalf("not a single sign-in type encoded as a string: %v", a)
				}
				seenSlices[slice] = true
				_, user := a["user_id"]
				if user != (slice == "interactiveUser" || slice == "nonInteractiveUser") || (log.source == common.TransportGraph) != (slice == "interactiveUser") {
					t.Fatalf("wrong actor or transport for %s: %+v", slice, log)
				}
				code, ok := a["status_error_code"].(int64)
				if !ok || (code != 0) != (log.Severity == otlp.SeverityWarn) {
					t.Fatalf("bad status severity or type: %+v", log)
				}
				if log.source == common.TransportBlob && now.Sub(log.Time) > 20*time.Minute {
					sawLateBlob = true
				} else if log.source == common.TransportBlob {
					attrs := maps.Clone(a)
					attrs["result"] = "success"
					if code != 0 {
						attrs["result"] = "failure"
					}
					wantSignin[key(attrs, "result", "conditional_access_status", "risk_level_during_sign_in", "client_app_used")]++
				}
			case "entra.graph_activity":
				code, ok := a["response_status_code"].(int64)
				if !ok || code < 200 || log.source != common.TransportBlob {
					t.Fatalf("unexpected Graph activity: %+v", log)
				}
				if replay, ok := a["is_replay"].(bool); !ok || replay {
					t.Fatalf("expected observed false replay flag, got %+v", log)
				}
				if a["identity_type"] == "user" {
					if _, ok := users[fmt.Sprint(a["user_id"])]; !ok || a["service_principal_id"] != nil || a["user_principal_object_id"] != a["user_id"] {
						t.Fatalf("delegated identity does not join to the real world: %+v", log)
					}
				} else if a["identity_type"] != "app" || a["user_id"] != nil || a["service_principal_id"] == nil {
					t.Fatalf("bad app-only caller: %+v", log)
				}
				wantRequests[key(a, "request_method", "response_status_code", "identity_type", "is_replay")]++
				method, path, _ := strings.Cut(log.Body, " ")
				path, _, _ = strings.Cut(path, " ")
				segments := strings.Split(path, "/")
				for i, part := range segments {
					if common.CanonicalTenantID(part) != "" {
						segments[i] = "{id}"
					}
				}
				wantEndpoints[key(map[string]any{"p": strings.Join(segments, "/"), "m": method, "s": fmt.Sprintf("%dxx", code/100)}, "p", "m", "s")]++
				for _, attr := range []string{"duration_ms", "response_size_bytes"} {
					v, ok := a[attr].(int64)
					if !ok {
						t.Fatalf("expected integer %s: %+v", attr, log)
					}
					k := attr + "/" + method
					wantHist[k] = append(wantHist[k], v)
				}
			default:
				t.Fatalf("unexpected event %q", log.EventName)
			}
		}
	}
	if !sawLateBlob {
		t.Error("fixture did not exercise the log-only stale blob sign-in path")
	}
	for _, event := range []string{"entra.signin", "entra.graph_activity"} {
		if !seenEvents[event] {
			t.Errorf("no event %s", event)
		}
	}
	for _, slice := range []string{"interactiveUser", "nonInteractiveUser", "servicePrincipal", "managedIdentity"} {
		if !seenSlices[slice] {
			t.Errorf("no sign-in slice %s", slice)
		}
	}
	for _, check := range []struct {
		name, unit string
		attrs      []string
		want       map[string]float64
	}{
		{"entra.signin.count", "{signin}", strings.Fields("result conditional_access_status risk_level_during_sign_in client_app_used"), wantSignin},
		{"entra.graph_activity.requests", "{request}", strings.Fields("request_method response_status_code identity_type is_replay"), wantRequests},
		{"entra.graph_activity.endpoint_requests", "{request}", strings.Fields("normalized_path request_method response_status_class"), wantEndpoints},
	} {
		m := metrics[check.name]
		if m.Name != check.name || m.Unit != check.unit || m.Kind != otlp.MetricSum || !m.Monotonic || m.Temporality != otlp.TemporalityCumulative {
			t.Errorf("missing or incorrect native sum: %+v (want %s)", m, check.name)
		}
		got := map[string]float64{}
		for _, p := range m.Numbers {
			if len(p.Attrs) != len(check.attrs) || p.Start.IsZero() || !p.Start.Before(p.Time) {
				t.Fatalf("bad cumulative start or labels: %+v", p)
			}
			got[key(p.Attrs, check.attrs...)] = p.Value
		}
		if len(check.want) == 0 || !maps.Equal(got, check.want) {
			t.Errorf("%s does not reconcile with records: got %v want %v", check.name, got, check.want)
		}
	}
	for name, m := range metrics {
		if m.Kind == otlp.MetricHistogram || len(m.Histograms) != 0 || strings.HasSuffix(name, "_bucket") {
			t.Errorf("unexpected classic histogram output: %+v", m)
		}
	}
	for _, check := range []struct{ name, unit, attr string }{
		{"entra.graph_activity.request.duration", "ms", "duration_ms"},
		{"entra.graph_activity.response.size", "By", "response_size_bytes"},
	} {
		m := metrics[check.name]
		if m.Name != check.name || m.Unit != check.unit || m.Kind != otlp.MetricExponentialHistogram || m.Temporality != otlp.TemporalityCumulative || len(m.ExpHistograms) == 0 {
			t.Errorf("missing or incorrect native histogram: %+v (want %s)", m, check.name)
		}
		for _, p := range m.ExpHistograms {
			observations := wantHist[check.attr+"/"+fmt.Sprint(p.Attrs["request_method"])]
			if len(p.Attrs) != 1 || len(observations) == 0 || p.Count != uint64(len(observations)) || !p.HasMinMax || p.Min != float64(slices.Min(observations)) || p.Max != float64(slices.Max(observations)) || p.Start.IsZero() || !p.Start.Before(p.Time) {
				t.Fatalf("histogram does not reconcile with request records: %+v", p)
			}
			assertBuckets(t, p, observations)
		}
	}

	// Do not replay a completed window or advance totals on a paused poll.
	for _, tc := range []struct {
		name   string
		after  time.Duration
		paused bool
	}{
		{"same poll", 181 * time.Minute, false},
		{"paused", 185 * time.Minute, true},
	} {
		if tc.paused {
			eng.SetVolumeMultiplier(0)
		}
		out := capture{metrics: make(map[string]otlp.Metric)}
		if err := family.Emit(context.Background(), &common.Tick{World: world, Shape: eng, Now: base.Add(tc.after), Emitter: &out}); err != nil {
			t.Fatal(err)
		}
		if len(out.logs) != 0 {
			t.Fatalf("%s produced %d events", tc.name, len(out.logs))
		}
		before := slices.Clone(metrics["entra.graph_activity.requests"].Numbers)
		after := out.metrics["entra.graph_activity.requests"].Numbers
		for i := range before {
			before[i].Time, after[i].Time = time.Time{}, time.Time{}
		}
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("%s changed cumulative series values or start times", tc.name)
		}
	}
}

func assertBuckets(t *testing.T, p otlp.ExponentialHistogramPoint, observations []int64) {
	t.Helper()
	counts := make([]uint64, len(p.Positive.BucketCounts))
	var sum int64
	var zero uint64
	for _, n := range observations {
		sum += n
		if n == 0 {
			zero++
			continue
		}
		var found bool
		for i := range counts {
			k := p.Positive.Offset + int32(i)
			lower := math.Exp2(math.Ldexp(float64(k), -int(p.Scale)))
			upper := math.Exp2(math.Ldexp(float64(k+1), -int(p.Scale)))
			if float64(n) > lower && float64(n) <= upper {
				counts[i]++
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("observation %d outside the emitted exponential buckets", n)
		}
	}
	if !slices.Equal(counts, p.Positive.BucketCounts) || sum != int64(p.Sum) || zero != p.ZeroCount || len(p.Negative.BucketCounts) != 0 || len(counts) > 160 {
		t.Fatalf("wrong exponential distribution: %+v", p)
	}
}

func key(attrs map[string]any, keys ...string) string {
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprint(attrs[k]))
	}
	return strings.Join(parts, "|")
}

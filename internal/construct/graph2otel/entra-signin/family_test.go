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
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/shape"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capturedLog struct {
	source common.Transport
	otlp.LogRecord
}

type capture struct {
	common.Emitter
	logs        []capturedLog
	metrics     map[string]otlp.Metric
	metricCalls int
	intervals   int
}

func (c *capture) Log(source common.Transport, rec otlp.LogRecord) {
	c.logs = append(c.logs, capturedLog{source, rec})
}
func (c *capture) Metric(m otlp.Metric) {
	c.metricCalls++
	c.metrics[m.Name] = m
}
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
		"entra.directory_audits": "graph/5m0s", "entra.network_access_traffic": "graph/5m0s",
		"entra.provisioning": "graph/15m0s", "entra.graph_notifications": "blob/5m0s",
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

	devices, err := devicefacts.NewRoster(world, len(world.Users))
	if err != nil {
		t.Fatal(err)
	}
	registration := map[string]string{}
	targets := map[string]bool{}
	display := map[string]string{}
	for i, d := range devices {
		registration[d.UserID] = string(d.EntraID)
		targets[d.Name] = true
		display[d.UserID] = world.Users[i].DisplayName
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
			for _, key := range []string{"id", "request_id", "transaction_id", "correlation_id", "change_id"} {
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
			case "entra.directory_audit":
				if log.source != common.TransportGraph || !targets[a["target_display_names"].(string)] || a["target_resource_count"] != int64(1) || log.Body != "Device: Update device (success)" || log.Severity != otlp.SeverityInfo {
					t.Fatalf("bad device update: %+v", log)
				}
			case "entra.provisioning":
				if log.source != common.TransportGraph || now.Minute()%15 != 0 || display[a["source_identity_id"].(string)] != a["source_identity_display_name"] || a["target_identity_id"] == a["source_identity_id"] || log.Body != "provisioning update: success" {
					t.Fatalf("bad profile sync: %+v", log)
				}
			case "entra.network_access_traffic":
				if log.source != common.TransportGraph || registration[a["user_id"].(string)] != a["device_id"] || a["is_agentic"] != false {
					t.Fatalf("bad connection: %+v", log)
				}
				if a["action"] == "block" {
					if log.Severity != otlp.SeverityWarn || a["destination_port"] != float64(0) || a["sent_bytes"] != float64(0) || a["received_bytes"] != float64(0) || !strings.HasPrefix(log.Body, "GSA internet blocked ") {
						t.Fatalf("bad block: %+v", log)
					}
				} else if a["action"] != "allow" || a["destination_port"] != float64(443) || log.Severity != otlp.SeverityInfo || a["received_bytes"].(float64) <= 0 || !strings.HasPrefix(log.Body, "GSA internet allowed ") {
					t.Fatalf("bad allow: %+v", log)
				}
			case "entra.graph_notifications":
				if log.source != common.TransportBlob || users[a["context_id"].(string)] == "" || a["result_status_code"] != int64(200) || a["duration_ms"].(int64) <= 0 || a["is_replay"] != false || log.Body != fmt.Sprint(a["operation_type"], ": ", a["result_description"]) {
					t.Fatalf("bad notification: %+v", log)
				}
			default:
				t.Fatalf("unexpected event %q", log.EventName)
			}
		}
	}
	if !sawLateBlob {
		t.Error("fixture did not exercise the log-only stale blob sign-in path")
	}
	for _, event := range []string{"entra.signin", "entra.graph_activity", "entra.directory_audit", "entra.provisioning", "entra.network_access_traffic", "entra.graph_notifications"} {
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

func TestEntraMutedWindowsDoNotAccumulate(t *testing.T) {
	world, err := common.NewWorld("entra-test", common.TenantConfig{UserCount: new(2000)})
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 7, 13, 0, 0, 0, time.UTC)
	dispatch := func(f common.Family, minute int, mode common.AreaMode, volume float64) *capture {
		t.Helper()
		engine := &shape.Engine{}
		engine.SetVolumeMultiplier(volume)
		out := &capture{metrics: make(map[string]otlp.Metric)}
		// This tap stands in for the discard emitter while muted so we can see
		// what the real source consumed, not just the absence of sent records.
		if err := f.Emit(t.Context(), &common.Tick{World: world, Shape: engine, Now: base.Add(time.Duration(minute) * time.Minute), Emitter: out, AreaMode: mode}); err != nil {
			t.Fatal(err)
		}
		return out
	}

	selected, alwaysOn := entrasignin.NewProjection(), entrasignin.NewProjection()
	// Start with a narrow distribution, then exercise downscale using the
	// wider window. Only the active ordinary and edge facts enter the oracle.
	const baselineVolume = .01
	baseline := dispatch(selected, 0, common.AreaNormal, baselineVolume)
	dispatch(alwaysOn, 0, common.AreaNormal, baselineVolume)
	if len(baseline.metrics) != 5 || len(baseline.logs) == 0 {
		t.Fatalf("fixture needs all five standing instruments, got %d metrics and %d events", len(baseline.metrics), len(baseline.logs))
	}

	if out := dispatch(selected, 1, common.AreaMuted, 1); len(out.logs) != 0 {
		t.Fatalf("muted off-grid tick collected %d events", len(out.logs))
	}
	hidden := dispatch(selected, 5, common.AreaMuted, 1)
	ordinary := dispatch(alwaysOn, 5, common.AreaNormal, 1)
	assertSameEntraFacts(t, hidden.logs, ordinary.logs)
	// Interactive and non-interactive share an app; platform and ordinary
	// service principals share a type. Together these labels identify all five sign-in streams.
	kinds := map[string]bool{}
	for _, log := range hidden.logs {
		kinds[entraStreamKey(log)] = true
	}
	if len(kinds) != 9 || kinds["entra.provisioning"] {
		t.Fatalf("muted due window did not consume all nine five-minute sources: %v", kinds)
	}

	// Provisioning is eligible for a demo sample even between its 15-minute polls.
	kinds["entra.provisioning"] = true
	resumed := dispatch(selected, 6, common.AreaResumed, 1)
	assertEntraEdge(t, resumed.logs, base.Add(6*time.Minute), hidden.logs, kinds)
	if resumed.intervals != 10 {
		t.Fatalf("off-grid resume: %d intervals, want ten", resumed.intervals)
	}
	assertEntraActiveFacts(t, resumed, base, map[int]*capture{0: baseline, 6: resumed})
	for _, minute := range []int{6, 5} {
		if out := dispatch(selected, minute, common.AreaResumed, 1); len(out.logs)+len(out.metrics)+out.intervals != 0 {
			t.Errorf("duplicate or older resume at minute %d produced output", minute)
		}
	}
	if out := dispatch(selected, 7, common.AreaNormal, 1); len(out.logs) != 0 {
		t.Fatalf("ordinary off-grid tick collected %d events", len(out.logs))
	} else {
		assertEntraCumulative(t, out.metrics, resumed.metrics, base.Add(7*time.Minute))
	}

	active := dispatch(selected, 10, common.AreaNormal, 1)
	want := dispatch(alwaysOn, 10, common.AreaNormal, 1)
	if len(want.logs) == 0 {
		t.Fatal("fixture needs active observations after resume")
	}
	assertSameEntraFacts(t, active.logs, want.logs)
	assertEntraActiveFacts(t, active, base, map[int]*capture{0: baseline, 6: resumed, 10: active})
	ids := map[string]bool{}
	for _, log := range hidden.logs {
		ids[entraEventID(log)] = true
	}
	for _, log := range active.logs {
		if ids[entraEventID(log)] {
			t.Fatalf("active window reused a discarded %s event", log.EventName)
		}
	}
	for name, prior := range baseline.metrics {
		for _, p := range prior.ExpHistograms {
			var downscaled bool
			for _, next := range active.metrics[name].ExpHistograms {
				if reflect.DeepEqual(p.Attrs, next.Attrs) && next.Scale < p.Scale && next.Count > p.Count && next.Start.Equal(p.Start) {
					downscaled = true
				}
			}
			if !downscaled {
				t.Errorf("fixture did not add active mass and downscale %s %v while retaining start", name, p.Attrs)
			}
		}
	}

	cold := entrasignin.NewProjection()
	// Cold start also scans the last scheduled provisioning window.
	coldStart := dispatch(cold, 5, common.AreaMuted, 1)
	wantCold := slices.Clone(hidden.logs)
	for _, rec := range dispatch(entrasignin.NewProjection(), 0, common.AreaNormal, 1).logs {
		if rec.EventName == "entra.provisioning" {
			wantCold = append(wantCold, rec)
		}
	}
	byTime := func(a, b capturedLog) int { return a.Time.Compare(b.Time) }
	slices.SortFunc(wantCold, byTime)
	slices.SortFunc(coldStart.logs, byTime)
	assertSameEntraFacts(t, coldStart.logs, wantCold)
	coldResume := dispatch(cold, 6, common.AreaResumed, 1)
	assertEntraEdge(t, coldResume.logs, base.Add(6*time.Minute), hidden.logs, kinds)
	assertSameEntraFacts(t, coldResume.logs, resumed.logs)
	assertEntraActiveFacts(t, coldResume, base, map[int]*capture{6: coldResume})

	if out := dispatch(selected, 11, common.AreaMuted, 1); len(out.logs)+len(out.metrics) != 0 {
		t.Fatal("off-grid mute produced logs or business metrics")
	}
	collision := dispatch(selected, 15, common.AreaResumed, 1)
	ordinary = dispatch(alwaysOn, 15, common.AreaNormal, 1)
	if len(collision.logs) != len(ordinary.logs)+10 || collision.intervals != 10 {
		t.Fatalf("due resume: %d events and %d intervals; want %d events and ten intervals", len(collision.logs), collision.intervals, len(ordinary.logs)+10)
	}
	assertSameEntraFacts(t, collision.logs[:len(ordinary.logs)], ordinary.logs)
	edge := collision.logs[len(ordinary.logs):]
	assertEntraEdge(t, edge, base.Add(15*time.Minute), collision.logs[:len(ordinary.logs)], kinds)
	assertEntraActiveFacts(t, collision, base, map[int]*capture{0: baseline, 6: resumed, 10: active, 15: collision})

	// The recent request can count even when its predecessor token is
	// older than the metric recency window. It is not a new sign-in.
	var sawOldToken bool
	for _, rec := range slices.Concat(resumed.logs, edge) {
		if rec.EventName == "entra.graph_activity" {
			issued, err := time.Parse(time.RFC3339Nano, fmt.Sprint(rec.Attrs["token_issued_at"]))
			sawOldToken = sawOldToken || (err == nil && rec.Time.Sub(issued) > 20*time.Minute)
		}
	}
	if !sawOldToken {
		t.Error("fixture needs a recent Graph request with an older token")
	}
}

func entraEventID(log capturedLog) string {
	switch log.EventName {
	case "entra.graph_activity":
		return log.Attrs["request_id"].(string)
	case "entra.graph_notifications":
		return log.Attrs["correlation_id"].(string)
	case "entra.network_access_traffic":
		return log.Attrs["transaction_id"].(string)
	default:
		return log.Attrs["id"].(string)
	}
}

func assertSameEntraFacts(t *testing.T, got, want []capturedLog) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("collected %d events, want %d", len(got), len(want))
	}
	withoutIDs := func(log capturedLog) capturedLog {
		log.Attrs = maps.Clone(log.Attrs)
		for _, key := range []string{"id", "request_id", "operation_id", "client_request_id", "correlation_id", "sign_in_activity_id", "transaction_id", "connection_id", "change_id", "cycle_id"} {
			delete(log.Attrs, key)
		}
		return log
	}
	for i := range want {
		if !reflect.DeepEqual(withoutIDs(got[i]), withoutIDs(want[i])) {
			t.Fatalf("source fact %d changed (event %s, time %v; want %s, %v)", i, got[i].EventName, got[i].Time, want[i].EventName, want[i].Time)
		}
	}
}

func assertEntraCumulative(t *testing.T, got, want map[string]otlp.Metric, now time.Time) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("at %v got %d instruments, want %d", now, len(got), len(want))
	}
	for name, expected := range want {
		// Only export timestamps move. All starts, dimensions, values, min/max,
		// zero counts, offsets, scales and dense bucket counts must match.
		expected.Numbers = slices.Clone(expected.Numbers)
		expected.ExpHistograms = slices.Clone(expected.ExpHistograms)
		for i := range expected.Numbers {
			expected.Numbers[i].Time = now
		}
		for i := range expected.ExpHistograms {
			expected.ExpHistograms[i].Time = now
		}
		if actual := got[name]; !reflect.DeepEqual(actual, expected) {
			t.Errorf("at %v %s differs from visible-only cumulative points (got %d sum / %d histogram series, want %d / %d)", now, name, len(actual.Numbers), len(actual.ExpHistograms), len(expected.Numbers), len(expected.ExpHistograms))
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

func TestEntraCompletedPolls(t *testing.T) {
	world, err := common.NewWorld("signin-polls", common.TenantConfig{UserCount: new(2000)})
	if err != nil {
		t.Fatal(err)
	}
	for i := range world.Sites {
		world.Sites[i].Location = time.UTC
	}
	family, err := (entrasignin.Config{Enabled: true}).BuildProjection()
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 7, 13, 0, 17, 0, time.UTC)
	for _, step := range []struct {
		minute int
		mode   common.AreaMode
		volume float64
		want   common.PollResult
	}{
		{0, common.AreaNormal, 1, common.PollSuccess},
		{5, common.AreaMuted, 0, common.PollEmpty},
		{6, common.AreaResumed, 1, ""},
		{10, common.AreaNormal, 0, common.PollEmpty},
		{10, common.AreaNormal, 1, ""},
		{15, common.AreaNormal, 0, common.PollEmpty},
	} {
		now := base.Add(time.Duration(step.minute) * time.Minute)
		engine := &shape.Engine{}
		engine.SetVolumeMultiplier(step.volume)
		out := &capture{metrics: make(map[string]otlp.Metric)}
		polls := &common.PollBatch{}
		if err := family.Emit(t.Context(), &common.Tick{World: world, Now: now, Shape: engine, AreaMode: step.mode, Emitter: out, Polls: polls}); err != nil {
			t.Fatal(err)
		}
		want := map[string]bool{}
		if step.want != "" {
			want = map[string]bool{
				"entra.signins.interactive":                 true,
				"entra.signins.non_interactive.blob":        false,
				"entra.signins.service_principal.blob":      false,
				"entra.signins.managed_identity.blob":       false,
				"entra.signins.microsoft_service_principal": false,
				"entra.graph_activity":                      false,
			}
			want["entra.directory_audits"] = true
			want["entra.network_access_traffic"] = true
			want["entra.graph_notifications"] = false
			if step.minute%15 == 0 {
				want["entra.provisioning"] = true
			}
		}
		latest := map[string]time.Time{}
		for _, rec := range out.logs {
			if rec.source != common.TransportGraph {
				continue
			}
			name := rec.EventName
			switch name {
			case "entra.signin":
				name = "entra.signins.interactive"
			case "entra.directory_audit":
				name = "entra.directory_audits"
			}
			if rec.Time.After(latest[name]) {
				latest[name] = rec.Time
			}
		}
		if step.want == common.PollSuccess && latest["entra.signins.interactive"].IsZero() {
			t.Fatal("expected interactive sign-ins in the populated window")
		}
		for _, p := range polls.Completed() {
			window, ok := want[p.Collector]
			delete(want, p.Collector)
			newest := latest[p.Collector]
			result := step.want
			if newest.IsZero() {
				if window {
					result = common.PollEmpty
				}
				newest = now.Add(-15*time.Minute - 17*time.Second)
			}
			cursor := newest.Add(-15 * time.Minute)
			if !ok || p.Result != result || !p.Finished.Equal(now) || p.Duration <= 0 {
				t.Errorf("%v unexpected completion %+v", now, p)
			}
			if window != (p.Watermark != nil) || (window && !p.Watermark.Equal(cursor)) {
				t.Errorf("%v wrong cursor for %s: %v", now, p.Collector, p.Watermark)
			}
		}
		if len(want) != 0 {
			t.Errorf("missing Entra completed polls at %v: %v", now, want)
		}
	}
}

// The role name and the app permission come from different modified properties.
// A union across the two records would put a grant on the wrong assignment.
func TestEntraAssignmentWindow(t *testing.T) {
	world, err := common.NewWorld("assignment", common.TenantConfig{UserCount: new(8)})
	if err != nil {
		t.Fatal(err)
	}
	family := entrasignin.NewProjection()
	base := time.Date(2026, 12, 21, 10, 15, 0, 0, time.UTC)
	for _, offset := range []int{0, 5, 10} {
		out := &capture{metrics: make(map[string]otlp.Metric)}
		now := base.Add(time.Duration(offset) * time.Minute)
		if err := family.Emit(t.Context(), &common.Tick{World: world, Now: now, Shape: &shape.Engine{}, Emitter: out}); err != nil {
			t.Fatal(err)
		}
		var roles, grants int
		for _, rec := range out.logs {
			if rec.EventName != "entra.directory_audit" || rec.Attrs["category"] == "Device" {
				continue
			}
			a := rec.Attrs
			if rec.source != common.TransportGraph || now.Sub(rec.Time) < 15*time.Minute || now.Sub(rec.Time) >= 20*time.Minute || a["initiator_service_principal_id"] == nil {
				t.Fatalf("bad assignment envelope: %+v", rec)
			}
			switch a["category"] {
			case "RoleManagement":
				roles++
				if a["role_name"] != "Purview Workload Content Writer" || a["granted_scope"] != nil || a["target_resource_count"] != int64(2) || rec.Body != "RoleManagement: Add member to role (success)" {
					t.Fatalf("bad role assignment: %+v", rec)
				}
			case "ApplicationManagement":
				grants++
				if a["granted_scope"] != "TeamSettings.Read.All" || a["role_name"] != nil || a["target_resource_count"] != int64(1) || rec.Body != "ApplicationManagement: Add app role assignment to service principal (success)" {
					t.Fatalf("bad app assignment: %+v", rec)
				}
			default:
				t.Fatalf("unexpected audit: %+v", rec)
			}
		}
		want := 0
		if offset == 5 {
			want = 1
		}
		if roles != want || grants != want {
			t.Fatalf("at %v got %d role and %d app assignments, want %d of each", now, roles, grants, want)
		}
	}
}

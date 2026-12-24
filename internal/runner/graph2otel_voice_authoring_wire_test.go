// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestGraph2otelVoiceAuthoringNativeWire(t *testing.T) {
	const calls = "    teams_calls: {enabled: true}\n"
	const phone = "    teams_phone: {enabled: true}\n"
	const derived = "    teams_call_metrics: {enabled: true}\n    teams_pstn: {enabled: true}\n    teams_voiceapps: {enabled: true}\n"
	// Without a call consumer, this profile must not be admitted or prepared.
	unusedProfile := strings.Replace(authoredVoiceProfile, "busy_hour: 48", "busy_hour: -1", 1)
	for _, tc := range []struct {
		name, config                string
		ticks                       int
		phone, voice, reports, logs bool
	}{
		{"joined", phone + calls + derived + authoredVoiceProfile, 91, true, true, true, true},
		{"logs off", phone + derived + authoredVoiceProfile, 91, true, true, true, false},
		{"no profile", phone + "    teams_pstn: {enabled: true}\n    teams_voiceapps: {enabled: true}\n", 91, true, true, false, false},
		{"phone only", phone + unusedProfile, 1, true, false, false, false},
		{"all off", "    teams_calls: {enabled: false}\n" + unusedProfile, 1, false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events, callMetrics := authoredVoiceCapture(t, tc.config, tc.ticks)
			if tc.reports != callMetrics {
				t.Errorf("positive teams.calls metric = %v, want %v", callMetrics, tc.reports)
			}
			if !tc.phone {
				if len(events) != 0 {
					t.Fatalf("disabled declaration emitted %d kinds of logs", len(events))
				}
				return
			}
			// Slot 2, not the first or an idle reserve, owns the authored number.
			numbers := map[string]string{}
			for _, row := range events["m365.teams.phone_number"] {
				a := row.GetAttributes()
				numbers[graph2otelString(a, "telephone_number")] = graph2otelString(a, "assignment_target_id")
			}
			var sortedNumbers []string
			for number := range numbers {
				sortedNumbers = append(sortedNumbers, number)
			}
			slices.Sort(sortedNumbers)
			if len(sortedNumbers) != 3 || sortedNumbers[0] == "" || numbers[sortedNumbers[0]] != "" || numbers[sortedNumbers[1]] == "" || numbers[sortedNumbers[2]] != "" {
				t.Fatalf("unexpected authored phone assignments: %v", numbers)
			}
			ingress := sortedNumbers[1]
			account := numbers[ingress]
			userPhone := ""
			for _, row := range events["m365.teams.user_configuration"] {
				a := row.GetAttributes()
				if graph2otelString(a, "id") == account {
					var phones []struct{ TelephoneNumber string }
					err := json.Unmarshal([]byte(graph2otelString(a, "telephone_numbers")), &phones)
					if err != nil || len(phones) != 1 {
						t.Fatalf("account has unexpected telephone_numbers: %v (%v)", phones, err)
					}
					userPhone = phones[0].TelephoneNumber
				}
			}
			if userPhone != ingress || len(events["m365.teams.sip_device"]) == 0 {
				t.Fatalf("missing account telephone join or authored SIP device: want %q, got %q", ingress, userPhone)
			}
			attendants := events["teams.auto_attendant"]
			if (len(attendants) > 0) != tc.voice {
				t.Fatalf("voice app emission = %v, want %v", len(attendants) > 0, tc.voice)
			}
			for _, row := range attendants {
				a := row.GetAttributes()
				id := graph2otelString(a, "auto_attendant_id")
				if owner := graph2otelString(a, "auto_attendant_application_instances"); owner != account || id == "" || id == account {
					t.Fatalf("attendant config should join its separate phone account: config %q owns %q, want %q", id, owner, account)
				}
			}
			reports, vaac := events["teams.pstn_call"], events["teams.auto_attendant_call"]
			if (len(reports) > 0) != tc.reports || (len(vaac) > 0) != tc.reports {
				t.Fatalf("PSTN rows = %d, VAAC rows = %d, want activity %v", len(reports), len(vaac), tc.reports)
			}
			callIDs := map[string]bool{}
			for _, row := range events["teams.call"] {
				callIDs[graph2otelString(row.GetAttributes(), "call_id")] = true
			}
			if (len(callIDs) > 0) != tc.logs {
				t.Fatalf("call log emission = %v, want %v", len(callIDs) > 0, tc.logs)
			}
			joined := false
			for _, row := range reports {
				a := row.GetAttributes()
				if graph2otelString(a, "callee_number") != ingress || graph2otelString(a, "user_id") != account || graph2otelString(a, "connectivity_type") != "operator_connect" {
					t.Fatalf("PSTN report did not use the authored number, route and account: %v", a)
				}
				joined = joined || callIDs[graph2otelString(a, "call_id")]
			}
			if joined != tc.logs {
				t.Fatalf("PSTN report joined a native call ID = %v, want %v", joined, tc.logs)
			}
			for _, row := range vaac {
				if graph2otelString(row.GetAttributes(), "auto_attendant") != graph2otelString(attendants[0].GetAttributes(), "auto_attendant_id") {
					t.Fatal("VAAC leg did not join the authored attendant config")
				}
			}
		})
	}
}

func TestGraph2otelVoiceAuthoringEffectiveStartupFingerprint(t *testing.T) {
	const healthPhone = "    selfobs_collectors: {enabled: true}\n    teams_phone: {enabled: true}\n"
	const calls = "    teams_calls: {enabled: true}\n"
	const nonFinite = "    teams_call_workload: {offered_inbound_per_busy_hour: .nan}\n"
	const zero = "    teams_call_workload: {}\n"
	fingerprint := func(t *testing.T, config string) string {
		t.Helper()
		events, _ := authoredVoiceCapture(t, config, 1)
		startup := events["graph2otel.startup"]
		if len(startup) != 1 || len(events["m365.teams.phone_number"]) == 0 {
			t.Fatalf("expected startup and phone inventory, got %d startup and %d number records", len(startup), len(events["m365.teams.phone_number"]))
		}
		fp := graph2otelString(startup[0].GetAttributes(), "config.fingerprint")
		if fp == "" {
			t.Fatal("missing startup config fingerprint")
		}
		return fp
	}
	withoutProfile := fingerprint(t, healthPhone)
	for _, tc := range []struct{ name, profile string }{{"finite", zero}, {"non-finite", nonFinite}} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fingerprint(t, healthPhone+tc.profile); got != withoutProfile {
				t.Fatal("unused workload changed the effective startup fingerprint")
			}
		})
	}
	if fingerprint(t, healthPhone+calls) == fingerprint(t, healthPhone+calls+zero) {
		t.Fatal("active explicit zero workload did not change the effective startup fingerprint")
	}
}

func TestGraph2otelCallsVoiceAreaNativeWire(t *testing.T) {
	const metricsTenant = "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb"
	const voiceTenant = "dddddddd-dddd-8ddd-addd-dddddddddddd"
	reg := Catalog()
	r, take := newGraph2otelWireCapture(t, reg)
	decl := graph2otelDecl + authoredVoiceTenant + authoredVoiceInventory + authoredVoiceProfile
	add := func(yaml string) {
		t.Helper()
		bp, err := blueprint.Load([]byte(yaml), reg)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
	}
	add(decl + "    teams_call_metrics: {enabled: true}\n")
	lanes := r.DeliveryManifest().Lanes
	if !slices.ContainsFunc(lanes, func(l ManifestLane) bool { return l.Sink == "otlpmetrics" && l.State == LaneExpected }) ||
		slices.ContainsFunc(lanes, func(l ManifestLane) bool { return l.Sink == "otlplogs" }) {
		t.Fatalf("metrics-only group advertised wrong lanes: %+v", lanes)
	}
	add(strings.NewReplacer("graph-smoke", "voice-peer", metricsTenant, voiceTenant).Replace(decl) +
		"    teams_voiceapps: {enabled: true}\n    teams_phone: {enabled: true}\n")
	setOff := func(bp string) {
		t.Helper()
		if row, err := r.SetGraph2otelArea(t.Context(), bp, "teams-calls-voice", false); err != nil || !row.Pending {
			t.Fatalf("mute %s: %+v (%v)", bp, row, err)
		}
	}
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	run := func(minutes int) {
		t.Helper()
		if err := r.RunOnce(t.Context(), start.Add(time.Duration(minutes)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	check := func(metricsOn, voiceOn bool) {
		t.Helper()
		payloads := take()
		positive, admin, phone := false, false, false
		for _, rows := range graph2otelWireLogs(t, payloads) {
			for _, row := range rows {
				if tenant := graph2otelString(row.GetAttributes(), "tenant_id"); tenant != voiceTenant {
					t.Fatalf("metrics-only group must not emit logs, got tenant %q event %q", tenant, row.GetEventName())
				}
				switch row.GetEventName() {
				case "teams.call_queue":
					admin = true
				case "m365.teams.phone_number":
					phone = true
				}
				if !voiceOn && strings.HasPrefix(row.GetEventName(), "teams.") {
					t.Errorf("muted voice event reached the receiver: %s", row.GetEventName())
				}
			}
		}
		voiceMetric := false
		for _, m := range graph2otelWireMetrics(t, payloads) {
			checkPoint := func(attrs []*commonpb.KeyValue) string {
				tenant := graph2otelString(attrs, "tenant_id")
				collector := graph2otelString(attrs, "io.m7kni.exporter.collector.name")
				phonePoint := strings.HasPrefix(m.GetName(), "m365.teams.") ||
					slices.Contains([]string{"teams.phone_numbers", "teams.user_configuration", "teams.sip_devices"}, collector)
				if (tenant == metricsTenant && !metricsOn) || (tenant == voiceTenant && !voiceOn && !phonePoint) {
					t.Errorf("muted group reached the receiver: %s tenant=%s collector=%q", m.GetName(), tenant, collector)
				}
				return tenant
			}
			for _, p := range m.GetSum().GetDataPoints() {
				if tenant := checkPoint(p.GetAttributes()); m.GetName() == "teams.calls" && tenant == metricsTenant {
					positive = positive || p.GetAsDouble() > 0 || p.GetAsInt() > 0
				}
			}
			for _, p := range m.GetGauge().GetDataPoints() {
				tenant := checkPoint(p.GetAttributes())
				voiceMetric = voiceMetric || tenant == voiceTenant && m.GetName() == "teams.call_queue.count"
			}
			for _, p := range m.GetHistogram().GetDataPoints() {
				checkPoint(p.GetAttributes())
			}
		}
		if positive != metricsOn || admin != voiceOn || voiceMetric != voiceOn || !phone {
			t.Fatalf("wire: positive calls=%t, admin=%t, queue gauge=%t, Phone=%t; want %t, %t, %t, true", positive, admin, voiceMetric, phone, metricsOn, voiceOn, voiceOn)
		}
	}
	for i := range 60 {
		run(i)
	}
	check(true, true)
	setOff("graph-smoke")
	run(60) // Both peer inventories are naturally due; only one tenant is muted.
	check(false, true)
	setOff("voice-peer")
	run(120) // The peer's independent Phone poll still writes current inventory.
	check(false, false)
}

// Follow the public YAML and native sink paths with no injected registry or world.
func authoredVoiceCapture(t *testing.T, config string, ticks int) (map[string][]*logspb.LogRecord, bool) {
	t.Helper()
	reg := Catalog()
	resolved, err := blueprint.Load([]byte(graph2otelDecl+authoredVoiceTenant+authoredVoiceInventory+config), reg)
	if err != nil {
		t.Fatal(err)
	}
	r, take := newGraph2otelWireCapture(t, reg)
	if err := r.AddBlueprint(resolved); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	for i := range ticks {
		if err := r.RunOnce(t.Context(), start.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	payloads := take()
	events := map[string][]*logspb.LogRecord{}
	for _, rows := range graph2otelWireLogs(t, payloads) {
		for _, row := range rows {
			if graph2otelString(row.GetAttributes(), "tenant_id") != "bbbbbbbb-bbbb-8bbb-bbbb-bbbbbbbbbbbb" {
				t.Fatalf("incorrect native tenant on %q", row.GetEventName())
			}
			events[row.GetEventName()] = append(events[row.GetEventName()], row)
		}
	}
	for _, m := range graph2otelWireMetrics(t, payloads) {
		if m.GetName() == "teams.calls" {
			for _, p := range m.GetSum().GetDataPoints() {
				if p.GetAsDouble() > 0 || p.GetAsInt() > 0 {
					return events, true
				}
			}
		}
	}
	return events, false
}

func newGraph2otelWireCapture(t *testing.T, reg *core.Registry) (*Runner, func() map[string][][]byte) {
	t.Helper()
	var mu sync.Mutex
	payloads := map[string][][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, "invalid gzip", http.StatusBadRequest)
			return
		}
		defer body.Close()
		data, err := io.ReadAll(body)
		if err != nil {
			http.Error(w, "invalid payload", http.StatusBadRequest)
			return
		}
		mu.Lock()
		payloads[r.URL.Path] = append(payloads[r.URL.Path], data)
		mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	r := New(Sinks{OTLPLogs: otlp.NewLogs(srv.URL, "", "", false), OTLPMetrics: otlp.NewMetrics(srv.URL, "", "", false)}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	return r, func() map[string][][]byte {
		mu.Lock()
		defer mu.Unlock()
		frames := payloads
		payloads = map[string][][]byte{}
		return frames
	}
}

func graph2otelWireLogs(t *testing.T, payloads map[string][][]byte) [][]*logspb.LogRecord {
	t.Helper()
	var logs [][]*logspb.LogRecord
	for _, data := range payloads["/v1/logs"] {
		for _, frame := range graph2otelResourceFrames(t, data) {
			var res logspb.ResourceLogs
			if err := proto.Unmarshal(frame, &res); err != nil {
				t.Fatal(err)
			}
			for _, scope := range res.GetScopeLogs() {
				logs = append(logs, scope.GetLogRecords())
			}
		}
	}
	return logs
}

func graph2otelWireMetrics(t *testing.T, payloads map[string][][]byte) []*metricspb.Metric {
	t.Helper()
	var metrics []*metricspb.Metric
	for _, data := range payloads["/v1/metrics"] {
		for _, frame := range graph2otelResourceFrames(t, data) {
			var res metricspb.ResourceMetrics
			if err := proto.Unmarshal(frame, &res); err != nil {
				t.Fatal(err)
			}
			for _, scope := range res.GetScopeMetrics() {
				metrics = append(metrics, scope.GetMetrics()...)
			}
		}
	}
	return metrics
}

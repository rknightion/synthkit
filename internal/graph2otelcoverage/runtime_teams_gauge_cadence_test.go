// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	logspb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	metricspb "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	metricdata "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

const teamsCadencePhone, teamsCadenceVoice = "cadence-phone", "cadence-voice"

type teamsCadenceTick struct {
	after, lastPoll time.Duration
	polls           int
	disabled        []string
	nonIncreasing   bool
}

func TestRegisteredTeamsStandingGaugeCadence(t *testing.T) {
	const minute = time.Minute
	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	checkRegisteredTeamsStandingGaugeCadence(t, start, []teamsCadenceTick{
		{-minute, 0, 0, []string{teamsCadencePhone, teamsCadenceVoice}, false},
		{0, 0, 1, nil, false},
		{6 * minute, 0, 1, nil, false},
		{30 * minute, 0, 1, []string{teamsCadenceVoice}, false},
		{59 * minute, 0, 1, nil, false},
		{60 * minute, 60 * minute, 2, nil, false},
		{180 * minute, 180 * minute, 3, nil, false},
		{181 * minute, 180 * minute, 3, nil, false},
	})
}

func TestRegisteredTeamsStandingGaugeUnevenDueTicks(t *testing.T) {
	// A 7s master ticker can deliver successive one-minute phases at +5s,
	// +61s and +124s. With a phase at :56, the first two actual times fall
	// in the same UTC minute. RunOnce injects those dispatched exporter times;
	// it does not run the due scheduler or turn these into source polls.
	start := time.Date(2026, 12, 21, 0, 1, 1, 0, time.UTC)
	checkRegisteredTeamsStandingGaugeCadence(t, start, []teamsCadenceTick{
		{after: 0, polls: 1},
		{after: 56 * time.Second, polls: 1},
		{after: 56 * time.Second, polls: 1, nonIncreasing: true},
		{after: 55 * time.Second, polls: 1, nonIncreasing: true},
		{after: 119 * time.Second, polls: 1},
	})
}

func checkRegisteredTeamsStandingGaugeCadence(t *testing.T, start time.Time, ticks []teamsCadenceTick) []*metricdata.ResourceMetrics {
	t.Helper()
	var mu sync.Mutex
	var metrics metricspb.ExportMetricsServiceRequest
	var logs logspb.ExportLogsServiceRequest
	var wireBytes int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		z, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer z.Close()
		data, err := io.ReadAll(z)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		merge := proto.UnmarshalOptions{Merge: true}
		switch r.URL.Path {
		case "/v1/metrics":
			wireBytes += r.ContentLength
			err = merge.Unmarshal(data, &metrics)
		case "/v1/logs":
			err = merge.Unmarshal(data, &logs)
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
	}))
	t.Cleanup(srv.Close)
	reg := runner.Catalog()
	run := runner.New(runner.Sinks{OTLPMetrics: otlp.NewMetrics(srv.URL, "", "", false), OTLPLogs: otlp.NewLogs(srv.URL, "", "", false)}, reg,
		runner.Options{SendShards: 1, SendDrainDeadline: 3 * time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	for _, arm := range []struct{ name, tenant, voice string }{
		{teamsCadencePhone, fixtureTenant, `
    voice:
      numbers: [{site: West, slot: 1, route: calling_plan, subscriber: 1}]`},
		{teamsCadenceVoice, voiceTenant, `
    voice:
      numbers: [{site: West, slot: 1, route: calling_plan, app: service}]
      queues: [{key: service, name: Service, site: West}]
    teams_voiceapps: {enabled: true}`},
	} {
		raw := fmt.Sprintf(`name: %s
environments: [{name: prod}]
integrations:
  graph2otel:
    tenant:
      id: %s
      domain: %s.example.com
      user_count: 4
      sites: [{name: West, country: GB, time_zone: Europe/London, phone_count: 2}]
    teams_phone: {enabled: true}
    selfobs_collectors: {enabled: true}%s
`, arm.name, arm.tenant, arm.name, arm.voice)
		bp, err := blueprint.Load([]byte(raw), reg)
		if err != nil {
			t.Fatal(err)
		}
		if err := run.AddBlueprint(bp); err != nil {
			t.Fatal(err)
		}
	}
	const queue = "teams.call_queue.count"
	gauges := map[string]string{
		"m365.teams.phone_numbers.total":                             "{number_capability}",
		"m365.teams.phone_numbers.unassigned":                        "{number}",
		"m365.teams.user_configuration.users":                        "{user}",
		"m365.teams.user_configuration.effective_policy_assignments": "{policy}",
		queue: "{call_queue}",
	}
	phoneCollectors := []string{"teams.phone_numbers", "teams.user_configuration", "teams.sip_devices"}
	voiceCollectors := append(slices.Clone(phoneCollectors), "teams.auto_attendants", "teams.call_queues")
	collectors := map[string][]string{fixtureTenant: phoneCollectors, voiceTenant: voiceCollectors}
	type series struct{ tenant, name, dimensions string }
	standing := map[string]map[series]float64{}
	priorLogs := map[[2]string]int{}
	pollIDs := map[string]bool{}
	var finalMetrics []*metricdata.ResourceMetrics
	for _, tick := range ticks {
		at := start.Add(tick.after)
		run.ApplyControl(control.State{VolumeMultiplier: 1, DisabledBlueprints: tick.disabled})
		if err := run.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		mu.Lock()
		metricFrames, logFrames, bytes := metrics.ResourceMetrics, logs.ResourceLogs, wireBytes
		finalMetrics = metricFrames
		metrics.Reset()
		logs.Reset()
		wireBytes = 0
		mu.Unlock()
		points := map[string]map[series]float64{fixtureTenant: {}, voiceTenant: {}}
		outcomes, finished := map[[2]string]float64{}, map[[2]string]float64{}
		for _, frame := range metricFrames {
			for _, scope := range frame.ScopeMetrics {
				for _, m := range scope.Metrics {
					if unit, ok := gauges[m.Name]; ok {
						if scope.GetScope().GetName() != exporterScope || teamsCadenceAttr(frame.GetResource().GetAttributes(), "service.name") != "graph2otel" || m.Unit != unit || m.GetGauge() == nil {
							t.Fatalf("%s %s: wrong native resource, scope, unit or type", tick.after, m.Name)
						}
						for _, p := range m.GetGauge().DataPoints {
							tenant := teamsCadenceAttr(p.Attributes, "tenant_id")
							if points[tenant] == nil || p.TimeUnixNano != uint64(at.UnixNano()) || p.StartTimeUnixNano != 0 {
								t.Fatalf("%s %s: wrong tenant or gauge clock", tick.after, m.Name)
							}
							var dims []string
							for _, a := range p.Attributes {
								if a.Key != "tenant_id" {
									dims = append(dims, a.Key+"="+a.Value.String())
								}
							}
							slices.Sort(dims)
							key := series{tenant, m.Name, strings.Join(dims, ";")}
							if _, dup := points[tenant][key]; dup {
								t.Fatalf("%s duplicate %+v", tick.after, key)
							}
							points[tenant][key] = p.GetAsDouble()
						}
					}
					for _, p := range m.GetSum().GetDataPoints() {
						if m.Name == "graph2otel.collection.outcomes" {
							outcomes[[2]string{teamsCadenceAttr(p.Attributes, "tenant_id"), teamsCadenceAttr(p.Attributes, "io.m7kni.exporter.collector.name")}] += p.GetAsDouble()
						}
					}
					if m.Name == "graph2otel.collection.last_timestamp" {
						for _, p := range m.GetGauge().GetDataPoints() {
							finished[[2]string{teamsCadenceAttr(p.Attributes, "tenant_id"), teamsCadenceAttr(p.Attributes, "io.m7kni.exporter.collector.name")}] = p.GetAsDouble()
						}
					}
				}
			}
		}
		for name, tenant := range map[string]string{teamsCadencePhone: fixtureTenant, teamsCadenceVoice: voiceTenant} {
			selected := !slices.Contains(tick.disabled, name)
			if !selected {
				if len(points[tenant]) != 0 {
					t.Errorf("%s %s: unselected gauge points", tick.after, name)
				}
			} else if tick.nonIncreasing {
				if len(points[tenant]) != 0 {
					t.Errorf("%s %s: non-increasing time emitted %d gauge points", tick.after, name, len(points[tenant]))
				}
			} else if tick.after == 0 {
				standing[tenant] = points[tenant]
				for gauge := range gauges {
					var found bool
					for key, val := range points[tenant] {
						if key.name == gauge {
							found = true
							if gauge == queue && (val != 1 || key.dimensions != `routing_method=string_value:"unknown"`) {
								t.Errorf("wrong queue census: %+v=%v", key, val)
							}
						}
					}
					if found != (gauge != queue || tenant == voiceTenant) {
						t.Errorf("%s: unexpected initial presence %t for %s", name, found, gauge)
					}
				}
			} else if !maps.Equal(points[tenant], standing[tenant]) {
				t.Errorf("%s %s: got %d gauge points, want %d unchanged current observations", tick.after, name, len(points[tenant]), len(standing[tenant]))
			}
			for _, collector := range collectors[tenant] {
				key := [2]string{tenant, collector}
				if !selected {
					if outcomes[key] != 0 || finished[key] != 0 {
						t.Errorf("%s %s: unselected poll evidence", tick.after, collector)
					}
					continue
				}
				if outcomes[key] != float64(tick.polls) || finished[key] != float64(start.Add(tick.lastPoll).Unix()) {
					t.Errorf("%s %s: got poll count %g, completion %g", tick.after, collector, outcomes[key], finished[key])
				}
			}
		}
		rows := map[[2]string]int{}
		for _, frame := range logFrames {
			for _, scope := range frame.ScopeLogs {
				for _, r := range scope.LogRecords {
					if !voiceCollectionSnapshot(r.EventName) {
						continue
					}
					tenant := teamsCadenceAttr(r.Attributes, "tenant_id")
					transport := "graph"
					if strings.HasPrefix(r.EventName, "teams.") {
						transport = "teams_admin"
					}
					if r.TimeUnixNano != 0 || r.ObservedTimeUnixNano != uint64(at.UnixNano()) || teamsCadenceAttr(r.Attributes, "ingest_transport") != transport || collectors[tenant] == nil || (transport == "teams_admin" && tenant != voiceTenant) {
						t.Fatalf("%s %s: wrong snapshot clock, tenant or transport", tick.after, r.EventName)
					}
					if r.EventName == "m365.teams.phone_inventory_snapshot" {
						id := teamsCadenceAttr(r.Attributes, "snapshot_id")
						if id == "" || pollIDs[id] {
							t.Errorf("%s replayed snapshot marker", tick.after)
						}
						pollIDs[id] = true
					}
					rows[[2]string{tenant, r.EventName}]++
				}
			}
		}
		switch {
		case tick.after == 0:
			priorLogs = rows
			if rows[[2]string{voiceTenant, "teams.call_queue"}] != 1 || rows[[2]string{voiceTenant, "m365.teams.phone_inventory_snapshot"}] != 2 || rows[[2]string{fixtureTenant, "m365.teams.phone_inventory_snapshot"}] != 2 {
				t.Errorf("wrong cold inventory logs: %v", rows)
			}
		case tick.after == tick.lastPoll:
			if !maps.Equal(rows, priorLogs) {
				t.Errorf("%s wrong due inventory log counts: %v", tick.after, rows)
			}
		case len(rows) != 0:
			t.Errorf("%s unexpected inventory logs: %v", tick.after, rows)
		}
		t.Logf("%s: phone=%d voice=%d inventory rows=%d compressed metrics bytes=%d", tick.after, len(points[fixtureTenant]), len(points[voiceTenant]), len(rows), bytes)
	}
	return finalMetrics
}

func teamsCadenceAttr(attrs []*commonpb.KeyValue, key string) string {
	for _, a := range attrs {
		if a.Key == key {
			return a.Value.GetStringValue()
		}
	}
	return ""
}

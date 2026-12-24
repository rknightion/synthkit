// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"compress/gzip"
	"context"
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
	"github.com/rknightion/synthkit/internal/sink/otlp"
	collector "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestGraph2otelTeamsEffectiveExporterCadence(t *testing.T) {
	const decl = graph2otelDecl + `    tenant:
      domain: example.org
      user_count: 4
      sites: [{name: office, country: GB, time_zone: UTC, phone_count: 2}]
    voice:
      numbers: [{site: office, slot: 1, route: calling_plan, app: service}]
      queues: [{key: service, name: Service, site: office}]
    teams_phone: {enabled: true}
    teams_voiceapps: {enabled: true}
    selfobs_collectors: {enabled: true}
`
	gauges := map[string]bool{
		"m365.teams.phone_numbers.total": true, "m365.teams.phone_numbers.unassigned": true,
		"m365.teams.user_configuration.users": true, "m365.teams.user_configuration.effective_policy_assignments": true,
		"teams.call_queue.count": true,
	}
	for _, tc := range []struct {
		name, override string
		interval       time.Duration
	}{
		{"high_dpm", "high_dpm: {metric_interval: 10s}\n", 10 * time.Second},
		{"default", "", time.Minute},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			var captured collector.ExportMetricsServiceRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/metrics" {
					http.NotFound(w, r)
					return
				}
				z, err := gzip.NewReader(r.Body)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				defer z.Close()
				data, err := io.ReadAll(z)
				if err == nil {
					mu.Lock()
					err = (proto.UnmarshalOptions{Merge: true}).Unmarshal(data, &captured)
					mu.Unlock()
				}
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
				}
			}))
			t.Cleanup(srv.Close)
			reg := Catalog()
			res, err := blueprint.Load([]byte(tc.override+decl), reg)
			if err != nil {
				t.Fatal(err)
			}
			r := New(Sinks{OTLPMetrics: otlp.NewMetrics(srv.URL, "", "", false)}, reg, Options{SendShards: 1})
			if err := r.AddBlueprint(res); err != nil {
				t.Fatal(err)
			}
			r.startQueues()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			})

			// Drive production phase seeding and the due-instance dispatcher on the
			// default master grid without starting Run or a wall-clock ticker.
			start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
			r.seedPhases(start)
			bp := r.blueprintSet()[0]
			var first time.Time
			observations := 0
			var standing map[[2]string]float64
			collectors := []string{"teams.phone_numbers", "teams.user_configuration", "teams.sip_devices", "teams.auto_attendants", "teams.call_queues"}
			for at := start; !at.After(start.Add(2 * time.Minute)); at = at.Add(5 * time.Second) {
				bp.resetBudgetWindow(at)
				if err := r.masterTickOne(ctx, bp, at); err != nil {
					t.Fatal(err)
				}
				r.tickBlueprintInstances(ctx, bp, at)
				r.tickBlueprintInstances(ctx, bp, at) // a repeated dispatch time must add no points
				if err := r.Flush(ctx); err != nil {
					t.Fatal(err)
				}
				mu.Lock()
				frames := captured.GetResourceMetrics()
				captured.Reset()
				mu.Unlock()

				points, counts, finished := teamsStandingSamples(t, frames, at, gauges)
				if first.IsZero() && len(points) > 0 {
					first = at
					standing = points
					keys := slices.Collect(maps.Keys(standing))
					for name := range gauges {
						if !slices.ContainsFunc(keys, func(key [2]string) bool { return key[0] == name }) {
							t.Errorf("cold tick missing %s", name)
						}
					}
				}
				if at.Sub(start) >= tc.interval && first.IsZero() {
					t.Fatal("no standing gauges in the first exporter interval")
				}
				if first.IsZero() || at.Sub(first)%tc.interval != 0 {
					if len(points)+len(counts)+len(finished) != 0 {
						t.Errorf("%v: unexpected observation between %s exporter ticks", at.Sub(start), tc.interval)
					}
					continue
				}
				if len(points) > 0 {
					observations++
				}
				if !maps.Equal(points, standing) {
					t.Errorf("%v: %s exporter emitted %d standing points, want %d with unchanged values and dimensions", at.Sub(start), tc.interval, len(points), len(standing))
				}
				for _, c := range collectors {
					if counts[c] != 1 || finished[c] != float64(first.Unix()) {
						t.Errorf("%v: %s polls=%g last completion=%g; want the initial poll only at %s", at.Sub(start), c, counts[c], finished[c], first)
					}
				}
			}
			t.Logf("%d observations of %d standing points; first at +%s; want %s cadence", observations, len(standing), first.Sub(start), tc.interval)
		})
	}
}

func teamsStandingSamples(t *testing.T, frames []*metricspb.ResourceMetrics, at time.Time, gauges map[string]bool) (map[[2]string]float64, map[string]float64, map[string]float64) {
	t.Helper()
	points := map[[2]string]float64{}
	counts, finished := map[string]float64{}, map[string]float64{}
	for _, frame := range frames {
		for _, scope := range frame.ScopeMetrics {
			for _, m := range scope.Metrics {
				switch {
				case gauges[m.Name]:
					for _, p := range m.GetGauge().GetDataPoints() {
						if p.TimeUnixNano != uint64(at.UnixNano()) || p.StartTimeUnixNano != 0 {
							t.Errorf("%s: %s has point time %d and start %d", at, m.Name, p.TimeUnixNano, p.StartTimeUnixNano)
						}
						var attrs []string
						for _, a := range p.Attributes {
							attrs = append(attrs, a.Key+"="+a.Value.GetStringValue())
						}
						slices.Sort(attrs)
						key := [2]string{m.Name, strings.Join(attrs, ";")}
						if _, dup := points[key]; dup {
							t.Errorf("%s: duplicate standing point %v", at, key)
						}
						points[key] = p.GetAsDouble()
					}
				case m.Name == "graph2otel.collection.outcomes":
					for _, p := range m.GetSum().GetDataPoints() {
						counts[graph2otelString(p.Attributes, "io.m7kni.exporter.collector.name")] += p.GetAsDouble()
					}
				case m.Name == "graph2otel.collection.last_timestamp":
					for _, p := range m.GetGauge().GetDataPoints() {
						finished[graph2otelString(p.Attributes, "io.m7kni.exporter.collector.name")] = p.GetAsDouble()
					}
				}
			}
		}
	}
	return points, counts, finished
}

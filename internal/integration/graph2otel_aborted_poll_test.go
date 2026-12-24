// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"compress/gzip"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	m365health "github.com/rknightion/synthkit/internal/construct/graph2otel/m365-health"
	selfobscollectors "github.com/rknightion/synthkit/internal/construct/graph2otel/selfobs-collectors"
	teamsnetwork "github.com/rknightion/synthkit/internal/construct/graph2otel/teams-network"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"
)

func TestGraph2otelAbortedPollAccounting(t *testing.T) {
	for _, name := range []string{"health-enabled", "health-disabled"} {
		t.Run(name, func(t *testing.T) {
			observe := name == "health-enabled"
			start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
			firstPoll := start.Add(time.Minute)
			lastPoll := firstPoll.Add(time.Hour)
			recovery := lastPoll.Add(2 * time.Minute)
			network := buildPollFamily(t, (teamsnetwork.Config{Enabled: true}).Build)
			m365 := buildPollFamily(t, (m365health.Config{Enabled: true}).Build)
			health := buildPollFamily(t, (selfobscollectors.Config{Enabled: observe}).Build)
			var interrupt context.CancelFunc
			emitNetwork := network.Emit
			network.Emit = func(ctx context.Context, tick *common.Tick) error {
				err := emitNetwork(ctx, tick)
				// Cancel after the real network producer advances its schedule,
				// but before M365 can run, with no timing race.
				if interrupt != nil {
					interrupt()
				}
				return err
			}
			prepareErr := errors.New("test preparation failed")
			prepare := func(_ context.Context, tick *common.Tick) error {
				if tick.Now.Equal(start) {
					return prepareErr
				}
				return nil
			}
			model := buildPollExporter(t, []common.Family{network, m365, health}, prepare)
			var metrics []otlp.MetricResource
			var logs []otlp.LogResource
			sinkErr := errors.New("test metrics sink rejected export")
			var sinkReject bool
			w := &core.World{
				OTLPMetrics: pollTickWriter[otlp.MetricResource](func(rs []otlp.MetricResource) error {
					metrics = append(metrics, rs...)
					if sinkReject {
						return sinkErr
					}
					return nil
				}),
				OTLPLogs: pollTickWriter[otlp.LogResource](func(rs []otlp.LogResource) error {
					logs = append(logs, rs...)
					return nil
				}),
			}
			abort := func(now time.Time, cancelAfterNetwork bool, want error) {
				t.Helper()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if cancelAfterNetwork {
					interrupt = cancel
				}
				err := model.Tick(ctx, now, w)
				interrupt = nil
				if !errors.Is(err, want) || len(metrics) != 0 || len(logs) != 0 {
					t.Fatalf("aborted tick at %v: error %v, want %v; flushed %d metric and %d log resources", now, err, want, len(metrics), len(logs))
				}
			}
			abort(start, false, prepareErr)
			abort(firstPoll, true, context.Canceled)
			abort(firstPoll.Add(time.Minute), true, context.Canceled) // no new network poll is due
			abort(lastPoll, true, context.Canceled)                   // the second network poll is due
			abort(lastPoll.Add(time.Minute), true, context.Canceled)

			for i, now := range []time.Time{recovery, recovery.Add(time.Minute)} {
				metrics, logs = nil, nil
				sinkReject = i == 0
				var wantErr error
				if sinkReject {
					wantErr = sinkErr
				}
				if err := model.Tick(t.Context(), now, w); !errors.Is(err, wantErr) {
					t.Fatalf("export at %v: error %v, want %v", now, err, wantErr)
				}
				if !observe {
					if len(pollMetricPoints(metrics, "teams.network_subnet.csv_coverage", "")) == 0 {
						t.Fatal("health-disabled recovery lost the network gauge")
					}
					for _, r := range metrics {
						for _, m := range r.Metrics {
							if strings.HasPrefix(m.Name, "graph2otel.collection.") || strings.HasPrefix(m.Name, "io.m7kni.exporter.collector.") || m.Name == "graph2otel.collector.availability" || m.Name == "graph2otel.collector.watermark_timestamp" {
								t.Fatalf("health-disabled recovery emitted %s", m.Name)
							}
						}
					}
				} else {
					for _, collector := range network.Collectors {
						assertPollAccounting(t, metrics, collector, now, lastPoll, start, 2)
					}
					for _, collector := range m365.Collectors {
						assertPollAccounting(t, metrics, collector, now, recovery, start, 1)
					}
					if len(pollMetricPoints(metrics, "io.m7kni.exporter.collector.errors", "")) != 0 || len(pollMetricPoints(metrics, "graph2otel.collector.watermark_timestamp", "")) != 0 {
						t.Fatal("interruption or sink rejection manufactured a source error or watermark")
					}
				}
				var startup []otlp.LogRecord
				for _, r := range logs {
					for _, event := range r.Records {
						if strings.HasPrefix(event.EventName, "teams.") {
							t.Fatalf("failed tick's network log was replayed: %s", event.EventName)
						}
						if event.EventName == "graph2otel.startup" {
							startup = append(startup, event)
						}
					}
				}
				if observe && i == 0 {
					if len(startup) != 1 || !startup[0].Time.Equal(start) || !startup[0].ObservedTime.Equal(now) {
						t.Fatalf("startup must be rendered on first export with original process time: %v", startup)
					}
				} else if len(startup) != 0 {
					t.Fatalf("unexpected startup records: %v", startup)
				}
			}
		})
	}
}

// The runner can reach a due construct after the master tick has exhausted
// its deadline. Expire the context at that seam, not at RunOnce's entry gate.
func TestGraph2otelExpiredNetworkTick(t *testing.T) {
	payloads := make(chan []byte, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/logs" {
			http.NotFound(w, r)
			return
		}
		z, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer z.Close()
		body, err := io.ReadAll(z)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case payloads <- body:
		default:
			http.Error(w, "unexpected extra log request", http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	reg := runner.Catalog()
	b, err := blueprint.Load([]byte(`name: interrupted-network
environments: [{name: prod}]
integrations:
  graph2otel:
    teams_network: {enabled: true}
    selfobs_collectors: {enabled: true}
`), reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics := otlp.NewMetrics("", "", "", true)
	metrics.Capture = true
	r := runner.New(runner.Sinks{OTLPLogs: otlp.NewLogs(srv.URL, "", "", false), OTLPMetrics: metrics}, reg, runner.Options{SendShards: 1, SendDrainDeadline: 2 * time.Second})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	}()
	if err := r.AddBlueprint(b); err != nil {
		t.Fatal(err)
	}
	expire := true
	r.SetTickObserver(func(ctx context.Context, _, kind, _ string, tick func(context.Context) error) error {
		if expire && kind == graph2otel.Kind {
			expired, cancel := context.WithDeadline(ctx, time.Unix(1, 0))
			defer cancel()
			return tick(expired)
		}
		return tick(ctx)
	})
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	if err := r.RunOnce(t.Context(), start); !errors.Is(err, context.DeadlineExceeded) || len(payloads) != 0 || len(metrics.Captured()) != 0 {
		t.Fatalf("expired tick: err=%v log requests=%d metric resources=%d", err, len(payloads), len(metrics.Captured()))
	}
	expire = false
	now := start.Add(time.Minute)
	if err := r.RunOnce(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	for _, c := range buildPollFamily(t, (teamsnetwork.Config{Enabled: true}).Build).Collectors {
		assertPollAccounting(t, metrics.Captured(), c, now, now, start, 1)
	}
	seen := map[string]int{}
	for len(payloads) > 0 { // RunOnce has synchronously flushed the queues.
		for _, frame := range graph2otelResourceFrames(t, <-payloads) {
			var res logspb.ResourceLogs
			if err := proto.Unmarshal(frame, &res); err != nil {
				t.Fatal(err)
			}
			for _, scope := range res.GetScopeLogs() {
				for _, rec := range scope.GetLogRecords() {
					seen[rec.GetEventName()]++
					if rec.GetObservedTimeUnixNano() != uint64(now.UnixNano()) || (rec.GetEventName() == "graph2otel.startup" && rec.GetTimeUnixNano() != uint64(start.UnixNano())) {
						t.Fatalf("wrong recovery log time: %v", rec)
					}
				}
			}
		}
	}
	if seen["graph2otel.startup"] != 1 || seen["teams.network_site"] == 0 || seen["teams.pstn_gateway"] == 0 || seen["teams.sip_devices_configuration"] == 0 {
		t.Errorf("first healthy tick did not offer startup and all due network snapshots: %v", seen)
	}
}

func TestGraph2otelPollCancellationBoundaries(t *testing.T) {
	for _, phase := range []string{"before-prepare", "between-producers", "after-accounting", "between-renderers", "before-flush", "during-log-write"} {
		t.Run(phase, func(t *testing.T) {
			start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			network := buildPollFamily(t, (teamsnetwork.Config{Enabled: true}).Build)
			health := buildPollFamily(t, (selfobscollectors.Config{Enabled: true}).Build)
			m365 := buildPollFamily(t, (m365health.Config{Enabled: true}).Build)
			render := health.AfterPolls
			health.AfterPolls = func(ctx context.Context, tick *common.Tick) error {
				if ctx.Err() != nil {
					t.Error("entered collector-health renderer after cancellation")
				}
				return render(ctx, tick)
			}
			var families []common.Family
			interrupt := func(context.Context, *common.Tick) error { cancel(); return nil }
			switch phase {
			case "before-prepare":
				cancel()
			case "between-producers":
				families = append(families, m365, common.Family{Emit: interrupt})
			case "after-accounting":
				families = append(families, common.Family{AccountPolls: func(*common.Tick) error { cancel(); return nil }})
			case "between-renderers":
				families = append(families, common.Family{AfterPolls: interrupt})
			}
			families = append(families, network, health)
			if phase == "before-flush" {
				families = append(families, common.Family{AfterPolls: interrupt})
			}
			model := buildPollExporter(t, families, func(ctx context.Context, _ *common.Tick) error {
				if ctx.Err() != nil {
					t.Error("entered prepare after cancellation")
				}
				return nil
			})
			var metrics []otlp.MetricResource
			var logs []otlp.LogResource
			logErr := errors.New("log offer refused")
			logOffer := phase == "during-log-write"
			w := &core.World{
				OTLPMetrics: pollTickWriter[otlp.MetricResource](func(rs []otlp.MetricResource) error { metrics = append(metrics, rs...); return nil }),
				OTLPLogs: pollTickWriter[otlp.LogResource](func(rs []otlp.LogResource) error {
					logs = append(logs, rs...)
					if logOffer {
						cancel()
						return logErr
					}
					return nil
				}),
			}
			err := model.Tick(ctx, start, w)
			if !errors.Is(err, context.Canceled) || errors.Is(err, logErr) != logOffer || len(metrics) != 0 || (len(logs) > 0) != logOffer {
				t.Errorf("cancelled tick: err=%v metric resources=%d log resources=%d", err, len(metrics), len(logs))
			}
			abortedLogs := logs
			metrics, logs = nil, nil
			now := start.Add(time.Minute)
			if err := model.Tick(t.Context(), now, w); err != nil {
				t.Fatal(err)
			}
			networkDue := phase == "before-prepare" || phase == "between-producers"
			finished := start
			if networkDue {
				finished = now
			}
			for _, c := range network.Collectors {
				assertPollAccounting(t, metrics, c, now, finished, start, 1)
			}
			if phase == "between-producers" {
				for _, c := range m365.Collectors {
					assertPollAccounting(t, metrics, c, now, start, start, 1)
				}
			}
			var startup, sites int
			for _, r := range append(abortedLogs, logs...) {
				for _, rec := range r.Records {
					switch rec.EventName {
					case "graph2otel.startup":
						startup++
						if !rec.Time.Equal(start) || rec.ObservedTime.Equal(start) != logOffer {
							t.Errorf("wrong startup offer time: source=%v observed=%v", rec.Time, rec.ObservedTime)
						}
					case "teams.network_site":
						if rec.ObservedTime.Equal(now) {
							sites++
						}
					}
				}
			}
			if startup != 1 || (sites > 0) != networkDue {
				t.Errorf("recovery: startup=%d network sites=%d, want one startup and network due=%t", startup, sites, networkDue)
			}
		})
	}
}

func TestGraph2otelDuplicatePollAccounting(t *testing.T) {
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	network := buildPollFamily(t, (teamsnetwork.Config{Enabled: true}).Build)
	m365 := buildPollFamily(t, (m365health.Config{Enabled: true}).Build)
	health := buildPollFamily(t, (selfobscollectors.Config{Enabled: true}).Build)
	duplicate := common.Family{Emit: func(_ context.Context, tick *common.Tick) error {
		if tick.Now.Equal(start) {
			tick.RecordCompletedPoll(common.CompletedPoll{
				Collector: "teams.network_topology", Finished: start, Result: common.PollSuccess,
			})
		}
		return nil
	}}
	model := buildPollExporter(t, []common.Family{network, duplicate, m365, health}, nil)
	var metrics []otlp.MetricResource
	w := &core.World{OTLPMetrics: pollTickWriter[otlp.MetricResource](func(rs []otlp.MetricResource) error {
		metrics = append(metrics, rs...)
		return nil
	})}
	if err := model.Tick(t.Context(), start, w); err == nil || !strings.Contains(err.Error(), `invalid or repeated poll timing for "teams.network_topology"`) || len(metrics) != 0 {
		t.Fatalf("duplicate tick: error=%v, flushed %d metric resources", err, len(metrics))
	}
	now := start.Add(time.Minute)
	if err := model.Tick(t.Context(), now, w); err != nil {
		t.Fatal(err)
	}
	for _, c := range append(network.Collectors, m365.Collectors...) {
		assertPollAccounting(t, metrics, c, now, start, start, 1)
	}
}

func assertPollAccounting(t *testing.T, metrics []otlp.MetricResource, collector common.Collector, now, finished, started time.Time, count float64) {
	t.Helper()
	name := collector.Name
	points := pollMetricPoints(metrics, "graph2otel.collection.outcomes", name)
	if len(points) != 1 || points[0].Value != count || !points[0].Start.Equal(started) || !points[0].Time.Equal(now) || points[0].Attrs["result"] != "success" || points[0].Attrs["ingest_transport"] != string(collector.Transport) {
		t.Errorf("%s: expected %v cumulative successes at %v (start %v), got %v", name, count, now, started, points)
	}
	points = pollMetricPoints(metrics, "graph2otel.collection.last_timestamp", name)
	if len(points) != 1 || points[0].Value != float64(finished.Unix()) || !points[0].Time.Equal(now) {
		t.Errorf("%s: expected finish %v at export %v, got %v", name, finished, now, points)
	}
	points = pollMetricPoints(metrics, "graph2otel.collector.availability", name)
	if len(points) != 1 || points[0].Attrs["state"] != "healthy" || points[0].Attrs["reason"] != "success" || points[0].Value != 1 {
		t.Errorf("%s: expected healthy/success, got %v", name, points)
	}
}

func pollMetricPoints(resources []otlp.MetricResource, name, collector string) []otlp.NumberPoint {
	var points []otlp.NumberPoint
	for _, r := range resources {
		for _, m := range r.Metrics {
			if m.Name != name {
				continue
			}
			for _, p := range m.Numbers {
				if collector == "" || p.Attrs["io.m7kni.exporter.collector.name"] == collector {
					points = append(points, p)
				}
			}
		}
	}
	return points
}

func buildPollFamily(t *testing.T, build func() (common.Family, error)) common.Family {
	t.Helper()
	f, err := build()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func buildPollExporter(t *testing.T, families []common.Family, prepare common.Prepare) core.Construct {
	t.Helper()
	topology, err := common.ResolveTopology("poll-accounting", common.TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	x, err := graph2otel.BuildWithProcessContext(topology, families, prepare, []byte("{}"), false)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

type pollTickWriter[T any] func([]T) error

func (f pollTickWriter[T]) Write(_ context.Context, rs []T) error { return f(rs) }

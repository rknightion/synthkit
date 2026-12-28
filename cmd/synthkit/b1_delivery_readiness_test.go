// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/config"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/ha"
	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/pushhook"
	"github.com/rknightion/synthkit/internal/pushstatus"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	colllogs "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collmetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

const b1Allowance = 5 * time.Second
const b1Witness = "teams.ip_phone_policy"
const b1Other = "example.optional"

var b1ModelStart = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

type b1Transport func(*http.Request) (*http.Response, error)

func (f b1Transport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type b1Wire struct {
	path   string
	logs   colllogs.ExportLogsServiceRequest
	metric collmetrics.ExportMetricsServiceRequest
}

type b1Harness struct {
	r           *runner.Runner
	ps          *pushstatus.Store
	logs        *otlp.LogsSink
	metrics     *otlp.MetricsSink
	stock       *blueprint.Resolved
	reg         *core.Registry
	http        http.Handler
	clock       time.Time
	allowance   time.Duration
	mu          sync.Mutex // protects concurrent receiver appends
	wire        []*b1Wire
	respondLogs func(context.Context, *b1Wire) (int, string, error)
}

// The transport records actual request protos, never fabricated pushhook events.
func (h *b1Harness) installTransport(t *testing.T) {
	t.Helper()
	previous := http.DefaultTransport
	http.DefaultTransport = b1Transport(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		w := &b1Wire{path: req.URL.Path}
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			t.Error(err)
			return nil, err
		}
		defer zr.Close()
		body, err = io.ReadAll(zr)
		if err != nil {
			t.Error(err)
			return nil, err
		}
		code, reply := http.StatusOK, ""
		switch w.path {
		case "/v1/logs":
			err = proto.Unmarshal(body, &w.logs)
		case "/v1/metrics":
			err = proto.Unmarshal(body, &w.metric)
		default:
			err = fmt.Errorf("unexpected path %q", w.path)
		}
		if err != nil {
			t.Error(err)
			return nil, err
		}
		h.mu.Lock()
		h.wire = append(h.wire, w)
		h.mu.Unlock()
		if w.path == "/v1/logs" {
			code = http.StatusNoContent // transport success, not OTLP acceptance
			if h.respondLogs != nil {
				code, reply, err = h.respondLogs(req.Context(), w)
				if err != nil {
					return nil, err
				}
			}
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(reply)), Header: make(http.Header)}, nil
	})
	t.Cleanup(func() { http.DefaultTransport = previous })
}

// The stock harness reads the shipped declaration. The local clock is
// synctest's virtual clock; explicit RunOnce times pin model phase.
func newB1Harness(t *testing.T, batchMax int) *b1Harness {
	t.Helper()
	return newB1HarnessWith(t, runner.Options{SendDeadline: b1Allowance, SendShards: 1, SendBatchMax: batchMax})
}

func newB1HarnessWith(t *testing.T, opts runner.Options) *b1Harness {
	t.Helper()
	return newB1HarnessFrom(t, "../../blueprints/graph2otel-small-tenant.yaml", opts)
}

// Freeze the original fictional B1 selection, including identity and phase,
// for tests that need the entire pre-voice interval to be log-silent.
func newB1PreVoiceHarness(t *testing.T) *b1Harness {
	t.Helper()
	return newB1HarnessFrom(t, "testdata/b1-d6-pre-voice.yaml", runner.Options{SendDeadline: b1Allowance, SendShards: 1})
}

func newB1HarnessFrom(t *testing.T, path string, opts runner.Options) *b1Harness {
	t.Helper()
	h := &b1Harness{clock: time.Now(), ps: pushstatus.NewStore(), allowance: opts.SendDeadline}
	h.installTransport(t)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	b, err := blueprint.Load(raw, reg)
	if err != nil {
		t.Fatal(err)
	}
	h.reg, h.stock = reg, b
	h.logs = otlp.NewLogs("http://receiver.invalid", "", "", opts.DryRun)
	h.metrics = otlp.NewMetrics("http://receiver.invalid", "", "", opts.DryRun)
	h.logs.Observe, h.metrics.Observe = h.ps.Observer(), h.ps.Observer()
	h.r = runner.New(runner.Sinks{OTLPLogs: h.logs, OTLPMetrics: h.metrics}, reg, opts)
	h.r.SetQueueObserver(h.ps)
	if err := h.r.AddBlueprint(b); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := h.r.JoinQueues(ctx); err != nil {
			t.Error(err)
		}
	})
	h.http = control.NewHandler(control.NewStore(""), nil, "", h.r).SetStatus(control.StatusSources{
		Readiness: h.report,
	})
	return h
}

func (h *b1Harness) delivery(dryRun bool) (int, []string, []pushstatus.LaneStatus) {
	return h.r.ReadinessDelivery(h.ps, dryRun, h.allowance)
}

func (h *b1Harness) report() control.ReadinessReport {
	active, required, lanes := h.delivery(false)
	return control.EvaluateReadiness(control.ReadinessInput{
		ProcessRunning: true, HTTPServing: true, LiveDeliveryExpected: true,
		Blueprints: control.BlueprintReadiness{Active: active}, PersistedState: control.PersistedStateReadiness{Writable: true},
		Lanes: lanes, RequiredLanes: required,
	})
}

func (h *b1Harness) at(offset time.Duration) {
	if d := offset - time.Since(h.clock); d > 0 {
		time.Sleep(d)
	}
}

func (h *b1Harness) runAt(t *testing.T, offset time.Duration) {
	t.Helper()
	h.at(offset)
	if err := h.r.RunOnce(t.Context(), b1ModelStart.Add(offset)); err != nil {
		t.Fatal(err)
	}
}

func (h *b1Harness) probe(t *testing.T) (int, control.ReadinessProbe) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.http.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/control/readiness", nil))
	var out control.ReadinessProbe
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return rec.Code, out
}

func (h *b1Harness) want(t *testing.T, stage string, codes ...control.ReadinessReasonCode) {
	t.Helper()
	status, got := h.probe(t)
	ready, wantStatus := len(codes) == 0, http.StatusServiceUnavailable
	if ready {
		wantStatus = http.StatusOK
	}
	if status != wantStatus || got.Ready != ready || got.LiveReady != ready || !slices.Equal(got.ReasonCodes, codes) {
		t.Errorf("%s: HTTP=%d ready/live=%v/%v reasons=%v; want HTTP=%d reasons=%v", stage, status, got.Ready, got.LiveReady, got.ReasonCodes, wantStatus, codes)
	}
}

func (h *b1Harness) sink(t *testing.T, name string) pushstatus.SinkStat {
	t.Helper()
	for _, s := range h.ps.Snapshot() {
		if s.Sink == name {
			return s
		}
	}
	t.Fatalf("missing sink %q", name)
	return pushstatus.SinkStat{}
}

func (h *b1Harness) logQueue(t *testing.T) pushstatus.QueueStat {
	t.Helper()
	for _, q := range h.ps.SnapshotQueues(h.r.QueueDepths()) {
		if q.Sink == "otlplogs" {
			return q
		}
	}
	t.Fatal("missing native log queue")
	return pushstatus.QueueStat{}
}

func (h *b1Harness) logStats(want string) (count int, stamps []uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, w := range h.wire {
		for _, resource := range w.logs.ResourceLogs {
			for _, scope := range resource.ScopeLogs {
				for _, rec := range scope.LogRecords {
					if rec.EventName == want {
						count++
						stamps = append(stamps, rec.ObservedTimeUnixNano)
					}
				}
			}
		}
	}
	return count, stamps
}

func (w *b1Wire) includesLog(want string) bool {
	for _, resource := range w.logs.ResourceLogs {
		for _, scope := range resource.ScopeLogs {
			for _, rec := range scope.LogRecords {
				if rec.EventName == want {
					return true
				}
			}
		}
	}
	return false
}

func TestB1DeliveryReadinessQuiet(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newB1PreVoiceHarness(t)
		h.wantNativeManifest(t, time.Hour)
		h.want(t, "cold boundary", control.ReadinessDeliveryNotAttempted)
		h.runAt(t, 0)
		h.want(t, "first complete write")
		l, m := h.sink(t, "otlplogs"), h.sink(t, "otlpmetrics")
		if l.Pushes != 1 || l.LastStatus != 204 || l.LastAcknowledgement.Status != pushhook.AckUnknown || m.Pushes != 1 || m.LastAcknowledgement.Status != pushhook.AckAccepted {
			t.Fatalf("first write: logs=%+v metrics=%+v", l, m)
		}
		h.runAt(t, time.Minute)
		h.at(time.Minute + b1Allowance)
		h.want(t, "exact old age boundary")
		h.at(time.Minute + b1Allowance + time.Millisecond)
		if q := h.logQueue(t); q.Depth != 0 || q.DroppedItems != 0 || q.CurrentLoss || q.BlockedEnqueues != 0 {
			t.Fatalf("not a quiet queue: %+v", q)
		}
		l, m = h.sink(t, "otlplogs"), h.sink(t, "otlpmetrics")
		if l.Pushes != 1 || l.Failures != 0 || m.Pushes != 2 || m.Failures != 0 {
			t.Fatalf("not a quiet source with fresh metrics: log pushes/failures=%d/%d metric pushes/failures=%d/%d", l.Pushes, l.Failures, m.Pushes, m.Failures)
		}
		h.want(t, "healthy silence at T+65.001s")
		for minute := 2; minute < 60; minute++ {
			h.runAt(t, time.Duration(minute)*time.Minute)
			if got := h.sink(t, "otlplogs").Pushes; got != 1 {
				t.Fatalf("fixed healthy model phase yielded a log at minute %d (pushes=%d)", minute, got)
			}
		}
		h.at(time.Hour - time.Millisecond)
		h.want(t, "quiet just before real hourly poll")
		h.runAt(t, time.Hour)
		h.want(t, "real hourly write completed")
		l, m = h.sink(t, "otlplogs"), h.sink(t, "otlpmetrics")
		if l.Pushes != 2 || m.Pushes != 61 || l.Failures != 0 || m.Failures != 0 {
			t.Fatalf("changed cadence: log pushes/failures=%d/%d metric pushes/failures=%d/%d", l.Pushes, l.Failures, m.Pushes, m.Failures)
		}
		if n, _ := h.logStats("graph2otel.startup"); n != 1 {
			t.Fatalf("startup count=%d", n)
		}
		n, stamps := h.logStats(b1Witness)
		want := []uint64{uint64(b1ModelStart.UnixNano()), uint64(b1ModelStart.UnixNano()), uint64(b1ModelStart.Add(time.Hour).UnixNano()), uint64(b1ModelStart.Add(time.Hour).UnixNano())}
		if n != len(want) || !slices.Equal(stamps, want) {
			t.Fatalf("pre-voice B1 policy snapshot count/times=%d/%v want=%v", n, stamps, want)
		}
		var logDigests []string
		metricDigest := sha256.New()
		for _, w := range h.wire {
			if w.path == "/v1/logs" {
				logDigests = append(logDigests, fmt.Sprintf("%x", b1PayloadDigest(t, &w.logs)))
			} else {
				digest := b1PayloadDigest(t, &w.metric)
				_, _ = metricDigest.Write(digest[:])
			}
		}
		wantLogs := []string{"e1ece71af38d68b0912ea9a15189e4284a5cc502f11b7f2db310f9eff2fe4b9d", "ade27bf87b8306a4da16dee87166f8ebdee7558fbe838150a23bde74c203be58"}
		// The six-team census includes app and channel rows. The first tick
		// makes 19 census reads, three usage reports, three collaboration
		// reports and two health reads. The hourly total reaches 51.
		wantMetrics := "f511cfb30362d80645b43369d854751738ab1b742073aa3363bf82dafcd2aeca"
		// Go 1.27.5 is the modelled exporter identity pinned at graph2otel a9f64b76.
		if runtime.Version() == "go1.27.3" {
			wantLogs[0] = "dda70344f49f8e4ff08fed23b60849aff7aa8021d7be354f2031177dcda563b0"
			wantMetrics = "218d025ca8bb7d0bc1c1269975c7bbd6710102710811e84f53d4007f4c73d07e"
		}
		if got := fmt.Sprintf("%x", metricDigest.Sum(nil)); !slices.Equal(logDigests, wantLogs) || got != wantMetrics {
			t.Fatalf("pre-voice B1 payloads changed: decoded log digests=%v metric digest sequence=%s", logDigests, got)
		}
		t.Logf("pre-voice B1: logs=2 metrics=61 startup=1 policy stamps=%v decoded log SHA-256=%v decoded metric digest sequence SHA-256=%x", stamps, logDigests, metricDigest.Sum(nil))
	})
}

// OTLP attributes are unordered; the original encoder traverses Go maps. Keep
// all values and every record/point/request position; sort only KeyValue lists.
func b1PayloadDigest(t *testing.T, p proto.Message) [32]byte {
	t.Helper()
	var normalise func(protoreflect.Message)
	normalise = func(m protoreflect.Message) {
		m.Range(func(field protoreflect.FieldDescriptor, v protoreflect.Value) bool {
			if field.Message() == nil {
				return true
			}
			if !field.IsList() {
				normalise(v.Message())
				return true
			}
			l := v.List()
			if field.Message().FullName() == "opentelemetry.proto.common.v1.KeyValue" {
				values := make([]protoreflect.Value, l.Len())
				for i := range values {
					values[i] = l.Get(i)
				}
				key := field.Message().Fields().ByName("key")
				slices.SortStableFunc(values, func(a, b protoreflect.Value) int {
					return strings.Compare(a.Message().Get(key).String(), b.Message().Get(key).String())
				})
				for i, value := range values {
					l.Set(i, value)
				}
			}
			for i := 0; i < l.Len(); i++ {
				normalise(l.Get(i).Message())
			}
			return true
		})
	}
	normalise(p.ProtoReflect())
	b, err := (proto.MarshalOptions{Deterministic: true}).Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return sha256.Sum256(b)
}

func TestB1DeliveryReadinessVoiceStock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const voice = "teams.pstn_call"
		h := newB1Harness(t, 0)
		h.wantNativeManifest(t, time.Hour)
		h.runAt(t, 0)
		h.want(t, "stock startup and initial policy delivered")
		for minute := 1; minute < 55; minute++ {
			h.runAt(t, time.Duration(minute)*time.Minute)
			h.want(t, "stock before the hourly policy is due")
		}
		voiceOnly := func(model time.Duration, policyRecords int) {
			t.Helper()
			before, _ := h.logStats(voice)
			prior := h.sink(t, "otlplogs")
			h.runAt(t, model)
			logs := h.sink(t, "otlplogs")
			if after, _ := h.logStats(voice); after <= before || logs.Pushes <= prior.Pushes || logs.Failures != prior.Failures {
				t.Fatalf("model %v: no successful stock PSTN log write", model)
			}
			if n, _ := h.logStats(b1Witness); n != policyRecords {
				t.Fatalf("model %v: voice-only cycle changed policy record count to %d, want %d", model, n, policyRecords)
			}
		}

		// Delay only the local execution of a pre-due model tick. The real
		// voice request and metric refresh arrive on the due boundary, but
		// the model has not produced the hourly Global policy yet.
		h.at(time.Hour)
		voiceOnly(55*time.Minute, 2)
		h.at(time.Hour + b1Allowance)
		h.want(t, "stock at its exact policy allowance")
		h.at(time.Hour + b1Allowance + time.Millisecond)
		h.want(t, "actual stock voice success did not satisfy overdue policy", control.ReadinessDeliveryStale)

		h.respondLogs = func(_ context.Context, w *b1Wire) (int, string, error) {
			if w.includesLog(b1Witness) {
				return http.StatusBadRequest, "", nil
			}
			return http.StatusOK, "", nil
		}
		if err := h.r.RunOnce(t.Context(), b1ModelStart.Add(time.Hour)); err == nil || h.sink(t, "otlplogs").LastErrorCode != operationalerr.CodeRejected {
			t.Fatalf("stock policy write was not rejected: %v", err)
		}
		h.want(t, "stock policy rejection is visible", control.ReadinessDeliveryError)
		h.respondLogs = nil
		voiceOnly(65*time.Minute, 4)
		h.want(t, "newer stock voice success cannot hide policy rejection", control.ReadinessDeliveryError)

		h.runAt(t, 2*time.Hour)
		h.want(t, "next genuine stock policy completion restores readiness")
		if n, stamps := h.logStats(b1Witness); n != 6 || stamps[4] != uint64(b1ModelStart.Add(2*time.Hour).UnixNano()) {
			t.Fatalf("stock recurring policy count/times=%d/%v", n, stamps)
		}
	})
}

func TestB1DeliveryReadinessFirstRequiredWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// Each resource takes a separate real queue send. A startup/notice prefix
		// can succeed before the hourly policy resource of the first due write.
		h := newB1Harness(t, 1)
		started, release := make(chan struct{}), make(chan struct{})
		defer func() {
			if release != nil {
				close(release)
			}
		}()
		h.respondLogs = func(ctx context.Context, w *b1Wire) (int, string, error) {
			if w.includesLog(b1Witness) {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					return 0, "", ctx.Err()
				}
			}
			return http.StatusOK, "", nil
		}
		h.want(t, "no bytes offered yet", control.ReadinessDeliveryNotAttempted)
		done := make(chan error, 1)
		go func() { done <- h.r.RunOnce(t.Context(), b1ModelStart) }()
		synctest.Wait()
		select {
		case <-started:
		default:
			t.Fatal("missing tail containing the policy witness")
		}
		if n, _ := h.logStats("graph2otel.startup"); n != 1 {
			t.Fatalf("startup prefix count=%d", n)
		}
		if l := h.sink(t, "otlplogs"); l.Pushes < 1 || l.Failures != 0 || l.LastAcknowledgement.Status != pushhook.AckAccepted {
			t.Fatalf("prefix did not really succeed: %+v", l)
		}
		if m := h.sink(t, "otlpmetrics"); m.Pushes != 1 || m.Failures != 0 {
			t.Fatalf("metric was not already successful: %+v", m)
		}
		h.want(t, "accepted prefix is not the first complete required write", control.ReadinessDeliveryNotAttempted)
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		release = nil
		h.want(t, "all first-write parts completed")
	})
}

func TestB1DeliveryReadinessLiveScheduler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		// The expanded stock tenant can split the initial logs across pushes.
		// Use the same single-push, quiet interval as the RunOnce proof.
		h := newB1PreVoiceHarness(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- h.r.Run(ctx) }()
		defer func() {
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Errorf("live runner shutdown: %v", err)
			}
		}()
		h.want(t, "live scheduler has not delivered", control.ReadinessDeliveryNotAttempted)
		h.at(time.Minute + 3*time.Second)
		synctest.Wait()
		h.want(t, "first live scheduler cycle delivered")
		n, stamps := h.logStats(b1Witness)
		if n != 2 {
			t.Fatalf("first scheduler policy witness count=%d", n)
		}
		firstTick := time.Unix(0, int64(stamps[0]))
		firstPush := time.UnixMilli(h.sink(t, "otlplogs").LastSuccessMs)
		h.at(firstPush.Sub(h.clock) + time.Minute + b1Allowance + time.Millisecond)
		synctest.Wait()
		if l, m := h.sink(t, "otlplogs"), h.sink(t, "otlpmetrics"); l.Pushes != 1 || m.Pushes != 2 || l.Failures != 0 || m.Failures != 0 {
			t.Fatalf("live quiet controls: logs=%d/%d metrics=%d/%d", l.Pushes, l.Failures, m.Pushes, m.Failures)
		}
		h.want(t, "healthy live scheduler silence beyond old bound")
		h.at(firstTick.Sub(h.clock) + time.Hour + 3*time.Second)
		synctest.Wait()
		h.want(t, "next actual scheduler opportunity delivered")
		n, stamps = h.logStats(b1Witness)
		if n != 4 || stamps[2] != uint64(firstTick.Add(time.Hour).UnixNano()) || stamps[3] != stamps[2] {
			t.Fatalf("hourly live scheduler cadence: n=%d stamps=%v", n, stamps)
		}
		t.Logf("live runner: first policy tick T+%s, first push T+%s, recurring policy observed one hour after first tick", firstTick.Sub(h.clock), firstPush.Sub(h.clock))
	})
}

// This exercises the real HA view, gate, readiness handler and RunProducers.
// Election, credential preflight, listener, and the full takeover coordinator
// are not exercised. The lifecycle facts normally installed after preflight
// are installed explicitly; there is no external service or credential setup.
func TestB1DeliveryReadinessHALeaderView(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := &b1Harness{clock: time.Now()}
		h.installTransport(t)
		root := t.TempDir()
		cfg := &config.Config{
			HAMode: "lease", StateBackend: "file", SnapshotPath: filepath.Join(root, "state.json"),
			BlueprintsDir: "../../blueprints", BlueprintDataDir: filepath.Join(root, "blueprint-data"),
			BlueprintNames: []string{"graph2otel-small-tenant"}, ControlBasePath: "/control",
			MasterTick: 5 * time.Second, MaxDPMPerSeries: 6,
			OTLPEndpoint: "http://receiver.invalid", HAHTTPTimeout: 15 * time.Second,
			SendShards: 1, SendDeadline: b1Allowance, SendDrainDeadline: time.Second,
		}
		gate := ha.NewGate()
		l := &haLifecycle{gate: gate}
		bound := ha.Bounded{Gate: gate, Timeout: 20 * time.Second, Margin: time.Second, Crash: func() { panic("test delivery did not join") }}
		standby, err := newHAView(t.Context(), cfg, gate, bound, false)
		if err != nil {
			t.Fatal(err)
		}
		h.http = standby.handler
		h.want(t, "HA bootstrap facts absent", control.ReadinessHABootstrapIncomplete)
		standby.readinessFacts = l.readinessFacts
		status, p := h.probe(t)
		if status != http.StatusOK || !p.Ready || p.LiveReady || p.PersistedState.Writable {
			t.Fatalf("standby changed: HTTP=%d probe=%+v", status, p)
		}
		if _, err := os.Stat(cfg.SnapshotPath); !os.IsNotExist(err) {
			t.Fatalf("standby touched persisted state: %v", err)
		}
		var leader *haView
		err = gate.Activate(t.Context(), func(ctx context.Context) error {
			var err error
			leader, err = newHAView(ctx, cfg, gate, bound, false)
			if err != nil {
				return err
			}
			return leader.store.ProbeWriteContext(ctx)
		})
		if err != nil {
			t.Fatal(err)
		}
		defer gate.Revoke()
		l.acquired = true
		leader.readinessFacts = l.readinessFacts
		h.http = leader.handler
		h.want(t, "HA leader still needs its own push", control.ReadinessDeliveryNotAttempted)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- leader.runner.RunProducers(ctx, t.Context()) }()
		defer func() {
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Errorf("HA producer shutdown: %v", err)
			}
			drain, cancelDrain := context.WithTimeout(context.Background(), time.Second)
			defer cancelDrain()
			if err := leader.runner.JoinQueues(drain); err != nil {
				t.Errorf("HA queue join: %v", err)
			}
		}()
		h.at(time.Minute + 3*time.Second)
		synctest.Wait()
		h.want(t, "HA leader first delivery completed")
		n, stamps := h.logStats(b1Witness)
		if n != 2 {
			t.Fatalf("HA first policy records=%d", n)
		}
		firstTick := time.Unix(0, int64(stamps[0]))
		h.at(firstTick.Sub(h.clock) + time.Minute + b1Allowance + 3*time.Second)
		synctest.Wait()
		h.want(t, "healthy HA leader silence beyond old bound")
		h.at(firstTick.Sub(h.clock) + time.Hour + 3*time.Second)
		synctest.Wait()
		h.want(t, "HA leader next scheduled write completed")
		if n, stamps := h.logStats(b1Witness); n != 4 || stamps[2] != uint64(firstTick.Add(time.Hour).UnixNano()) {
			t.Fatalf("HA recurring policy cadence: n=%d stamps=%v", n, stamps)
		}
	})
}

// otherLog uses the same actual sink/HTTP success fold, but is not a write by
// the expected B1 producer. It must not discharge any of B1's obligations.
func (h *b1Harness) otherLog(t *testing.T) {
	t.Helper()
	if err := h.logs.Write(t.Context(), []otlp.LogResource{{
		Attrs:   map[string]any{"service.name": "example-optional"},
		Records: []otlp.LogRecord{{EventName: b1Other, Body: "optional event", Time: b1ModelStart.Add(time.Since(h.clock))}},
	}}); err != nil {
		t.Fatal(err)
	}
}

func (h *b1Harness) prepareDue(t *testing.T) {
	t.Helper()
	h.runAt(t, 0)
	for minute := 1; minute < 59; minute++ {
		h.runAt(t, time.Duration(minute)*time.Minute)
	}
	// Model time remains an exact minute grid. Offset ONLY the local completion
	// clock here so the normal metrics lane is still fresh after the due deadline
	// when the missing-producer arm skips the whole hourly tick.
	h.at(59*time.Minute + time.Second)
	if err := h.r.RunOnce(t.Context(), b1ModelStart.Add(59*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if l := h.sink(t, "otlplogs"); l.Pushes != 1 || l.Failures != 0 {
		t.Fatalf("invalid quiet phase before the hourly slot: log pushes/failures=%d/%d", l.Pushes, l.Failures)
	}
	h.at(time.Hour)
}

func TestB1DeliveryReadinessDueMissing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newB1PreVoiceHarness(t)
		// Fault inject at the real tick entry seam; the construct stays selected
		// and its Tick is not called on the due cycle. Returning nil simulates a
		// missing producer rather than an explicit tick or transport error.
		var skip bool
		h.r.SetTickObserver(func(ctx context.Context, _, kind, _ string, fn func(context.Context) error) error {
			if skip && kind == "graph2otel" {
				return nil
			}
			return fn(ctx)
		})
		h.prepareDue(t)
		skip = true
		h.runAt(t, time.Hour)
		skip = false
		h.otherLog(t)
		h.at(time.Hour + b1Allowance)
		h.want(t, "missing source inside its unchanged allowance")
		h.at(time.Hour + b1Allowance + time.Millisecond)
		if q := h.logQueue(t); q.Depth != 0 || q.CurrentLoss || q.DroppedItems != 0 {
			t.Fatalf("not a missing source: %+v", q)
		}
		if n, _ := h.logStats(b1Witness); n != 2 {
			t.Fatalf("expected no hourly witness; observed %d policy records", n)
		}
		h.want(t, "due source never ran, despite recent unrelated success", control.ReadinessDeliveryStale)
		h.runAt(t, time.Hour+time.Minute)
		h.want(t, "next eligible genuine source delivery")
	})
}

func TestB1DeliveryReadinessDuePending(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newB1PreVoiceHarness(t)
		h.prepareDue(t)
		started, release := make(chan struct{}), make(chan struct{})
		defer func() {
			if release != nil {
				close(release)
			}
		}()
		h.respondLogs = func(ctx context.Context, w *b1Wire) (int, string, error) {
			if w.includesLog(b1Witness) {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					return 0, "", ctx.Err()
				}
			}
			return http.StatusOK, "", nil
		}
		done := make(chan error, 1)
		go func() { done <- h.r.RunOnce(t.Context(), b1ModelStart.Add(time.Hour)) }()
		synctest.Wait()
		select {
		case <-started:
		default:
			t.Fatal("hourly policy snapshot did not reach the fake transport")
		}
		h.otherLog(t)
		h.at(time.Hour + b1Allowance)
		h.want(t, "in flight at exact allowance")
		h.at(time.Hour + b1Allowance + time.Millisecond)
		if q := h.logQueue(t); q.Depth == 0 || q.DroppedItems != 0 || q.CurrentLoss {
			t.Fatalf("not the pending-without-loss case: %+v", q)
		}
		if l := h.sink(t, "otlplogs"); l.Pushes != 2 || l.Failures != 0 {
			t.Fatalf("unexpected completed log outcome before release: pushes=%d failures=%d", l.Pushes, l.Failures)
		}
		h.want(t, "overdue in flight, despite recent unrelated success", control.ReadinessDeliveryStale)
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		release = nil
		h.want(t, "same due write genuinely completed")
	})
}

func TestB1UnchangedReadinessGuards(t *testing.T) {
	t.Run("stock metric freshness", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			h := newB1Harness(t, 0)
			h.runAt(t, 0)
			h.at(time.Minute + b1Allowance)
			h.want(t, "stock scheduled metric at exact bound")
			h.at(time.Minute + b1Allowance + time.Millisecond)
			h.want(t, "stock scheduled metric stale without more ticks", control.ReadinessDeliveryStale)
			got := h.report()
			for _, l := range got.Lanes {
				if l.Name == "otlpmetrics" && l.State == pushstatus.LaneStaleSuccess {
					return
				}
			}
			t.Fatal("the ordinary scheduled metric lane did not itself go stale")
		})
	})
	t.Run("request-driven", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			r := workloadReadinessRunner(t)
			ps := pushstatus.NewStore()
			push(ps, "otlp", "")
			time.Sleep(time.Hour)
			push(ps, "promrw", "")
			got := readinessLaneReport(r, ps, b1Allowance)
			if got.Ready || !slices.Equal(got.ReasonCodes, []control.ReadinessReasonCode{control.ReadinessDeliveryNotAttempted}) {
				t.Fatalf("other lane's first push missing: %+v", got)
			}
			push(ps, "loki", "")
			if got = readinessLaneReport(r, ps, b1Allowance); !got.LiveReady {
				t.Fatalf("healthy request-driven silence: %+v", got)
			}
			push(ps, "otlp", operationalerr.CodeTransport)
			if got = readinessLaneReport(r, ps, b1Allowance); got.Ready || !slices.Equal(got.ReasonCodes, []control.ReadinessReasonCode{control.ReadinessDeliveryError}) {
				t.Fatalf("request-driven error: %+v", got)
			}
		})
	})
}

func TestB1DeliveryReadinessDueError(t *testing.T) {
	for _, arm := range []struct {
		name, reply string
		status      int
		ack         pushhook.AckStatus
		code        operationalerr.Code
	}{
		{"partial", `{"partialSuccess":{"rejectedLogRecords":"1"}}`, http.StatusOK, pushhook.AckPartial, operationalerr.CodeRejected},
		{"http", "", http.StatusBadRequest, pushhook.AckUnknown, operationalerr.CodeRejected},
	} {
		t.Run(arm.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h := newB1PreVoiceHarness(t)
				h.prepareDue(t)
				h.respondLogs = func(_ context.Context, w *b1Wire) (int, string, error) {
					if w.includesLog(b1Witness) {
						return arm.status, arm.reply, nil
					}
					return http.StatusOK, "", nil
				}
				err := h.r.RunOnce(t.Context(), b1ModelStart.Add(time.Hour))
				if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("expected genuine flush rejection, got %v", err)
				}
				l := h.sink(t, "otlplogs")
				if q := h.logQueue(t); !q.CurrentLoss || q.DroppedItems == 0 || q.Depth != 0 || l.Pushes != 2 || l.Failures != 1 || l.LastAcknowledgement.Status != arm.ack || l.LastErrorCode != arm.code {
					t.Fatalf("wrong failure evidence: pushes=%d failures=%d ack=%s error=%s queue=%+v", l.Pushes, l.Failures, l.LastAcknowledgement.Status, l.LastErrorCode, q)
				}
				h.want(t, "due write failed rather than quieted", control.ReadinessDeliveryError)
				h.otherLog(t)
				h.want(t, "unrelated success cannot forgive due error or same-shard queue loss", control.ReadinessDeliveryError)
				h.respondLogs = nil
				h.runAt(t, 2*time.Hour)
				h.want(t, "later genuine snapshot completed for same source")
			})
		})
	}
}

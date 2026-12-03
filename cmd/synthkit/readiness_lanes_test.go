// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/config"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/ha"
	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/pushhook"
	"github.com/rknightion/synthkit/internal/pushstatus"
	"github.com/rknightion/synthkit/internal/runner"
)

func push(ps *pushstatus.Store, sink string, code operationalerr.Code) {
	ev := pushhook.Event{Sink: sink, Status: 200, Items: 1}
	if code != "" {
		ev = pushhook.Event{Sink: sink, ErrorCode: code}
	}
	ps.Observer()(context.Background(), ev)
}

// The fixture's web service has a one-minute metric cadence. The default
// readiness allowance is five seconds; do not read the bound from the manifest.
const readinessFixtureAllowance = 5 * time.Second
const readinessFixtureBound = time.Minute + readinessFixtureAllowance

func workloadReadinessRunner(t *testing.T) *runner.Runner {
	t.Helper()
	// Retain the workload binding but suppress cluster-derived Loki delivery,
	// so the configured Loki and trace lanes are both request-driven.
	raw := strings.Replace(manifestTestYAML, "    cluster:\n", "    cluster:\n      emit: false\n", 1)
	reg := runner.Catalog()
	b, err := blueprint.Load([]byte(raw), reg)
	if err != nil {
		t.Fatal(err)
	}
	r := runner.New(runner.Sinks{Metrics: &coretest.MetricCapture{}, Logs: &coretest.LogCapture{}, Traces: &coretest.TraceCapture{}}, reg, runner.Options{})
	if err := r.AddBlueprint(b); err != nil {
		t.Fatal(err)
	}
	return r
}

func readinessLaneReport(r *runner.Runner, ps *pushstatus.Store, allowance time.Duration) control.ReadinessReport {
	active, required, lanes := r.ReadinessDelivery(ps, false, allowance)
	return control.EvaluateReadiness(control.ReadinessInput{
		ProcessRunning: true, HTTPServing: true, LiveDeliveryExpected: true,
		Blueprints:     control.BlueprintReadiness{Loaded: 1, Active: active},
		PersistedState: control.PersistedStateReadiness{Writable: true},
		RequiredLanes:  required, Lanes: lanes,
	})
}

func wantReadinessLane(t *testing.T, report control.ReadinessReport, name string, state pushstatus.LaneState, requestDriven bool) pushstatus.LaneStatus {
	t.Helper()
	for _, lane := range report.Lanes {
		if lane.Name == name {
			if !lane.Configured || lane.State != state || lane.RequestDriven != requestDriven {
				t.Fatalf("lane %s = %+v, want configured %s (request-driven=%v)", name, lane, state, requestDriven)
			}
			return lane
		}
	}
	t.Fatalf("missing lane %q: %+v", name, report.Lanes)
	return pushstatus.LaneStatus{}
}

// A request-driven lane may stay quiet past a full freshness window without
// holding readiness red, provided the scheduled lane is still healthy.
func TestReadinessQuietRequestDrivenLaneWithHealthyScheduledLaneIsReady(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := workloadReadinessRunner(t)
		ps := pushstatus.NewStore()
		push(ps, "otlp", "")
		push(ps, "loki", "")
		time.Sleep(readinessFixtureBound + time.Millisecond)
		push(ps, "promrw", "")
		got := readinessLaneReport(r, ps, readinessFixtureAllowance)
		if !got.Ready || !got.LiveReady || len(got.ReasonCodes) != 0 {
			t.Fatalf("quiet request-driven lanes with healthy metrics: want ready, got %v", got.Reasons)
		}
		wantReadinessLane(t, got, "otlp", pushstatus.LaneSuccess, true)
		wantReadinessLane(t, got, "loki", pushstatus.LaneSuccess, true)
		wantReadinessLane(t, got, "promrw", pushstatus.LaneSuccess, false)
	})
}

// A real scheduled lane must stay fresh through its cadence plus the allowance,
// then become stale. Observing the transition catches a wrong bound passed to the store.
func TestReadinessScheduledLaneStalenessStillFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := manifestRunner(t)
		ps := pushstatus.NewStore()
		push(ps, "promrw", "")
		time.Sleep(readinessFixtureBound)
		push(ps, "otlp", "")
		push(ps, "loki", "")
		got := readinessLaneReport(r, ps, readinessFixtureAllowance)
		if !got.Ready || !got.LiveReady || len(got.ReasonCodes) != 0 {
			t.Fatalf("scheduled metric at the cadence bound: want ready, got %v", got.Reasons)
		}
		wantReadinessLane(t, got, "otlp", pushstatus.LaneSuccess, true)
		wantReadinessLane(t, got, "promrw", pushstatus.LaneSuccess, false)

		time.Sleep(time.Millisecond)
		got = readinessLaneReport(r, ps, readinessFixtureAllowance)
		if got.Ready || got.LiveReady || !slices.Equal(got.ReasonCodes, []control.ReadinessReasonCode{control.ReadinessDeliveryStale}) {
			t.Fatalf("scheduled metric past the cadence bound: want delivery_stale, got %+v", got)
		}
		wantReadinessLane(t, got, "promrw", pushstatus.LaneStaleSuccess, false)
	})
}

func TestReadinessConfiguredLegacyAllowance(t *testing.T) {
	for _, tc := range []struct {
		name, setting string
		bound         time.Duration
	}{
		{"explicit_zero", "0s", time.Minute},
		{"default", "", readinessFixtureBound},
		{"explicit_nonzero", "7s", time.Minute + 7*time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HA_MODE", "off")
			t.Setenv("SEND_BATCH_DEADLINE", tc.setting)
			cfg, err := config.Load("/dev/null")
			if err != nil {
				t.Fatal(err)
			}
			reg := runner.Catalog()
			raw, err := os.ReadFile("../../blueprints/aws-cloud-services.yaml")
			if err != nil {
				t.Fatal(err)
			}
			bp, err := blueprint.Load(raw, reg)
			if err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				r := runner.New(runner.Sinks{Metrics: &coretest.MetricCapture{}}, reg, runner.Options{SendDeadline: cfg.SendDeadline})
				if err := r.AddBlueprint(bp); err != nil {
					t.Fatal(err)
				}
				ps := pushstatus.NewStore()
				push(ps, "promrw", "")
				time.Sleep(tc.bound)
				got := readinessLaneReport(r, ps, cfg.SendDeadline)
				if !got.Ready || !got.LiveReady || len(got.ReasonCodes) != 0 {
					t.Fatalf("exactly at %s: want ready, got %v", tc.bound, got.Reasons)
				}
				wantReadinessLane(t, got, "promrw", pushstatus.LaneSuccess, false)
				time.Sleep(time.Millisecond)
				got = readinessLaneReport(r, ps, cfg.SendDeadline)
				if got.Ready || got.LiveReady || !slices.Equal(got.ReasonCodes, []control.ReadinessReasonCode{control.ReadinessDeliveryStale}) {
					t.Fatalf("1ms past %s: want delivery_stale, got ready=%v reasons=%v", tc.bound, got.Ready, got.ReasonCodes)
				}
				wantReadinessLane(t, got, "promrw", pushstatus.LaneStaleSuccess, false)
			})
		})
	}
}

func TestReadinessRequestDrivenCurrentErrorAndFirstAttemptStillFail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := workloadReadinessRunner(t)
		ps := pushstatus.NewStore()
		push(ps, "otlp", "")
		push(ps, "otlp", operationalerr.CodeTransport)
		time.Sleep(readinessFixtureBound + time.Millisecond)
		push(ps, "promrw", "")
		got := readinessLaneReport(r, ps, readinessFixtureAllowance)
		if got.Ready || got.LiveReady || len(got.ReasonCodes) != 2 ||
			!slices.Contains(got.ReasonCodes, control.ReadinessDeliveryError) ||
			!slices.Contains(got.ReasonCodes, control.ReadinessDeliveryNotAttempted) {
			t.Fatalf("request-driven error and missing first push: want only those two reasons, got %+v", got)
		}
		trace := wantReadinessLane(t, got, "otlp", pushstatus.LaneError, true)
		if trace.Stale || !trace.CurrentError || trace.LastErrorCode != operationalerr.CodeTransport {
			t.Fatalf("quiet failing trace lane = %+v, want current transport error without staleness", trace)
		}
		wantReadinessLane(t, got, "loki", pushstatus.LaneNotAttempted, true)
	})
}

// The HA composition root configures its own pushstatus store; its leader status must carry the
// request-driven class from the runner manifest, not only the ordinary root.
func TestHAReadinessConfiguresRequestDrivenLanes(t *testing.T) {
	gate := ha.NewGate()
	v, _ := readinessHAViewWith(t, gate, func(cfg *config.Config) {
		dir := filepath.Join(t.TempDir(), "bp")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.yaml"), []byte(manifestTestYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		cfg.BlueprintsDir, cfg.BlueprintNames = dir, []string{"manifest"}
	})
	l := &haLifecycle{gate: gate}
	v.readinessFacts = l.readinessFacts
	if err := gate.Activate(context.Background(), func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	v.handler.ServeHTTP(response, httptest.NewRequest("GET", "/control/status", nil))
	if response.Code != http.StatusOK {
		t.Fatalf("status HTTP %d: %s", response.Code, response.Body.String())
	}
	var status control.StatusReport
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.Readiness == nil {
		t.Fatal("HA status carries no readiness report")
	}
	lanes := map[string]pushstatus.LaneStatus{}
	for _, lane := range status.Readiness.Lanes {
		lanes[lane.Name] = lane
	}
	if got, ok := lanes["otlp"]; !ok || !got.Configured || !got.RequestDriven {
		t.Fatalf("HA otlp lane = %+v (present %v), want configured request-driven", got, ok)
	}
	if got, ok := lanes["promrw"]; !ok || !got.Configured || got.RequestDriven {
		t.Fatalf("HA promrw lane = %+v (present %v), want configured scheduled", got, ok)
	}
}

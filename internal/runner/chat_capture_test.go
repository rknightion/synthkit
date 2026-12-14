// SPDX-License-Identifier: AGPL-3.0-only

package runner_test

import (
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/runner"
)

func TestRecordedChatControlAcrossLiveApplyAndRestart(t *testing.T) {
	// Use the same handler, control store and loader as a live upload. The
	// effective schema must agree with what the next trace batch contains.
	file := filepath.Join(t.TempDir(), "state.json")
	var traces *coretest.TraceCapture
	boot := func() *liveHarness {
		traces = &coretest.TraceCapture{}
		r := runner.New(runner.Sinks{
			Traces: traces, Metrics: &coretest.MetricCapture{}, Logs: &coretest.LogCapture{},
		}, runner.Catalog(), runner.Options{})
		store := control.NewStore(file)
		r.ApplyControl(store.Snapshot())
		handler := control.NewHandler(store, r.ApplyControl, liveToken, r).SetBlueprintAdmin(liveAdmin{})
		return &liveHarness{t: t, r: r, store: store, handler: handler}
	}
	h := boot()
	post := func(hide bool) {
		t.Helper()
		if code, body := h.do(http.MethodPost, "/control/chat-capture", map[string]bool{"metadata_only": hide}, true); code != 200 {
			t.Fatalf("POST capture: %d %s", code, body)
		}
	}
	emit := func(at time.Time, mode string) {
		t.Helper()
		sc := h.r.ControlSchema()
		if len(sc.RecordedChats) != 1 || sc.RecordedChats[0] != (control.RecordedChatInfo{Blueprint: "synthetic/route", Workload: "reader", CaptureMode: mode}) {
			t.Fatalf("unexpected capture modes: %+v", sc.RecordedChats)
		}
		before := len(traces.Resources)
		if err := h.r.RunOnce(t.Context(), at); err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, res := range traces.Resources[before:] {
			for _, sp := range res.Spans {
				if sp.Attrs["agento11y.record"] != "true" {
					continue
				}
				seen++
				for _, key := range []string{"gen_ai.input.messages", "gen_ai.output.messages"} {
					if _, ok := sp.Attrs[key]; ok != (mode == "full") {
						t.Fatalf("capture mode %q and presence of %s disagree", mode, key)
					}
				}
			}
		}
		if seen == 0 {
			t.Fatal("no recorded calls in emitted trace batch")
		}
	}
	post(true)
	doc := strings.Replace(liveYAML("route", "route-cluster", "reader"), "type: web_service", "type: app", 1) + `
    traffic: {off_peak_rps: 10, peak_rps: 10}
    recorded_chats:
      capture_mode: full
      turns:
        - {question: "Is blue open?", replies: {planner: "Blue is clear."}}
    services:
      - {name: planner, type: web, entry: true, recorded_chat: {provider: acme, model: small}}
`
	if code, body := h.apply(liveBody{Namespace: "synthetic", Name: "route", YAML: doc}); code != http.StatusOK {
		t.Fatalf("live apply: %d %s", code, body)
	}
	emit(tickBase, "metadata_only")
	h = boot()
	emit(tickBase.Add(time.Minute), "metadata_only")
	post(false)
	emit(tickBase.Add(2*time.Minute), "full")
	post(true)
	emit(tickBase.Add(3*time.Minute), "metadata_only")
}

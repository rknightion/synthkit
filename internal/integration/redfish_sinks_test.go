// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func TestRedfishSingleSinkDelivery(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/redfish-hgx.yaml")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
	runFault := func(t *testing.T, sinks runner.Sinks) (host, site string) {
		t.Helper()
		reg := runner.Catalog()
		res, err := blueprint.Load(data, reg)
		if err != nil {
			t.Fatal(err)
		}
		node := res.GPU.Nodes[0]
		r := runner.New(sinks, reg, runner.Options{})
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			r.DrainQueues(ctx)
		})
		if err := r.AddBlueprint(res); err != nil {
			t.Fatal(err)
		}
		state := control.DefaultState()
		// The shared fixture also declares collectors outside this sink contract.
		for _, decl := range res.Constructs {
			if decl.Kind != "redfish" {
				state.DisabledKinds = append(state.DisabledKinds, decl.Kind)
			}
		}
		state.SetFailure("redfish_psu_failure", control.FailureSetting{Enabled: true, Intensity: 1, Scope: node.Key})
		r.ApplyControl(state)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := r.RunOnce(ctx, at); err != nil {
			t.Fatalf("run Redfish PSU fault: %v", err)
		}
		return node.BMC.Name, node.Site
	}

	t.Run("metrics-only", func(t *testing.T) {
		metrics := &coretest.MetricCapture{}
		host, _ := runFault(t, runner.Sinks{Metrics: metrics})
		var matched int
		for _, sample := range metrics.Find("redfish_health") {
			if sample.Labels["host"] != host || sample.Labels["device_type"] != "powersupply" || !sample.T.Equal(at) {
				continue
			}
			if sample.Kind != promrw.KindGauge || sample.Value != 1 {
				t.Fatalf("PSU health = %v with kind %v, want critical gauge (1)", sample.Value, sample.Kind)
			}
			matched++
		}
		if matched != 1 {
			t.Fatalf("got %d Redfish PSU health samples, want 1", matched)
		}
	})

	t.Run("logs-only", func(t *testing.T) {
		logs := &coretest.LogCapture{}
		host, site := runFault(t, runner.Sinks{Logs: logs})
		var events []string
		for _, stream := range logs.Streams {
			if stream.Labels["source_type"] != "idrac" || stream.Labels["device"] != host || stream.Labels["site"] != site {
				continue
			}
			for _, line := range stream.Lines {
				if line.T.Equal(at) {
					events = append(events, line.Body)
				}
			}
		}
		const psuEvent = "Severity: Critical, Category: System Health, MessageID: PSU0003, Message: "
		if len(events) != 1 || !strings.HasPrefix(events[0], psuEvent) {
			t.Fatalf("got iDRAC events %q, want one critical PSU0003 event", events)
		}
	})
}

// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/runner"
)

func TestBCMForwardAlerts(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/forward-alerts.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	res, err := blueprint.Load(data, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	logs, metrics := &coretest.LogCapture{}, &coretest.MetricCapture{}
	r := runner.New(runner.Sinks{Logs: logs, Metrics: metrics}, reg, runner.Options{SendShards: 1})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	}()

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	step := func(faults map[string]control.FailureSetting) {
		t.Helper()
		r.ApplyControl(control.State{VolumeMultiplier: 1, Failures: faults})
		now = now.Add(time.Minute)
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	step(nil)
	step(map[string]control.FailureSetting{
		"gpu_nvlink_degraded": {Enabled: true, Scope: "partition:lab/east/default/default", Intensity: 1},
		"gpu_cooling_fault":   {Enabled: true, Scope: "rack:lab/east", Intensity: 1},
	})
	if len(logs.Streams) != 0 {
		t.Fatalf("unexpected forwarding without a rack leak or domain fault: %+v", logs.Streams)
	}
	step(map[string]control.FailureSetting{
		"gpu_leak_detected":   {Enabled: true, Scope: "rack:lab/east", Intensity: 1},
		"gpu_nvlink_degraded": {Enabled: true, Scope: "domain:lab/west/default", Intensity: 1},
	})
	// Exact Alertmanager v0.28.1 Message, Data and Alert key sets. A
	// permissive struct decoder would miss extra keys and absent zeros.
	want := map[string]struct {
		labels, annotations map[string]string
		key, fingerprint    string
	}{
		"webhook-gateway": {
			map[string]string{"alertname": "RedfishEventNotification", "job": "webhook-gateway", "instance": "rack:lab/east", "severity": "critical", "sensor": "LeakageDetectors"},
			map[string]string{"event_type": "Alert", "message": "Leak detected at cooling manifold"},
			`{}:{alertname="RedfishEventNotification", instance="rack:lab/east"}`, "0329bb38b9e7bef9",
		},
		"port_metrics_deviation": {
			map[string]string{"alertname": "PortDegradationLinkErrors", "job": "port_metrics_deviation", "instance": "domain:lab/west/default", "severity": "warning"},
			map[string]string{},
			`{}:{alertname="PortDegradationLinkErrors", instance="domain:lab/west/default"}`, "5e0510c2668da2ef",
		},
	}
	for _, stream := range logs.Streams {
		job := stream.Labels["job"]
		expected, ok := want[job]
		if !ok || !maps.Equal(stream.Labels, map[string]string{"job": job, "instance": "head-a:8081"}) || len(stream.Lines) != 1 {
			t.Fatalf("unexpected stream %+v", stream)
		}
		delete(want, job)
		line := stream.Lines[0]
		var got any
		if err := json.Unmarshal([]byte(line.Body), &got); err != nil || !line.T.Equal(now) || len(line.Meta) != 0 {
			t.Fatalf("invalid line %+v: %v", line, err)
		}
		labels, annotations := map[string]any{}, map[string]any{}
		for k, v := range expected.labels {
			labels[k] = v
		}
		for k, v := range expected.annotations {
			annotations[k] = v
		}
		body := map[string]any{
			"version": "4", "groupKey": expected.key, "truncatedAlerts": float64(0),
			"receiver": job, "externalURL": "", "status": "firing",
			"groupLabels":  map[string]any{"alertname": labels["alertname"], "instance": labels["instance"]},
			"commonLabels": labels, "commonAnnotations": annotations,
			"alerts": []any{map[string]any{
				"labels": labels, "annotations": annotations, "status": "firing",
				"startsAt": "2026-01-01T00:03:00Z", "endsAt": "0001-01-01T00:00:00Z",
				"generatorURL": "", "fingerprint": expected.fingerprint,
			}},
		}
		if !reflect.DeepEqual(got, body) {
			t.Fatalf("got %s, want %+v", line.Body, body)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing notifications %+v", want)
	}
	step(nil)
	if len(logs.Streams) != 2 || len(metrics.Find("up")) != 4 {
		t.Fatalf("expected two firing notifications and four scrapes, got %d and %d", len(logs.Streams), len(metrics.Find("up")))
	}
}

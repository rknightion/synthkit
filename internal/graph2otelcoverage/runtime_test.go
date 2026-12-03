// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const fixtureTenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"

func TestGraph2otelOfflineCoverage(t *testing.T) {
	raw, err := os.ReadFile("../../e2e/fixtures/graph2otel-coverage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	bp, err := blueprint.Load(raw, reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	run := runner.New(runner.Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	// Monday through Thursday, both overnight and business windows. Time advances
	// through the ordinary one-shot runner and dry-run native writers, not sleeps.
	start := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	end := start.Add(72 * time.Hour)
	for now := start; !now.After(end); now = now.Add(time.Minute) {
		if err := run.RunOnce(ctx, now); err != nil {
			t.Fatalf("collection tick %s: %v", now, err)
		}
	}
	metricFrames, logFrames := metrics.Captured(), logs.Captured()
	catalogue := pinnedCatalogue(t)
	inventory, err := observed(catalogue, fixtureTenant, metricFrames, logFrames)
	if err != nil {
		t.Fatal(err)
	}
	reqs := pinnedRequirements(t)
	pending := os.DirFS("testdata/pending")
	var covered []string
	problems := checkPending(pending, reqs, func(r requirement) (bool, error) {
		yes, err := inventory.witness(r)
		if yes {
			covered = append(covered, r.id)
		}
		return yes, err
	})
	shapes := make([]captureShape, 0, len(inventory.shapes))
	var multiDay bool
	for _, k := range slices.Sorted(maps.Keys(inventory.shapes)) {
		shape := inventory.shapes[k]
		shapes = append(shapes, shape)
		if shape.Signal == "graph2otel.collector.expected_interval" && shape.Last.Sub(shape.First) >= 48*time.Hour {
			multiDay = true
		}
	}
	if !multiDay {
		t.Error("scheduled collector interval did not span more than one day of emitted sample time")
	}
	manifest, err := json.Marshal(struct {
		Start, End time.Time
		Shapes     []captureShape
		Covered    []string
	}{start, end, shapes, covered})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("graph2otel offline input evidence: fixture_sha256=%x manifest_sha256=%x %s", sha256.Sum256(raw), sha256.Sum256(manifest), manifest)
	for _, err := range problems {
		t.Error(err)
	}
	if t.Failed() {
		t.FailNow()
	}

	t.Run("actual_emitted_item_removal", func(t *testing.T) {
		const metric = "graph2otel.collector.expected_interval"
		var affected []requirement
		for _, req := range reqs {
			if req.signal.name != metric {
				continue
			}
			yes, err := inventory.witness(req)
			if err != nil {
				t.Fatal(err)
			}
			if yes {
				affected = append(affected, req)
			}
		}
		// Verify the removal against the complete ratchet (the remaining pending IDs
		// are still valid), using the exact inventory that went green immediately above.
		if len(affected) == 0 {
			t.Fatal("no witness for the scheduled collector interval")
		}
		without, err := observed(catalogue, fixtureTenant, withoutMetric(metricFrames, metric), logFrames)
		if err != nil {
			t.Fatal(err)
		}
		problems := checkPending(pending, reqs, without.witness)
		if len(problems) != len(affected) {
			t.Fatalf("removed one instrument: got %v across %d affected requirements", problems, len(affected))
		}
		for i, req := range affected {
			msg := problems[i].Error()
			if !strings.Contains(msg, req.id) || !strings.Contains(msg, "uncovered and not pending") || req.title != "" && !strings.Contains(msg, req.title) {
				t.Fatalf("removed instrument not diagnosed in context: %s", msg)
			}
			t.Logf("removal correctly failed: %s", msg)
		}
	})

	t.Run("actual_emitted_log_removal", func(t *testing.T) {
		const event = "teams.network_region"
		without, err := observed(catalogue, fixtureTenant, metricFrames, withoutEvent(logFrames, event))
		if err != nil {
			t.Fatal(err)
		}
		problems := checkPending(pending, reqs, without.witness)
		want := []string{"catalogue/log/teams.network_region", "dashboard/teams/panel-4101/A/log/teams.network_region (Network regions)"}
		if len(problems) != len(want) {
			t.Fatalf("removed one named event: got %v", problems)
		}
		for i, prefix := range want {
			msg := problems[i].Error()
			if !strings.HasPrefix(msg, prefix+": uncovered and not pending") {
				t.Fatalf("removed event not diagnosed in context: %s", msg)
			}
			t.Logf("log removal correctly failed: %s", msg)
		}
	})
}

func withoutMetric(frames []otlp.MetricResource, name string) []otlp.MetricResource {
	out := slices.Clone(frames)
	for i := range out {
		out[i].Metrics = slices.DeleteFunc(slices.Clone(out[i].Metrics), func(m otlp.Metric) bool { return m.Name == name })
	}
	return out
}

func withoutEvent(frames []otlp.LogResource, name string) []otlp.LogResource {
	out := slices.Clone(frames)
	for i := range out {
		out[i].Records = slices.DeleteFunc(slices.Clone(out[i].Records), func(record otlp.LogRecord) bool { return record.EventName == name })
	}
	return out
}

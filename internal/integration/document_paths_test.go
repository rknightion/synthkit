// SPDX-License-Identifier: AGPL-3.0-only

package integration_test

import (
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/shape"
)

// Ten requests per second visit a quota twice. Only the second caller has a
// deadline, set far below a healthy query so both its attempts time out.
const documentPaths = `
name: shared-document
label: shared-document
environments:
  - name: prod
    weight: 1
    cloud: {provider: aws, account_id: "111122223333", region: eu-west-1, vpc_id: vpc-fixture}
    cluster:
      type: eks
      name: fixture-prod
      node_groups: [{name: general, instance_type: m6i.large, desired: 2}]
    databases:
      - {engine: docdb, name: documents-prod, observability: {cloudwatch: true, dbo11y: false}}
    resources:
      - {name: lookup, kind: dependency, latency_ms: 100}
      - {name: reads, kind: quota, limit_rps: 1000, demand: {off_peak_rps: 20, peak_rps: 20, load: constant}}
workloads:
  - type: app
    name: journey
    runs_on: fixture-prod
    traffic: {off_peak_rps: 10, peak_rps: 10, calls_per_path: true}
    services:
      - {name: front, entry: true, calls: [left, right]}
      - {name: left, calls: [store], add_call_time: true}
      - name: right
        calls: [store]
        call_policies:
          store: {timeout_ms: 2, retries: 1, backoff_ms: 7, retry_on: [timeout]}
      - {name: store, type: db, db_instance: documents, uses: [reads, lookup]}
`

func TestDocumentPaths(t *testing.T) {
	reg := runner.Catalog()
	now := time.Date(2026, 10, 21, 10, 0, 0, 0, time.UTC)
	build := func(doc string) blueprint.WorkloadInstance {
		t.Helper()
		res, err := blueprint.Load([]byte(doc), reg)
		if err != nil {
			t.Fatal(err)
		}
		return res.Workloads[0]
	}
	// The unchanged traversal never takes the right-hand call.
	legacy := documentWorkload(t, build(strings.Replace(documentPaths, "calls_per_path: true", "calls_per_path: false", 1)))
	if calls := legacy.Minter().Mint(now, 1, shape.New("UTC", nil))[0].Calls; len(calls) != 3 || calls[1].ParentHopIndex != 0 {
		t.Fatalf("default tree %+v", calls)
	}
	w := documentWorkload(t, build(documentPaths))
	for _, r := range w.Minter().Mint(now, 1, shape.New("UTC", nil)) {
		c := r.Calls
		if len(c) != 5 || c[1].ParentHopIndex != 0 || c[1].Failed || c[3].ParentHopIndex != 2 || c[4].ParentHopIndex != 2 || !c[3].TimedOut || !c[4].TimedOut || c[4].Attempt != 1 || c[4].Offset-c[3].Offset != 9*time.Millisecond || c[1].SpanID == c[3].SpanID || c[3].SpanID == c[4].SpanID {
			t.Fatalf("shared target attempts %+v", c)
		}
		// The delay before the first child is 10% of independent work.
		own := 10 * (c[1].Offset - c[0].Offset)
		if diff := c[0].Duration - own - c[1].Duration; diff.Abs() > 12*time.Nanosecond {
			t.Fatalf("left elapsed %v, own %v, query %v", c[0].Duration, own, c[1].Duration)
		}
	}
	short := strings.Replace(documentPaths, "peak_rps: 20, load", "peak_rps: 15, load", 1)
	short = strings.Replace(short, "off_peak_rps: 20", "off_peak_rps: 15", 1)
	if _, err := blueprint.Load([]byte(short), reg); err == nil || !strings.Contains(err.Error(), "demand.peak_rps") {
		t.Fatalf("expected both calls in demand, got %v", err)
	}
}

func TestDocumentAdditiveHoldOverlap(t *testing.T) {
	// The example pool's 20 ms already includes its 15 ms query.
	doc := strings.Replace(exReadText(t, causalExampleFixture), "entry: true", "entry: true\n        add_call_time: true", 1)
	if _, err := blueprint.Load([]byte(doc), runner.Catalog()); err == nil || !strings.Contains(err.Error(), "would count held_across") {
		t.Fatalf("overlapping time sources: %v", err)
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/loki"
)

func TestKubernetesLogsOnlyRunner(t *testing.T) {
	const cluster = "test-journal-cluster"
	const config = `
name: test-journal
shape: business_hours_plateau
timezone: UTC
environments:
  - name: test
    cluster:
      type: baremetal
      name: ` + cluster + `
      platform:
        os_image: Ubuntu 24.04 LTS
        os_id: ubuntu
        container_runtime: containerd://2.1.7
        kubernetes_version: "1.35"
        kubelet_version: v1.35.2
        kernel_version: "6.8.0"
      nodes: [{hostname: test-journal-node, ip: 192.0.2.10, cpus: 2, memory_gib: 4, arch: x86_64}]
      k8s_monitoring:
        enabled: true
        features: {cluster_metrics: true, node_logs: true}
`
	for _, tc := range []struct {
		name        string
		withMetrics bool
		logCode     operationalerr.Code
	}{
		{name: "paired_sinks", withMetrics: true},
		{name: "logs_only"},
		{name: "logs_only_sink_error", logCode: operationalerr.CodeRejected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := runner.Catalog()
			resolved, err := blueprint.Load([]byte(config), reg)
			if err != nil {
				t.Fatalf("load journal blueprint: %v", err)
			}

			logs := &k8sJournalCapture{writeError: operationalerr.New(tc.logCode)}
			sinks := runner.Sinks{Logs: logs}
			metrics := &coretest.MetricCapture{}
			if tc.withMetrics {
				sinks.Metrics = metrics
			}
			r := runner.New(sinks, reg, runner.Options{SendShards: 1})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			})
			if err := r.AddBlueprint(resolved); err != nil {
				t.Fatalf("add journal blueprint: %v", err)
			}

			now := time.Date(2026, 6, 17, 11, 0, 0, 0, time.UTC)
			if err := r.RunOnce(t.Context(), now); operationalerr.CodeOf(err) != tc.logCode {
				t.Fatalf("RunOnce error = %v, want operational code %q", err, tc.logCode)
			}

			var node string
			for _, stream := range logs.Streams {
				if stream.Labels["cluster"] == cluster && stream.Labels["source"] == "journal" &&
					len(stream.Lines) > 0 && stream.Lines[0].Body != "" && stream.Lines[0].T.Equal(now) {
					node = stream.Labels["instance"]
					break
				}
			}
			if node == "" {
				t.Fatal("no node journal record reached the log sink")
			}
			t.Log("node journal record reached the log sink")
			if tc.logCode != operationalerr.CodeNone {
				t.Logf("RunOnce returned the journal sink error with code %q", tc.logCode)
			}

			if tc.withMetrics {
				series := metrics.Find("kube_node_info")
				if len(series) != 1 || series[0].Labels["node"] != node ||
					series[0].Labels["cluster"] != cluster || series[0].Value != 1 || !series[0].T.Equal(now) {
					t.Fatalf("want one kube_node_info sample of value 1 for the journal node at the tick, got %v", series)
				}
				t.Log("paired metrics sink received kube_node_info for the journal node")
			}
		})
	}
}

type k8sJournalCapture struct {
	coretest.LogCapture
	writeError error
}

func (c *k8sJournalCapture) Write(ctx context.Context, streams []loki.Stream) error {
	return errors.Join(c.LogCapture.Write(ctx, streams), c.writeError)
}

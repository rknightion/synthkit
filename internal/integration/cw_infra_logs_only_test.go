// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/loki"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestCloudWatchInfrastructureLogsOnlyRunner(t *testing.T) {
	const cluster = "test-cw-journal-cluster"
	const config = `
name: test-cw-journal
shape: business_hours_plateau
timezone: UTC
environments:
  - name: test
    cloud:
      provider: aws
      account_id: "111122223333"
      region: eu-west-1
      vpc_id: vpc-test-cw-journal
      cloudwatch_export: %s
      cloudwatch: {albs: 0, s3_buckets: 0, firehose: false, nlb: false, ebs: false, nat_gateway: false, private_link: false, eks: true}
    cluster:
      type: eks
      name: ` + cluster + `
      node_groups: [{name: general, instance_type: m6i.large, desired: 1}]
      observability: {cloudwatch: false}
      k8s_monitoring:
        enabled: true
        features: {cluster_metrics: true, node_logs: true}
`
	for _, tc := range []struct {
		name       string
		export     string
		prometheus bool
		native     bool
	}{
		{name: "prometheus_paired_sinks", export: "remote_write", prometheus: true},
		{name: "otlp_selected_with_both_metric_writers", export: "otlp", prometheus: true, native: true},
		{name: "otlp_without_native_writer", export: "otlp", prometheus: true},
		{name: "prometheus_logs_only", export: "remote_write"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := runner.Catalog()
			resolved, err := blueprint.Load([]byte(fmt.Sprintf(config, tc.export)), reg)
			if err != nil {
				t.Fatalf("load EKS blueprint: %v", err)
			}

			logs := &coretest.LogCapture{}
			prometheus := &coretest.MetricCapture{}
			native := &duOTLPMetricCapture{}
			sinks := runner.Sinks{Logs: logs}
			if tc.prometheus {
				sinks.Metrics = prometheus
			}
			if tc.native {
				sinks.OTLPMetrics = native
			}
			r := runner.New(sinks, reg, runner.Options{SendShards: 1})
			t.Cleanup(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			})
			if err := r.AddBlueprint(resolved); err != nil {
				t.Fatalf("add EKS blueprint: %v", err)
			}

			now := time.Date(2026, 6, 17, 11, 0, 0, 0, time.UTC)
			if err := r.RunOnce(t.Context(), now); err != nil {
				t.Fatalf("RunOnce: %v", err)
			}
			if !slices.ContainsFunc(logs.Streams, func(stream loki.Stream) bool {
				return stream.Labels["cluster"] == cluster && stream.Labels["source"] == "journal" &&
					len(stream.Lines) > 0 && stream.Lines[0].Body != "" && stream.Lines[0].T.Equal(now)
			}) {
				t.Fatal("no EKS node journal record reached the log sink")
			}
			t.Log("EKS node journal record reached the log sink")

			series := prometheus.Find("aws_eks_apiserver_request_total_average")
			if want := tc.prometheus && tc.export == "remote_write"; want {
				if len(series) != 1 || series[0].Labels["dimension_ClusterName"] != cluster ||
					series[0].Value <= 0 || !series[0].T.Equal(now) {
					t.Fatalf("want a positive EKS API request sample for the cluster at the tick, got %v", series)
				}
				t.Log("Prometheus received aws_eks_apiserver_request_total_average")
			} else if len(series) != 0 {
				t.Fatalf("unexpected Prometheus EKS API request samples: %v", series)
			}

			if tc.native {
				if !slices.ContainsFunc(native.resources, func(res otlp.MetricResource) bool {
					return slices.ContainsFunc(res.Metrics, func(metric otlp.Metric) bool {
						if metric.Name != "amazonaws.com/AWS/EKS/apiserver_request_total" ||
							metric.Kind != otlp.MetricSummary || len(metric.Summaries) != 1 {
							return false
						}
						point := metric.Summaries[0]
						dimensions, _ := point.Attrs["Dimensions"].(map[string]string)
						return dimensions["ClusterName"] == cluster && point.Count > 0 && point.Sum > 0 && point.Time.Equal(now)
					})
				}) {
					t.Fatal("OTLP sink received no EKS API request summary for the cluster at the tick")
				}
				t.Log("OTLP received amazonaws.com/AWS/EKS/apiserver_request_total")
			}
		})
	}
}

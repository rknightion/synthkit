// SPDX-License-Identifier: AGPL-3.0-only

package redshift

import (
	"fmt"
	"maps"
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func extendedConfig() *Config {
	cfg := config()
	cfg.Clusters[0].ExtendedMetrics = &ExtendedMetrics{
		NodeID: ptr("node-1"), CommitQueueLength: ptr(3.0),
		ConcurrencyScalingActiveClusters: ptr(1.0), MaxConfiguredConcurrencyScalingClusters: ptr(4.0),
		NumExceededSchemaQuotas:      ptr(0.0),
		NetworkReceiveBytesPerSecond: ptr(1536.0), NetworkTransmitBytesPerSecond: ptr(512.5),
		ReadBytesPerOperation: ptr(4096.0), WriteBytesPerOperation: ptr(1024.0),
	}
	return cfg
}

func renderExtended(t *testing.T, cfg *Config) *coretest.MetricCapture {
	t.Helper()
	c, err := Build(cfg, fixtures())
	if err != nil {
		t.Fatal(err)
	}
	capture := &coretest.MetricCapture{}
	if err := c.Tick(t.Context(), time.Unix(1000, 0), coretest.World(capture, nil, nil)); err != nil {
		t.Fatal(err)
	}
	return capture
}

func TestRedshiftExtendedMetrics(t *testing.T) {
	doc, err := os.ReadFile("../../../signals/cw.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, ok := strings.Cut(string(doc), "[slug: cw-redshift-emitted]")
	if !ok {
		t.Fatal("missing Redshift emission contract")
	}
	section, _, _ = strings.Cut(section, "### ")
	// Raw AWS units are pinned here because remote write carries no unit label.
	// Values are test-owned observations at 0.5 read and 0.25 write operations/s.
	rows := []struct {
		root, raw, unit, profiles string
		value, sum, count         float64
	}{
		{"commit_queue_length", "CommitQueueLength", "Count", "P11, P18", 3, 3, 1},
		{"concurrency_scaling_active_clusters", "ConcurrencyScalingActiveClusters", "Count", "P18", 1, 1, 1},
		{"cpuutilization", "CPUUtilization", "Percent", "P11, P18", 12.5, 12.5, 1},
		{"database_connections", "DatabaseConnections", "Count", "P11, P18", 4, 4, 1},
		{"health_status", "HealthStatus", "Count", "P11, P18", 1, 1, 1},
		{"maintenance_mode", "MaintenanceMode", "Count", "P11, P18", 0, 0, 1},
		{"max_configured_concurrency_scaling_clusters", "MaxConfiguredConcurrencyScalingClusters", "Count", "P18", 4, 4, 1},
		{"network_receive_throughput", "NetworkReceiveThroughput", "Bytes/Second", "P11, P18", 1536, 1536, 1},
		{"network_transmit_throughput", "NetworkTransmitThroughput", "Bytes/Second", "P11, P18", 512.5, 512.5, 1},
		{"num_exceeded_schema_quotas", "NumExceededSchemaQuotas", "Count", "P18", 0, 0, 1},
		{"percentage_disk_space_used", "PercentageDiskSpaceUsed", "Percent", "P11, P18", 25, 25, 1},
		{"read_iops", "ReadIOPS", "Count/Second", "P11, P18", 0.5, 0.5, 1},
		{"read_latency", "ReadLatency", "Seconds", "P11, P18", 0.02, 0.6, 30},
		{"read_throughput", "ReadThroughput", "Bytes", "P11, P18", 2048, 2048, 1},
		{"total_table_count", "TotalTableCount", "Count", "P11, P18", 7, 7, 1},
		{"write_iops", "WriteIOPS", "Count/Second", "P11, P18", 0.25, 0.25, 1},
		{"write_latency", "WriteLatency", "Seconds", "P11, P18", 0.04, 0.6, 15},
		{"write_throughput", "WriteThroughput", "Bytes", "P11, P18", 256, 256, 1},
	}
	full := renderExtended(t, extendedConfig())
	if n := len(full.All()); n != 175 {
		t.Fatalf("got %d series, want 20 cluster/queue bases and 15 node bases times five", n)
	}
	for _, r := range rows {
		base := "aws_redshift_" + r.root
		row := fmt.Sprintf("| `%s` | `%s` | %s | %s |", base, r.raw, r.unit, r.profiles)
		if !strings.Contains(string(doc), row) {
			t.Errorf("missing source row %s", row)
		}
		unit := strings.ReplaceAll(strings.ToLower(r.unit), "/", "_per_")
		if !strings.Contains(section, "root: "+r.root+", type: gauge, unit: "+unit+",") {
			t.Errorf("%s missing gauge unit %s", base, unit)
		}
		profiles := strings.Split(r.profiles, ", ")
		for suffix, want := range map[string]float64{"_sum": r.sum, "_average": r.value, "_minimum": r.value, "_maximum": r.value, "_sample_count": r.count} {
			samples := full.Find(base + suffix)
			if len(samples) != len(profiles) {
				t.Fatalf("%s%s got %d series for profiles %v", base, suffix, len(samples), profiles)
			}
			for _, profile := range profiles {
				labels := map[string]string{"account_id": "123456789012", "region": "eu-west-1", "namespace": "AWS/Redshift", "job": "cloud/aws/redshift", "name": "collector", "dimension_ClusterIdentifier": "warehouse"}
				if profile == "P11" {
					labels["dimension_NodeID"] = "node-1"
				}
				found := false
				for _, s := range samples {
					if maps.Equal(s.Labels, labels) && s.Kind == promrw.KindGauge && s.Value == want {
						found = true
					}
				}
				if !found {
					t.Errorf("%s%s %s want %g %s with %v, got %+v", base, suffix, profile, want, r.unit, labels, samples)
				}
			}
		}
	}
	// Every default series, including queue identities and timestamps, survives.
	plain := renderExtended(t, config())
	if len(plain.All()) != 50 {
		t.Fatal("default inventory changed")
	}
	for _, s := range plain.All() {
		var cluster []promrw.Series
		for _, v := range full.Find(s.Name) {
			if _, ok := v.Labels["dimension_NodeID"]; !ok {
				cluster = append(cluster, v)
			}
		}
		if !reflect.DeepEqual(cluster, []promrw.Series{s}) {
			t.Errorf("default changed for %s: %+v", s.Name, cluster)
		}
	}
}

func TestRedshiftExtendedIdleCluster(t *testing.T) {
	cfg := extendedConfig()
	c := &cfg.Clusters[0]
	c.ReadIO = nil
	c.WriteIO.OperationsPerSecond = 0
	c.ExtendedMetrics.NodeID = nil
	cap := renderExtended(t, cfg)
	if n := len(cap.All()); n != 90 {
		t.Fatalf("got %d series, want 18 bases without latency or nodes", n)
	}
	for _, s := range cap.All() {
		if _, ok := s.Labels["dimension_NodeID"]; ok || strings.Contains(s.Name, "latency") {
			t.Errorf("unexpected idle series %+v", s)
		}
	}
	for _, root := range []string{"read_iops", "write_iops", "read_throughput", "write_throughput"} {
		if got := cap.Find("aws_redshift_" + root + "_sum"); len(got) != 1 || got[0].Value != 0 {
			t.Errorf("%s want zero, got %v", root, got)
		}
	}
}

func TestRedshiftExtendedValidation(t *testing.T) {
	for name, mutate := range map[string]func(*ExtendedMetrics){
		"blank node":             func(e *ExtendedMetrics) { e.NodeID = ptr(" ") },
		"missing count":          func(e *ExtendedMetrics) { e.CommitQueueLength = nil },
		"missing rate":           func(e *ExtendedMetrics) { e.NetworkReceiveBytesPerSecond = nil },
		"missing size":           func(e *ExtendedMetrics) { e.WriteBytesPerOperation = nil },
		"scaling limit":          func(e *ExtendedMetrics) { e.MaxConfiguredConcurrencyScalingClusters = ptr(0.0) },
		"fractional quota count": func(e *ExtendedMetrics) { e.NumExceededSchemaQuotas = ptr(0.5) },
		"infinite rate":          func(e *ExtendedMetrics) { e.NetworkTransmitBytesPerSecond = ptr(math.Inf(1)) },
		"zero size":              func(e *ExtendedMetrics) { e.ReadBytesPerOperation = ptr(0.0) },
	} {
		cfg := extendedConfig()
		mutate(cfg.Clusters[0].ExtendedMetrics)
		if _, err := Build(cfg, fixtures()); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
}

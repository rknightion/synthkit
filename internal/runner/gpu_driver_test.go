// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/control"
	"github.com/rknightion/synthkit/internal/core/coretest"
)

func TestHGXDriverJournal(t *testing.T) {
	data, err := os.ReadFile("../../e2e/fixtures/driver-hgx.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cluster := string(data)
	const host = "hosts:\n  - {name: hgx-node-0000, ip: 10.50.0.10, cpus: 128, memory_gb: 1024}\n"
	standalone := strings.Replace(cluster[:strings.Index(cluster, "environments:")]+host+cluster[strings.Index(cluster, "gpu_compute:"):], "      kubernetes_cluster: compute-cluster\n", "", 1)
	if _, err := blueprint.Load([]byte(cluster+"\n"+host), Catalog()); err == nil || !strings.Contains(err.Error(), "both standalone and cluster") {
		t.Fatalf("dual journal admission: %v", err)
	}
	for _, tc := range []struct{ name, source, job string }{
		{"cluster", cluster, "integrations/kubernetes/journal"},
		{"host", standalone, "integrations/node_exporter"},
		{"cluster off", strings.Replace(cluster, "node_logs: true", "node_logs: false", 1), ""},
		{"host off", strings.Replace(standalone, "memory_gb: 1024", "memory_gb: 1024, observability: {logs: false}", 1), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reg := Catalog()
			res, err := blueprint.Load([]byte(tc.source), reg)
			if err != nil {
				t.Fatal(err)
			}
			if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
				t.Fatal(err)
			}
			metrics, logs := &coretest.MetricCapture{}, &coretest.LogCapture{}
			r := New(Sinks{Metrics: metrics, Logs: logs}, reg, Options{SendShards: 1, SendCapacity: 20000, SendBatchMax: 1000})
			if err := r.AddBlueprint(res); err != nil {
				t.Fatal(err)
			}
			defer func() {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				r.DrainQueues(ctx)
			}()
			at := time.Date(2026, 10, 3, 0, 0, 0, 0, time.UTC)
			tick := func(now time.Time, mode, target string) {
				t.Helper()
				state := control.State{VolumeMultiplier: 1}
				if mode != "" {
					state.Failures = map[string]control.FailureSetting{mode: {Enabled: true, Intensity: 1, Scope: target}}
				}
				r.ApplyControl(state)
				if err := r.RunOnce(context.Background(), now); err != nil {
					t.Fatal(err)
				}
			}
			tick(at.Add(-time.Minute), "", "")
			tick(at, "gpu_xid_burst", "gpu:hgx-node-0000/3")
			tick(at, "gpu_xid_burst", "gpu:hgx-node-0000/3")
			tick(at.Add(time.Minute), "", "")
			tick(at.Add(2*time.Minute), "gpu_nvlink_error_burst", "gpu:hgx-node-0000/0")
			sw := at.Add(3 * time.Minute)
			tick(sw, "gpu_nvlink_error_burst", "nvport:site-a/hgx-a/hgx/hgx-node-0000/baseboard/3/46")
			gpu := res.GPU.Nodes[0].GPUs[3]
			if got := dcgmValue(t, metrics, at, "DCGM_FI_DEV_XID_ERRORS", gpu.UUID, map[string]string{"hostname": "hgx-node-0000", "pci_bus_id": "00000000:ab:00.0", "err_code": "74"}); got != 74 {
				t.Fatalf("raw Xid %g", got)
			}
			if got := dcgmValue(t, metrics, sw, "DCGM_EXP_XID_ERRORS_TOTAL", gpu.UUID, map[string]string{"xid": "74"}); got != 2 {
				t.Fatalf("Xid total %g", got)
			}
			var xid, sxid []string
			for _, stream := range logs.Streams {
				for _, line := range stream.Lines {
					if !strings.HasPrefix(line.Body, "NVRM:") && !strings.Contains(line.Body, "SXid") {
						continue
					}
					l := stream.Labels
					if tc.job == "" || l["job"] != tc.job || l["instance"] != "hgx-node-0000" || l["unit"] != "kernel" || l["blueprint"] != "" || l["pci_bus_id"] != "" || l["UUID"] != "" || l["pid"] != "" {
						t.Fatalf("driver journal labels %v", l)
					}
					if tc.name == "cluster" && (l["cluster"] != "compute-cluster" || l["source"] != "journal") || tc.name == "host" && l["transport"] != "kernel" {
						t.Fatalf("wrong journal %v", l)
					}
					switch {
					case line.T.Equal(at):
						xid = append(xid, line.Body)
					case line.T.Equal(sw):
						sxid = append(sxid, line.Body)
					default:
						t.Fatalf("unexpected event %v", line)
					}
				}
			}
			if tc.job == "" {
				return
			}
			const body = "NVRM: Xid (PCI:0000:ab:00): 74"
			if !slices.Equal(xid, []string{"NVRM: GPU at PCI:0000:ab:00: " + gpu.UUID, "NVRM: GPU Board Serial Number: " + gpu.BoardSerial, body, body}) {
				t.Fatalf("Xid burst %q", xid)
			}
			if len(sxid) != 3 || sxid[0] != "nvidia-nvswitch3: SXid (PCI:0000:c1:00.0): 28006, Non-fatal, Link 46 MC TS crumbstore MCTO (First)" || !strings.Contains(sxid[1], "Engine instance 46") || !strings.Contains(sxid[2], "Data {0x00140004,") {
				t.Fatalf("SXid example %q", sxid)
			}
		})
	}
}

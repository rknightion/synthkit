// SPDX-License-Identifier: AGPL-3.0-only

package vast_test

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/vast"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/promrw"
)

func TestVASTExternalProfile(t *testing.T) {
	st := fixture.GPUStorageCluster{Name: "array", Key: "storage:array", Devices: []fixture.GPUDevice{
		{Kind: "cnode", Name: "compute", Key: "device:compute", NICs: []fixture.GPUNIC{{Name: "eth0"}}},
		{Kind: "dnode", Name: "data", Key: "device:data"},
	}}
	fx := &fixture.Set{Seed: "test", GPU: &fixture.GPUSelection{Topology: &fixture.GPUTopology{StorageClusters: []fixture.GPUStorageCluster{st}}, StorageClusterNames: []string{"array"}}}
	for version, want := range map[string]float64{"4.2": 4020000, "4.3": 4030000, "4.4": 4040000} {
		c, err := vast.New(&vast.Config{Version: version, ViewPath: "/tenant-01/view-01"}, fx)
		if err != nil {
			t.Fatal(err)
		}
		cap := &coretest.MetricCapture{}
		if err := c.Tick(t.Context(), time.Unix(0, 0), coretest.World(cap, nil, nil)); err != nil {
			t.Fatal(err)
		}
		if rows := cap.Find("vast_cluster_version"); len(rows) != 1 || rows[0].Value != want {
			t.Fatalf("version %s: %v", version, rows)
		}
		if len(cap.Names()) != 52 || len(cap.All()) != 59 {
			t.Fatalf("unexpected inventory: %v", cap.Names())
		}
		for _, s := range cap.All() {
			keys := "cluster"
			switch {
			case strings.HasPrefix(s.Name, "vast_cluster_metrics_"):
				keys += " proto_name"
			case strings.HasPrefix(s.Name, "vast_cnode_"), strings.HasPrefix(s.Name, "vast_dnode_"):
				keys += " guid hostname id name"
			case strings.HasPrefix(s.Name, "vast_view_"):
				keys += " guid name path"
			case strings.HasPrefix(s.Name, "vast_quota_"):
				keys += " guid path title"
			case strings.HasPrefix(s.Name, "vast_user_"):
				keys += " more_info name uid"
			case strings.HasPrefix(s.Name, "vast_nic_"):
				keys += " display_name hostname"
			case strings.HasPrefix(s.Name, "vast_fan_"), strings.HasPrefix(s.Name, "vast_psu_"):
				keys = "box cluster location title"
			case strings.HasPrefix(s.Name, "vast_nvram_"), strings.HasPrefix(s.Name, "vast_ssd_"):
				if !strings.HasSuffix(s.Name, "_raid_healthy") {
					keys += " guid sn title"
				}
			}
			if strings.Join(slices.Sorted(maps.Keys(s.Labels)), " ") != keys || s.Labels["cluster"] != "array" {
				t.Fatalf("unexpected labels on %s: %v", s.Name, s.Labels)
			}
			if p, ok := s.Labels["path"]; ok && p != "/tenant-01/view-01" {
				t.Fatalf("unexpected path %q", p)
			}
			kind := promrw.KindGauge
			if strings.Contains(s.Name, "_latency_") {
				kind = promrw.KindHistogram
			}
			if s.Kind != kind || strings.HasSuffix(s.Name, "_bucket") {
				t.Fatalf("unexpected sample %s kind %v", s.Name, s.Kind)
			}
		}
	}
}

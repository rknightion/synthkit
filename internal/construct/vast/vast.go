// SPDX-License-Identifier: AGPL-3.0-only

// Package vast models the external VAST 4.2 to 4.4 exporter in signals/vast.md.
package vast

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/failuremode"
	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/promrw"
	"github.com/rknightion/synthkit/internal/state"
)

// Config declares a single fictional tenant profile for the selected storage clusters.
type Config struct {
	Version  string `yaml:"version"`   // External exporter profile, one of "4.2", "4.3" or "4.4".
	ViewPath string `yaml:"view_path"` // Reserved synthetic view and quota path, exactly /tenant-01/view-01.
}

func (cfg *Config) clusters(fx *fixture.Set) ([]fixture.GPUStorageCluster, error) {
	if cfg == nil || fx == nil || fx.GPU == nil || fx.GPU.Topology == nil {
		return nil, fmt.Errorf("vast: storage selection required")
	}
	if cfg.Version != "4.2" && cfg.Version != "4.3" && cfg.Version != "4.4" {
		return nil, fmt.Errorf("vast: version must be 4.2, 4.3 or 4.4")
	}
	if cfg.ViewPath != "/tenant-01/view-01" {
		return nil, fmt.Errorf("vast: view_path must use the reserved synthetic path /tenant-01/view-01")
	}
	s := fx.GPU
	if len(s.StorageClusterNames) == 0 || len(s.PoolNames)+len(s.FabricNames)+len(s.SchedulerNames) != 0 {
		return nil, fmt.Errorf("vast: only gpu_storage_clusters selectors are supported")
	}
	var selected []fixture.GPUStorageCluster
	for _, st := range s.Topology.StorageClusters {
		if !slices.Contains(s.StorageClusterNames, st.Name) {
			continue
		}
		var cnodes, dnodes int
		for _, device := range st.Devices {
			switch device.Kind {
			case "cnode":
				cnodes++
			case "dnode":
				dnodes++
			default:
				return nil, fmt.Errorf("vast: %s requires only cnode and dnode devices", st.Name)
			}
		}
		if cnodes == 0 || dnodes == 0 {
			return nil, fmt.Errorf("vast: %s requires both cnode and dnode devices", st.Name)
		}
		selected = append(selected, st)
	}
	if len(selected) != len(s.StorageClusterNames) {
		return nil, fmt.Errorf("vast: unknown storage selection")
	}
	return selected, nil
}

// ResolveIntegration validates the storage inventory at blueprint load time.
func (cfg *Config) ResolveIntegration(fx *fixture.Set) error {
	_, err := cfg.clusters(fx)
	return err
}

type exporter struct {
	cfg      Config
	seed     string
	clusters []fixture.GPUStorageCluster
	metrics  *state.State
	last     time.Time
	started  bool
}

// New binds one exporter profile to the selected substrate.
func New(raw any, fx *fixture.Set) (core.Construct, error) {
	cfg, _ := raw.(*Config)
	clusters, err := cfg.clusters(fx)
	if err != nil {
		return nil, err
	}
	return &exporter{cfg: *cfg, seed: fx.Seed, clusters: clusters, metrics: state.NewState()}, nil
}

func (*exporter) Kind() string                { return "vast" }
func (*exporter) Signals() []core.SignalClass { return []core.SignalClass{core.Metrics} }
func (*exporter) Interval() time.Duration     { return time.Minute }

// FailureModes keeps only storage latency shared with other fixture consumers.
func FailureModes() []failuremode.Mode {
	return append(fixture.GPUFailureModes("vast"),
		failuremode.Mode{Name: "vast_dnode_failure", Axis: fixture.AxisGPUStorage, Help: "Fail the first DNode in canonical order"},
		failuremode.Mode{Name: "vast_capacity_near_full", Axis: fixture.AxisGPUStorage, Help: "Raise storage utilisation towards 98 percent"},
		failuremode.Mode{Name: "vast_quota_limit", Axis: fixture.AxisGPUStorage, Help: "Fill the synthetic view to its hard quota"})
}

func (e *exporter) Tick(ctx context.Context, now time.Time, w *core.World) error {
	if w == nil || w.Metrics == nil {
		return nil
	}
	// Prime one minute, then account for time once across all selected clusters.
	seconds := 0.0
	if !e.started {
		seconds = e.Interval().Seconds()
		e.started = true
		e.last = now
	} else if now.After(e.last) {
		seconds = now.Sub(e.last).Seconds()
		e.last = now
	}
	for _, st := range e.clusters {
		intensity := func(mode string) float64 {
			if w.Shape == nil {
				return 0
			}
			_, v := w.Shape.Eval(now, mode, st.Key)
			return v
		}
		e.scrape(st, intensity, seconds)
	}
	batch := e.metrics.Collect(now)
	// The exporter wraps each sum and count as a histogram without buckets.
	// Only these components use Add. Observe would invent a +Inf bucket.
	for i := range batch {
		if batch[i].Kind == promrw.KindCounter {
			batch[i].Kind = promrw.KindHistogram
		}
	}
	return w.Metrics.Write(ctx, batch)
}

func flag(on bool) float64 {
	if on {
		return 1
	}
	return 0
}

func (e *exporter) scrape(st fixture.GPUStorageCluster, intensity func(string) float64, seconds float64) {
	labels := func(extra map[string]string) map[string]string { extra["cluster"] = st.Name; return extra }
	guid := func(key string) string { return fixture.NodeUID(e.seed, st.Key, key) }
	set := e.metrics.Set
	base := map[string]string{"cluster": st.Name}
	// Synthetic raw capacity units. Other views occupy the rest of the cluster.
	const physical = 1 << 48
	used := physical * (.60 + .38*intensity("vast_capacity_near_full"))
	set("vast_cluster_version", base, map[string]float64{"4.2": 4020000, "4.3": 4030000, "4.4": 4040000}[e.cfg.Version])
	set("vast_cluster_online", base, 1)
	set("vast_cluster_physical_space", base, physical)
	set("vast_cluster_logical_space", base, physical*2)
	set("vast_cluster_physical_space_in_use", base, used)
	set("vast_cluster_logical_space_in_use", base, used*2)
	set("vast_cluster_drr", base, 2)
	set("vast_cluster_auxiliary_space_in_use", base, physical*.01)
	for _, kind := range []string{"nvram", "ssd", "memory"} {
		set("vast_"+kind+"_raid_healthy", base, 1)
	}

	fault := intensity("vast_dnode_failure") > 0
	for i, d := range st.Devices {
		failed := fault && d.Kind == "dnode"
		if failed {
			fault = false
		}
		node := labels(map[string]string{"name": d.Name, "hostname": d.Name, "guid": guid(d.Key), "id": strconv.Itoa(i + 1)})
		e.health(d.Kind, node, failed)
		for _, nic := range d.NICs {
			set("vast_nic_active", labels(map[string]string{"hostname": d.Name, "display_name": nic.Name}), flag(!failed))
		}
	}
	for _, kind := range []string{"ssd", "nvram"} {
		e.health(kind, labels(map[string]string{"guid": guid(kind), "title": kind + "-01", "sn": fixture.GPUSerial(e.seed, kind, st.Key)}), false)
	}
	for _, kind := range []string{"fan", "psu"} {
		set("vast_"+kind+"_active", labels(map[string]string{"box": "dbox-01", "location": "1", "title": kind + "-01"}), 1)
	}

	view := labels(map[string]string{"path": e.cfg.ViewPath, "name": "view-01", "guid": guid("view")})
	quota := labels(map[string]string{"path": e.cfg.ViewPath, "title": "quota-01", "guid": guid("quota")})
	const hard = physical / 8
	occupied := hard * (.5 + .5*intensity("vast_quota_limit"))
	set("vast_view_logical_capacity", view, occupied)
	set("vast_view_physical_capacity", view, occupied/2)
	set("vast_quota_used_capacity", quota, occupied)
	set("vast_quota_soft_limit", quota, hard*.9)
	set("vast_quota_hard_limit", quota, hard)
	set("vast_quota_ok", quota, flag(occupied < hard))
	set("vast_quota_used_inodes", quota, 1<<20)
	set("vast_quota_soft_limit_inodes", quota, 3<<20)
	set("vast_quota_hard_limit_inodes", quota, 4<<20)
	set("vast_quota_num_exceeded_users", quota, 0)
	set("vast_quota_num_blocked_users", quota, 0)

	user := labels(map[string]string{"name": "user-01", "uid": "1001", "more_info": "tenant-01"})
	set("vast_user_total_bw", user, 100)
	set("vast_user_bw", user, 100)
	set("vast_user_read_bw", user, 80)
	set("vast_user_write_bw", user, 20)
	multiplier := 1 + 9*intensity("gpu_storage_latency")
	for _, proto := range []string{"NFSCommon", "ProtoAll"} {
		p := maps.Clone(base)
		p["proto_name"] = proto
		set("vast_cluster_metrics_ProtoMetrics_rd_md_iops", p, 80)
		set("vast_cluster_metrics_ProtoMetrics_wr_md_iops", p, 20)
		set("vast_cluster_metrics_ProtoMetrics_md_iops", p, 100)
		e.observe("vast_cluster_metrics_ProtoMetrics_read_latency", p, 800*seconds, 200*multiplier)
		e.observe("vast_cluster_metrics_ProtoMetrics_write_latency", p, 200*seconds, 400*multiplier)
	}
	e.observe("vast_view_metrics_ViewMetrics_read_md_latency", view, 80*seconds, 100*multiplier)
	e.observe("vast_view_metrics_ViewMetrics_write_md_latency", view, 20*seconds, 200*multiplier)
}

func (e *exporter) health(kind string, labels map[string]string, failed bool) {
	prefix := "vast_" + kind
	e.metrics.Set(prefix+"_active", labels, flag(!failed))
	e.metrics.Set(prefix+"_inactive", labels, 0)
	e.metrics.Set(prefix+"_failed", labels, flag(failed))
}

func (e *exporter) observe(prefix string, labels map[string]string, count, mean float64) {
	e.metrics.Add(prefix+"_count", labels, count)
	e.metrics.Add(prefix+"_sum", labels, count*mean)
}

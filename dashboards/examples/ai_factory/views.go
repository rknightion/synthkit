// SPDX-License-Identifier: AGPL-3.0-only

// Package aifactory builds operational views of the reference GPU estate.
package aifactory

import (
	"github.com/grafana/grafana-foundation-sdk/go/common"
	"github.com/grafana/grafana-foundation-sdk/go/dashboardv2"
	"github.com/grafana/grafana-foundation-sdk/go/timeseries"

	"github.com/rknightion/synthkit/dashboard"
)

// These substrate identities come from the reference blueprint. BCM uses
// hostname, Run:ai uses node, and the BMC appends -bmc to that same node.
const (
	node      = `{instance="head-a:8081",hostname=~"$platform-node-.*",hostname=~"$rack-node-.*",hostname=~"$node"}`
	card      = `{hostname=~"$node",gpu=~"$gpu"}`
	gateway   = `{cluster=~"$cluster",job="integrations/alloy"}`
	store     = `{cluster=~"$storage_cluster"}`
	base      = `{instance="head-a:8081",name="base",parameter="degraded"}`
	shelves   = `rf_summary_metrics_power{instance="head-a:8081",hostname=~"shelf-[1-6]"}`
	allocated = `runai_allocated_gpu_count_per_gpu{clusterId=~"$cluster",node=~"$node",gpu=~"$gpu"}`
	supply    = `redfish_health{host=~"$node-bmc",device_type="powersupply"}`
)

// Templates returns the nine linked views in investigation order.
func Templates() []dashboard.Template {
	return []dashboard.Template{
		view("overview", "Overview", "Compare compute availability, batch demand and delivery",
			chart("down", "Unavailable nodes", "short", "sum(devicestatus"+node+")", "down or drained"),
			chart("jobs", "Running Slurm jobs", "short", `slurm_jobs_running{instance="batch-a"}`, "{{instance}}"),
			chart("allocation", "Allocated serving GPUs", "short", "sum("+allocated+")", "allocated"),
			queue()),
		view("jobs", "Job correlation", "Compare serving demand and placement with batch activity and rack draw",
			chart("requested", "GPU requests by execution", "short", `runai_requested_gpus_per_workload{clusterId=~"$cluster",project=~"$project",workload_name=~"$job"}`, "{{project}} · {{workload_name}} · {{workload_id}}"),
			chart("held", "Allocated serving slots", "short", allocated, "{{node}} · GPU {{gpu}}"),
			chart("batch", "Running jobs across the batch scheduler", "short", `slurm_jobs_running{instance="batch-a"}`, "{{instance}}"),
			power()),
		view("gpu", "GPU detail", "HGX only · compare thermal throttling with demand",
			chart("temperature", "Core temperature", "celsius", "DCGM_FI_DEV_GPU_TEMP"+card, "{{hostname}} · GPU {{gpu}}"),
			chart("clock", "SM clock (MHz)", "short", "DCGM_FI_DEV_SM_CLOCK"+card, "{{hostname}} · GPU {{gpu}}"),
			chart("busy", "GPU utilisation", "percent", "DCGM_FI_DEV_GPU_UTIL"+card, "{{hostname}} · GPU {{gpu}}"),
			chart("power", "Board power", "watt", "DCGM_FI_DEV_POWER_USAGE"+card, "{{hostname}} · {{UUID}}")),
		view("node", "Node detail", "Check BCM state across pools and the HGX management controller",
			chart("state", "Down or drained (1)", "short", "devicestatus"+node, "{{hostname}}"),
			chart("alerts", "Active alerts", "short", "alertlevel"+node, "{{hostname}}"),
			chart("psu", "Power supply fault (1)", "short", supply, "{{host}} · {{device_name}}"),
			chart("inlet", "Inlet temperature", "celsius", `redfish_temperature{host=~"$node-bmc",type="Inlet"}`, "{{host}}")),
		view("storage", "Storage performance", "Compare five-minute metadata means with operation volume and node availability",
			latency("read", "Read"), latency("write", "Write"),
			chart("iops", "Metadata operations per second", "short", "vast_cluster_metrics_ProtoMetrics_md_iops"+store, "{{cluster}} · {{proto_name}}"),
			chart("cnodes", "Active client nodes", "short", "vast_cnode_active"+store, "{{cluster}} · {{hostname}}")),
		view("fabric", "Fabric", "Switch events and endpoint effects · shelf draw alone cannot identify congestion",
			chart("storage-nic", "Frontend storage NIC active (1)", "short", "vast_nic_active"+store, "{{hostname}} · {{display_name}}"),
			power(),
			logs("switches", "Switch sensors and link transitions", `{source_type="syslog",site=~"$site",device=~"$fabric-.*"}`),
		),
		view("nvl72", "NVL72 rack", "BCM base partition and the liquid-cooled rack",
			chart("domain", "Degraded NVLink domains", "short", "nmxm_domain_health_count"+base, "{{name}}"),
			chart("degraded", "GPUs in degraded domains", "short", "nmxm_gpu_health_count"+base, "{{name}}"),
			power(),
			chart("return", "Coolant return temperature", "celsius", `cduliquidreturntemperature{instance="head-a:8081",hostname="loop-a"}`, "{{hostname}}"),
			chart("leaks", "Devices reporting leaks", "short", `deviceswithleaks{instance="head-a:8081",name=~"$rack-a"}`, "{{name}}")),
		view("support", "Support evidence", "Match kernel Xid and management events to allocation loss or a power fault",
			chart("held", "Allocated serving slots", "short", allocated, "{{node}} · GPU {{gpu}}"),
			chart("psu", "Power supply fault (1)", "short", supply, "{{host}} · {{device_name}}"),
			logs("kernel", "Kernel journal including GPU identity and Xid", `{source="journal",cluster=~"$cluster",instance=~"$node",unit="kernel"}`),
			logs("bmc", "Management events on fault onset", `{source_type="idrac",site=~"$site",device=~"$node-bmc"}`)),
		view("pipeline", "Observability pipeline", "Follow metric batches through each gateway member",
			queue(),
			chart("capacity", "Metric queue capacity", "short", `otelcol_exporter_queue_capacity{cluster=~"$cluster",job="integrations/alloy",data_type="metrics"}`, "{{instance}}"),
			chart("failed", "Failed metric points per second", "short", "rate(otelcol_exporter_send_failed_metric_points_total"+gateway+"[5m])", "{{instance}}"),
			chart("sent", "Sent metric points per second", "short", "rate(otelcol_exporter_sent_metric_points_total"+gateway+"[5m])", "{{instance}}")),
	}
}

func queue() dashboard.PanelSpec {
	return chart("queue", "Queued metric batches", "short", `otelcol_exporter_queue_size{cluster=~"$cluster",job="integrations/alloy",data_type="metrics"}`, "{{instance}}")
}

func power() dashboard.PanelSpec {
	return chart("shelves", "NVL72 shelf power", "watt", shelves, "{{hostname}}")
}

func latency(op, label string) dashboard.PanelSpec {
	prefix := "vast_view_metrics_ViewMetrics_" + op + "_md_latency"
	return chart(op, label+" metadata latency (raw units)", "short",
		"rate("+prefix+"_sum"+store+"[5m]) / rate("+prefix+"_count"+store+"[5m])", "{{cluster}} · {{path}}")
}

func chart(id, title, unit, expr, legend string) dashboard.PanelSpec {
	p := dashboard.TimeseriesPanel(title, unit, dashboard.PromTarget(expr, legend)).
		Visualization(timeseries.NewVisualizationV2Builder().Unit(unit).
			Legend(common.NewVizLegendOptionsBuilder().ShowLegend(true)))
	return dashboard.PanelSpec{ID: id, Panel: p}
}

func logs(id, title, expr string) dashboard.PanelSpec {
	return dashboard.PanelSpec{ID: id, Panel: dashboard.LogsPanel(title, dashboard.LokiTarget(expr, ""))}
}

func view(id, title, section string, panels ...dashboard.PanelSpec) dashboard.Template {
	return func(m *dashboard.Manifest) (dashboard.Dashboard, error) {
		d, err := dashboard.NewDashboard(m.Blueprint+"-"+id, "AI Factory · "+title)
		if err != nil {
			return dashboard.Dashboard{}, err
		}
		tags := []string{m.Blueprint + "-operations"}
		d.Builder.Tags(tags)
		dashboard.WithNavLinks(&d, dashboardv2.NewDashboardLinkBuilder().
			Title("AI Factory").Type(dashboardv2.DashboardLinkTypeDashboards).
			Tags(tags).AsDropdown(true).KeepTime(true).IncludeVars(true))
		variables(&d)
		var cells []dashboard.Cell
		for i, p := range panels {
			dashboard.AddPanel(&d, p.ID, p.Panel)
			cell := dashboard.Half(p.ID)
			if len(panels)%2 == 1 && i == len(panels)-1 {
				cell = dashboard.Full(p.ID)
			}
			cells = append(cells, cell)
		}
		dashboard.WithRows(&d, dashboard.Section(section, cells...))
		return d, nil
	}
}

func variables(d *dashboard.Dashboard) {
	title, value := "All", "$__all"
	all := dashboardv2.VariableOption{Text: dashboardv2.StringOrArrayOfString{String: &title}, Value: dashboardv2.StringOrArrayOfString{String: &value}}
	custom := func(name, label, values string) {
		d.Builder.CustomVariable(dashboardv2.NewCustomVariableBuilder(name).Label(label).
			Query(values).Multi(true).IncludeAll(true).Current(all))
	}
	fromLabel := func(name, label, query string) {
		d.Builder.QueryVariable(dashboard.LabelValuesVar(name, label, query).AllValue("").Current(all))
	}
	custom("site", "Site", "site-a")
	custom("cluster", "Kubernetes cluster", "compute-user,ai-factory-pilot")
	custom("platform", "Node platform", "HGX : hgx,NVL72 : nvl,PCIe : pcie")
	custom("rack", "Rack", "nvl-a : nvl,hgx-a : hgx,pcie-a : pcie")
	fromLabel("node", "Node", `label_values(devicestatus{instance="head-a:8081",hostname=~"$platform-node-.*",hostname=~"$rack-node-.*"}, hostname)`)
	fromLabel("gpu", "GPU slot", `label_values(runai_allocated_gpu_count_per_gpu{clusterId="compute-user"}, gpu)`)
	fromLabel("project", "Run:ai project", `label_values(runai_project_guaranteed_gpus{clusterId="compute-user"}, project)`)
	fromLabel("job", "Run:ai workload", `label_values(runai_requested_gpus_per_workload{clusterId="compute-user",project=~"$project"}, workload_name)`)
	custom("fabric", "Switch fabric", "frontend-a : frontend,backend-a : backend")
	custom("storage_cluster", "Storage cluster", "storage-a")
}

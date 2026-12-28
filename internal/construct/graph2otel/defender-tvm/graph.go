// SPDX-License-Identifier: AGPL-3.0-only

package defendertvm

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func (e *estate) exposureGraph(t *common.Tick) {
	counts := map[string]int{}
	addNode := func(label, name, id, kind string, categories []string, fields attrs) string {
		digest := e.digest("node:"+label, id)
		counts[label]++
		nodeID := fmt.Sprintf("%x", digest[:16])
		fields["node_id"], fields["node_label"], fields["node_name"] = nodeID, label, name
		// The exporter joins list attributes with "," on the wire.
		fields["entity_ids"], fields["entity_id_types"], fields["categories"] = id, kind, strings.Join(categories, ",")
		logTwin(t, "defender.exposure_graph_node", fmt.Sprintf("exposure graph node %q (%s)", name, label), fields, otlp.SeverityInfo)
		return nodeID
	}
	for _, d := range e.devices {
		// The pinned device node sample has no raw osVersion. Keep the hunting build on software records.
		fields := attrs{
			"device_name": d.name, "device_type": "Workstation", "device_subtype": "Workstation", "device_category": "Endpoint",
			"os_platform": d.os, "os_platform_friendly_name": d.os, "os_version_friendly_name": "24H2",
			"onboarding_status": "Onboarded", "sensor_health_state": "Active",
			"first_seen": e.daysAgo(365), "last_seen": e.daysAgo(0), "vendor": vendor,
		}
		if d.aadID != "" {
			fields["aad_device_id"] = d.aadID
		}
		addNode("device", d.name, d.inventoryID, "DeviceInventoryId", []string{"compute", "device", "physical_device"}, fields)
	}
	const edgeLabel = "can authenticate as"
	const sourceLabel = "Microsoft Entra OAuth App"
	const targetLabel = "serviceprincipal"
	for _, a := range e.apps {
		categories := []string{"application_identity", "identities", "identity"}
		target := addNode(targetLabel, a.principalName, e.aadObjectID(a.principal), "AadObjectId", categories, attrs{
			"account_display_name": a.principalName, "account_enabled": "true", "app_id": a.id, "service_principal_type": "Application", "app_owner_organization_id": a.owner,
		})
		source := addNode(sourceLabel, a.name, a.id, "AadApplicationId", categories, attrs{
			"app_owner_organization_id": a.owner, "publisher_domain": e.world.Domain,
		})
		// The pinned sample links a logical application to its own principal.
		digest := e.digest("edge", source+target)
		logTwin(t, "defender.exposure_graph_edge", fmt.Sprintf("exposure graph edge %q: %s (%s) -> %s (%s)", edgeLabel, a.name, sourceLabel, a.principalName, targetLabel), attrs{
			"edge_id": fmt.Sprintf("%s_%X", e.world.TenantID, digest[:16]), "edge_label": edgeLabel,
			"source_node_id": source, "source_node_label": sourceLabel, "source_node_name": a.name,
			"target_node_id": target, "target_node_label": targetLabel, "target_node_name": a.principalName,
		}, otlp.SeverityInfo)
	}
	if len(counts) == 0 {
		return
	}
	t.HuntQuery("eg_node_twin_all")
	if len(e.apps) > 0 {
		t.HuntQuery("eg_edge_twin_all")
		gauge(t, "defender.exposure_graph.edges", "{edge}", "ExposureGraphEdges rows (pruned of bulk-inventory node labels), by edge label and whether the label was twinned.", []otlp.NumberPoint{point(attrs{"edge_label": edgeLabel, "twinned": "true"}, float64(len(e.apps)))})
	}
	// All selected cohorts are below the pinned 10,000 rows per label cutoff.
	gauge(t, "defender.exposure_graph.excluded_labels", "{label}", "Node and edge labels excluded from twinning as bulk inventory (population over the twin threshold), by entity type.", []otlp.NumberPoint{
		point(attrs{"entity_type": "node"}, 0), point(attrs{"entity_type": "edge"}, 0),
	})
	var nodes []otlp.NumberPoint
	t.Rows(len(counts))
	if len(e.apps) > 0 {
		t.Rows(1)
	}
	for _, label := range slices.Sorted(maps.Keys(counts)) {
		nodes = append(nodes, point(attrs{"node_label": label, "twinned": "true"}, float64(counts[label])))
	}
	gauge(t, "defender.exposure_graph.nodes", "{node}", "ExposureGraphNodes rows, by node label and whether the label was twinned.", nodes)
}

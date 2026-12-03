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
	addNode := func(label, name, id, kind string, categories []string, fields attrs) {
		digest := e.digest("node:"+label, id)
		counts[label]++
		fields["node_id"], fields["node_label"], fields["node_name"] = fmt.Sprintf("%x", digest[:16]), label, name
		// The exporter joins list attributes with "," on the wire.
		fields["entity_ids"], fields["entity_id_types"], fields["categories"] = id, kind, strings.Join(categories, ",")
		logTwin(t, "defender.exposure_graph_node", fmt.Sprintf("exposure graph node %q (%s)", name, label), fields, otlp.SeverityInfo)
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
	for _, a := range e.apps {
		categories := []string{"application_identity", "identities", "identity"}
		addNode("serviceprincipal", a.principalName, e.aadObjectID(a.principal), "AadObjectId", categories, attrs{
			"account_display_name": a.principalName, "account_enabled": "true", "app_id": a.id, "service_principal_type": "Application", "app_owner_organization_id": a.owner,
		})
		addNode("Microsoft Entra OAuth App", a.name, a.id, "AadApplicationId", categories, attrs{
			"app_owner_organization_id": a.owner, "publisher_domain": e.world.Domain,
		})
	}
	// All selected cohorts are below the pinned 10,000 rows per label cutoff.
	var nodes []otlp.NumberPoint
	for _, label := range slices.Sorted(maps.Keys(counts)) {
		nodes = append(nodes, point(attrs{"node_label": label, "twinned": "true"}, float64(counts[label])))
	}
	gauge(t, "defender.exposure_graph.nodes", "{node}", "ExposureGraphNodes rows, by node label and whether the label was twinned.", nodes)
}

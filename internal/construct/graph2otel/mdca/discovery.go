// SPDX-License-Identifier: AGPL-3.0-only

package mdca

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const maxDomains = 50 // graph2otel clouddiscovery twin cap; domain_count stays uncapped.

type aggregate struct {
	transactions int
	lastSeen     time.Time
}

func (e *estate) emitDiscovery(tick *common.Tick, poll time.Time) {
	var totals [len(catalogue)]aggregate
	for slot := max(e.created.Unix(), poll.Add(-30*day).Unix()); slot < poll.Unix(); slot += 3600 {
		at := time.Unix(slot, 0).UTC()
		if e.batch(at).failed {
			continue
		}
		active := e.staffed(at)
		for i, a := range catalogue {
			if tx := a.transactions(active); tx > 0 {
				totals[i].transactions += tx
				totals[i].lastSeen = at
			}
		}
	}

	categories, risks := map[string]int{}, map[string]int{}
	apps := 0
	for i, total := range totals {
		if total.transactions == 0 {
			continue
		}
		apps++
		a := catalogue[i]
		categories[a.category]++
		if a.risk > 0 {
			risks[riskBand(a.risk)]++
		}
	}

	tick.Source(discoveryCollector)
	tick.Rows(1 + apps)
	files := int(poll.Sub(e.created) / hour)
	tick.Emitter.Log(common.TransportGraph, otlp.LogRecord{
		EventName: "mdca.discovery_stream", Severity: otlp.SeverityInfo,
		Body: fmt.Sprintf("Cloud Discovery upload stream %s (%s): %d apps discovered", e.streamID, streamName, apps),
		Attrs: map[string]any{
			"id": e.streamID, "display_name": streamName,
			"created_date_time":            e.created.Format(time.RFC3339),
			"last_modified_date_time":      e.created.Format(time.RFC3339),
			"last_data_received_date_time": e.batch(poll.Add(-hour)).uploaded.UTC().Format(time.RFC3339),
			"supported_entity_types":       "userName,ipAddress,machineName",
			"supported_traffic_types":      "downloadedBytes,uploadedBytes",
			"anonymize_machine_data":       "true",
			"anonymize_user_data":          "true",
			"is_snapshot_report":           "false",
			"log_file_count":               float64(files),
			"apps_discovered":              float64(apps),
			"apps_truncated":               "false",
		},
	})
	for i, total := range totals {
		if total.transactions > 0 {
			e.emitApp(tick, catalogue[i], total)
		}
	}
	counts(tick, "mdca.cloud_discovery.apps", "{app}", "category", categories)
	counts(tick, "mdca.cloud_discovery.apps.by_risk", "{app}", "risk_band", risks)
	gauge(tick, "mdca.cloud_discovery.streams", "{stream}", point(tick.Now, "is_snapshot_report", "false", 1))
	gauge(tick, "mdca.cloud_discovery.log_files.total", "{file}", point(tick.Now, "", "", files))
	// The modelled feed is well below the source's 500-app cap per stream.
	gauge(tick, "mdca.cloud_discovery.apps_truncated", "{stream}", point(tick.Now, "", "", 0))
}

func (e *estate) emitApp(tick *common.Tick, a app, total aggregate) {
	id := "discovered-" + a.key
	users := e.users / a.divisor // The same fictional cohort uses each service across polls.
	attrs := map[string]any{
		"id": id, "display_name": a.name, "category": a.category,
		"stream_id": e.streamID, "stream_display_name": streamName,
		"user_count": float64(users), "ip_address_count": float64(max(1, users/5)), // shared gateway addresses
		"transactions_count": float64(total.transactions),
		// Requests resemble web/API calls (small uploads and larger responses).
		"upload_bytes":        float64(total.transactions) * 3072,
		"download_bytes":      float64(total.transactions) * 24576,
		"last_seen_date_time": total.lastSeen.Truncate(day).Format(time.RFC3339),
		"domains_truncated":   strconv.FormatBool(a.domains > maxDomains),
	}
	if a.risk > 0 {
		attrs["risk_score"] = float64(a.risk)
		attrs["risk_band"] = riskBand(a.risk)
	}
	if a.tag != "" {
		attrs["tags"] = a.tag
	}
	if a.domains > 0 {
		domains := make([]string, min(a.domains, maxDomains))
		for i := range domains {
			domains[i] = fmt.Sprintf("edge-%d.%s.example", i+1, a.key)
		}
		attrs["domains"] = strings.Join(domains, ",")
		attrs["domain_count"] = float64(a.domains)
	}
	tick.Emitter.Log(common.TransportGraph, otlp.LogRecord{
		EventName: "mdca.discovered_app", Severity: otlp.SeverityInfo,
		Body:  fmt.Sprintf("Cloud Discovery app %s (%s): category=%s", id, a.name, a.category),
		Attrs: attrs,
	})
}

func counts(tick *common.Tick, name, unit, key string, values map[string]int) {
	if len(values) == 0 {
		return
	}
	points := make([]otlp.NumberPoint, 0, len(values))
	for _, label := range slices.Sorted(maps.Keys(values)) {
		points = append(points, point(tick.Now, key, label, values[label]))
	}
	gauge(tick, name, unit, points...)
}

func riskBand(score int) string {
	switch {
	case score <= 3:
		return "low"
	case score <= 6:
		return "medium"
	case score <= 8:
		return "high"
	default:
		return "critical"
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package bcm

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"maps"
	"slices"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	"github.com/rknightion/synthkit/internal/sink/loki"
)

// Forwarding is independent of the CMDaemon scrape. Only complete NVL72
// racks have NetQ coverage. A partition fault alone says nothing about
// the whole domain's link errors.
func (e *exporter) writeAlerts(ctx context.Context, now time.Time, logs core.LogWriter, active func(string, string) bool) error {
	var streams []loki.Stream
	add := func(name, group, severity, target string, leak bool) error {
		labels := map[string]string{"alertname": name, "job": group, "severity": severity, "instance": target}
		annotations := map[string]string{}
		if leak {
			labels["sensor"] = "LeakageDetectors"
			annotations["event_type"] = "Alert"
			annotations["message"] = "Leak detected at cooling manifold"
		}
		body, err := webhook(now, labels, annotations)
		if err != nil {
			return err
		}
		streams = append(streams, loki.Stream{
			Labels: map[string]string{"job": group, "instance": e.instance},
			Lines:  []loki.Line{{T: now, Body: string(body)}},
		})
		return nil
	}
	for _, rack := range e.racks {
		domain, ok := e.domains[rack.DomainKey]
		if !ok {
			continue
		}
		if rack.Cooling == "liquid" && active("gpu_leak_detected", rack.Key) {
			if err := add("RedfishEventNotification", "webhook-gateway", "critical", rack.Key, true); err != nil {
				return err
			}
		}
		if active("gpu_nvlink_degraded", domain.Key) {
			if err := add("PortDegradationLinkErrors", "port_metrics_deviation", "warning", domain.Key, false); err != nil {
				return err
			}
		}
	}
	if len(streams) == 0 {
		return nil
	}
	return logs.Write(ctx, streams)
}

// One firing alert per group. Alertmanager v0.28.1 uses the Prometheus
// common v0.61.0 label set fingerprint (sorted FNV-1a with 0xff separators).
func webhook(now time.Time, labels, annotations map[string]string) ([]byte, error) {
	h := fnv.New64a()
	for _, k := range slices.Sorted(maps.Keys(labels)) {
		_, _ = fmt.Fprintf(h, "%s\xff%s\xff", k, labels[k])
	}
	name, target := labels["alertname"], labels["instance"]
	return json.Marshal(map[string]any{
		"version": "4", "truncatedAlerts": 0,
		"groupKey":    fmt.Sprintf(`{}:{alertname=%q, instance=%q}`, name, target),
		"groupLabels": map[string]string{"alertname": name, "instance": target},
		"receiver":    labels["job"], "externalURL": "", "status": "firing",
		"commonLabels": labels, "commonAnnotations": annotations,
		"alerts": []map[string]any{{
			"status": "firing", "labels": labels, "annotations": annotations,
			"startsAt": now.UTC(), "endsAt": time.Time{}, "generatorURL": "",
			"fingerprint": fmt.Sprintf("%016x", h.Sum64()),
		}},
	})
}

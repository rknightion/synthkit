// SPDX-License-Identifier: AGPL-3.0-only

package exchangeconfig

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type attrs = map[string]any

// ProjectInventory projects a known synthetic tenant inventory at tick.Now.
// It does not select, schedule or register collectors, and performs no mailbox
// operations. A resolved world with no users is a known empty mailbox census.
func ProjectInventory(tick *common.Tick) {
	ProjectInventoryWithFacts(tick, InventoryFacts{})
}

type snapshot struct {
	*common.Tick
	facts InventoryFacts
}

type gaugeDescriptor struct{ name, unit, description string }

// inventoryGauges projects standing values once from the immutable tenant
// world. It reads no source history, tick or poll outcome.
func inventoryGauges(world *common.World) []otlp.Metric {
	var metrics gaugeSet
	add := metrics.add
	add(acceptedDomains, pt(1, attrs{"domain_type": domainType, "is_default_domain": truth(isDefault)}))
	add(dkimSigning, pt(1, attrs{"enabled": dkimEnabled, "status": dkimStatus}))
	add(auditConfigEnabled, pt(bit(unifiedAuditEnabled), attrs{"setting": "unified_audit_log_ingestion"}),
		pt(bit(adminAuditEnabled), attrs{"setting": "admin_audit_log"}))

	counts, noTLS := buckets("direction", "enabled"), buckets("direction")
	for _, connector := range connectors {
		counts.add(0, connector.direction, "true")
		counts.add(0, connector.direction, "false")
		counts.add(1, connector.direction, truth(connector.enabled))
		noTLS.add(0, connector.direction)
	}
	add(connectorCounts, counts.points()...)
	add(connectorsWithoutTLS, noTLS.points()...)

	var settings []otlp.NumberPoint
	for _, entry := range orgSettings {
		settings = append(settings, pt(bit(entry.value == "true"), attrs{"setting": entry.key}))
	}
	add(orgSetting, settings...)
	census, flags := mailboxGauges(world)
	add(mailboxCounts, census...)
	add(mailboxSetting, flags...)
	return metrics
}

func observeInventory(tick *common.Tick, metrics []otlp.Metric) {
	for _, metric := range metrics {
		metric.Numbers = slices.Clone(metric.Numbers)
		for i := range metric.Numbers {
			metric.Numbers[i].Time = tick.Now
		}
		tick.Emitter.Metric(metric)
	}
}

func (s snapshot) exo(event string, severity otlp.Severity, a attrs, body string, args ...any) {
	// A snapshot has no source event time. The shared emitter sets collection time.
	s.Emitter.Log(common.TransportExchangeOnline, otlp.LogRecord{EventName: event, Severity: severity, Attrs: a, Body: fmt.Sprintf(body, args...)})
}

func pt(n int, a attrs) otlp.NumberPoint { return otlp.NumberPoint{Value: float64(n), Attrs: a} }
func truth(b bool) string                { return strconv.FormatBool(b) }
func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// countBy collects a bounded string label tuple. Callers seed zero only for
// dimensions the pinned collector explicitly preallocates.
type countBy struct {
	keys   []string
	values map[[3]string]int
}

func buckets(keys ...string) countBy { return countBy{keys, make(map[[3]string]int)} }
func (b countBy) add(n int, values ...string) {
	var k [3]string
	copy(k[:], values)
	b.values[k] += n
}
func (b countBy) points() []otlp.NumberPoint {
	order := slices.SortedFunc(maps.Keys(b.values), func(a, z [3]string) int { return slices.Compare(a[:], z[:]) })
	pts := make([]otlp.NumberPoint, 0, len(order))
	for _, k := range order {
		a := make(attrs, len(b.keys))
		for i, label := range b.keys {
			a[label] = k[i]
		}
		pts = append(pts, pt(b.values[k], a))
	}
	return pts
}

// Object GUIDs identify synthetic inventory, not events. Directory object IDs
// already come from the shared World and must not be minted here.
func (s snapshot) guid(kind, key string) string {
	return inventoryGUID(s.World.TenantID, kind, key)
}

func inventoryGUID(tenant, kind, key string) string {
	h := sha256.Sum256([]byte(tenant + "/exchange/" + kind + "/" + key))
	h[6] = 0x80 | (h[6] & 0x0f)
	h[8] = 0x80 | (h[8] & 0x3f)
	return fmt.Sprintf("%x-%x-%x-%x-%x", h[:4], h[4:6], h[6:8], h[8:10], h[10:16])
}

func (s snapshot) distinguishedName(name string) string {
	return "CN=" + name + ",DC=" + strings.ReplaceAll(s.World.Domain, ".", ",DC=")
}

type gaugeSet []otlp.Metric

func (metrics *gaugeSet) add(d gaugeDescriptor, pts ...otlp.NumberPoint) {
	if len(pts) != 0 {
		*metrics = append(*metrics, otlp.Metric{Name: d.name, Unit: d.unit, Description: d.description, Kind: otlp.MetricGauge, Numbers: pts})
	}
}

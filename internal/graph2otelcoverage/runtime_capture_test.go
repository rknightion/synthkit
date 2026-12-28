// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const exporterScope = "github.com/rknightion/graph2otel"

// Summaries retain the collected envelope, count and time bounds by distinct shape.
// They deliberately omit individual identities and sample values from the test log.
type captureShape struct {
	Signal, Kind, Unit, Domain, Scope string
	TimeBasis                         string `json:"time_basis,omitempty"`
	ResourceKeys, AttributeKeys       []string
	N                                 int
	First, Last                       time.Time
}

func sameAttributeKeys(keys []string, attrs map[string]any) bool {
	if len(keys) != len(attrs) {
		return false
	}
	for _, k := range keys {
		if _, ok := attrs[k]; !ok {
			return false
		}
	}
	return true
}

type capture struct {
	observation
	shapes map[string]captureShape
}

// Whole-signal removals start from one validated tenant. Each sample contributes
// only to its own signal and the series projected from it. Clone the indexes
// before deleting those entries, leaving all other rows and the baseline intact.
func (out capture) withoutInstrument(c catalogue, name string) capture {
	out.catalogue.metrics = maps.Clone(out.catalogue.metrics)
	delete(out.catalogue.metrics, name)
	out.exponential = maps.Clone(out.exponential)
	delete(out.exponential, name)
	out.points = maps.Clone(out.points)
	for series, spec := range c.prom {
		if spec.name == name {
			delete(out.points, series)
		}
	}
	if name == "m365.teams_usage.names_concealed" {
		out.concealment = [2][]map[string]string{}
	}
	out.shapes = maps.Clone(out.shapes)
	maps.DeleteFunc(out.shapes, func(_ string, shape captureShape) bool {
		return shape.Kind != "log" && shape.Signal == name
	})
	return out
}

func (out capture) withoutEvents(names ...string) capture {
	out.catalogue.logs = maps.Clone(out.catalogue.logs)
	out.records = maps.Clone(out.records)
	for _, name := range names {
		delete(out.catalogue.logs, name)
		delete(out.records, name)
	}
	out.shapes = maps.Clone(out.shapes)
	maps.DeleteFunc(out.shapes, func(_ string, shape captureShape) bool {
		return shape.Kind == "log" && slices.Contains(names, shape.Signal)
	})
	return out
}

// Voice removal controls re-normalise their changed native
// frames and use the unchanged observation of the other type from the same
// fixture. These helpers share read-only witness rows, never another tenant.
func (out *capture) reuseMetricWitness(original capture) {
	out.exponential = original.exponential
	out.catalogue.metrics, out.points, out.concealment = original.catalogue.metrics, original.points, original.concealment
}

func (out *capture) reuseLogWitness(original capture) {
	out.catalogue.logs, out.records = original.catalogue.logs, original.records
}

func observed(c catalogue, tenant string, metrics []otlp.MetricResource, logs []otlp.LogResource) (capture, error) {
	out := capture{
		observation: observation{
			catalogue:   inventory{metrics: map[string][]metricSample{}, logs: map[string][]logSample{}},
			exponential: map[string][]map[string]string{},
			points:      map[string][]map[string]string{}, records: map[string][]logRow{},
		},
		shapes: map[string]captureShape{},
	}
	// Selectors test existence and pickers collect sets. Index complete rows
	// as they arrive so duplicate exports never accumulate in memory. The
	// reusable projection belongs to this capture and only unique rows escape.
	seen := make(map[string]map[string]bool)
	var key []byte
	var labelKeys []string
	addPoint := func(name string, row map[string]string) {
		if seen[name] == nil {
			seen[name] = make(map[string]bool)
		}
		key = key[:0]
		labelKeys = slices.AppendSeq(labelKeys[:0], maps.Keys(row))
		slices.Sort(labelKeys)
		for _, k := range labelKeys {
			key = binary.AppendUvarint(key, uint64(len(k)))
			key = append(key, k...)
			key = binary.AppendUvarint(key, uint64(len(row[k])))
			key = append(key, row[k]...)
		}
		if !seen[name][string(key)] {
			seen[name][string(key)] = true
			out.points[name] = append(out.points[name], maps.Clone(row))
		}
	}
	labels := make(map[string]string)
	projector := make(labelProjector)
	series := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(c.prom)) {
		inst := c.prom[name].name
		series[inst] = append(series[inst], name)
	}
	// Most instruments repeat the same shape at every tick. Reuse the sorted
	// keys only after checking the entire envelope and every attribute name.
	lastShape := make(map[string]string)
	recordShape := func(name, kind, unit, domain, scope, clock string, rkeys []string, attrs map[string]any, ts time.Time) []string {
		key := lastShape[name]
		shape := out.shapes[key]
		keys := shape.AttributeKeys
		if shape.N == 0 || shape.Signal != name || shape.Kind != kind || shape.Unit != unit || shape.Domain != domain || shape.Scope != scope || shape.TimeBasis != clock ||
			!slices.Equal(rkeys, shape.ResourceKeys) || !sameAttributeKeys(keys, attrs) {
			keys = slices.Sorted(maps.Keys(attrs))
			key = strings.Join([]string{name, kind, unit, domain, scope, clock, strings.Join(rkeys, ","), strings.Join(keys, ",")}, "\x00")
			lastShape[name] = key
			shape = out.shapes[key]
			if shape.N == 0 {
				shape = captureShape{Signal: name, Kind: kind, Unit: unit, Domain: domain, Scope: scope, TimeBasis: clock, ResourceKeys: rkeys, AttributeKeys: keys, First: ts, Last: ts}
			}
		}
		shape.N++
		if ts.Before(shape.First) {
			shape.First = ts
		}
		if ts.After(shape.Last) {
			shape.Last = ts
		}
		out.shapes[key] = shape
		return keys
	}
	for _, res := range metrics {
		if err := validEnvelope(res.Attrs, res.Scope.Name, false); err != nil {
			return capture{}, err
		}
		rkeys := slices.Sorted(maps.Keys(res.Attrs))
		for _, metric := range res.Metrics {
			kind, err := metricKind(metric)
			if err != nil {
				return capture{}, err
			}
			if graphActivityExponential(metric.Name) && kind != exponentialHistogramKind {
				return capture{}, fmt.Errorf("%s: wrong histogram kind: got %s, want %s", metric.Name, kind, exponentialHistogramKind)
			}
			add := func(attrs map[string]any, ts time.Time, value float64, bounds []float64) error {
				if ts.IsZero() || metric.Name == "" {
					return fmt.Errorf("unnamed or untimed metric sample")
				}
				spec, known := c.metrics[metric.Name]
				expectedTenant := tenant
				// The pinned catalogue distinguishes process instruments by absence of tenant_id.
				if known && spec.domain == "graph2otel" && !slices.Contains(spec.keys, "tenant_id") {
					expectedTenant = ""
				}
				if err := checkTenant(attrs, expectedTenant); err != nil {
					return fmt.Errorf("metric %s: %w", metric.Name, err)
				}
				keys := recordShape(metric.Name, kind, metric.Unit, "", res.Scope.Name, "", rkeys, attrs, ts)
				// Catalogue checks read only kind, unit and the union of keys.
				// Keep changes in any of those, with all counts and clocks above.
				rows := out.catalogue.metrics[metric.Name]
				if n := len(rows); n == 0 || rows[n-1].kind != kind || rows[n-1].unit != metric.Unit || !slices.Equal(rows[n-1].keys, keys) {
					out.catalogue.metrics[metric.Name] = append(rows, metricSample{kind: kind, unit: metric.Unit, keys: keys})
				}
				// No dashboard series, classic or native, is implied by this OTLP shape.
				if kind == exponentialHistogramKind || !known || kind != spec.kind || metric.Unit != spec.unit {
					return nil
				}
				clear(labels)
				if err := projector.project(attrs, keys, labels); err != nil {
					return fmt.Errorf("%s: %w", metric.Name, err)
				}
				// Only the sourced resource service name is projected; arbitrary attributes
				// from elsewhere cannot backfill missing point labels.
				if _, exists := labels["service_name"]; exists {
					return fmt.Errorf("%s: conflicting metric service label", metric.Name)
				}
				labels["service_name"] = "graph2otel"
				if metric.Name == "m365.teams_usage.names_concealed" && (value == 0 || value == 1) {
					out.concealment[int(value)] = append(out.concealment[int(value)], maps.Clone(labels))
				}
				for _, name := range series[metric.Name] {
					if kind == "histogram" && strings.HasSuffix(name, "_bucket") {
						if _, exists := labels["le"]; exists {
							return fmt.Errorf("%s: conflicting bucket label", metric.Name)
						}
						for _, b := range bounds {
							if math.IsNaN(b) || math.IsInf(b, 0) {
								return fmt.Errorf("%s: invalid histogram bound", metric.Name)
							}
							labels["le"] = strconv.FormatFloat(b, 'g', -1, 64)
							addPoint(name, labels)
						}
						labels["le"] = "+Inf"
						addPoint(name, labels)
						delete(labels, "le")
					} else {
						addPoint(name, labels)
					}
				}
				return nil
			}
			switch kind {
			case exponentialHistogramKind:
				if len(metric.Histograms) != 0 || len(metric.Numbers) != 0 || len(metric.Summaries) != 0 {
					return capture{}, fmt.Errorf("%s: malformed exponential histogram with mixed point kinds", metric.Name)
				}
				for _, p := range metric.ExpHistograms {
					if err := validateExponentialPoint(p); err != nil {
						return capture{}, fmt.Errorf("%s: %w", metric.Name, err)
					}
					if spec, ok := c.metrics[metric.Name]; ok && metric.Unit == spec.unit && spec.kind == "histogram" && p.Count > 0 {
						labels := make(map[string]string)
						if err := projector.project(p.Attrs, slices.Sorted(maps.Keys(p.Attrs)), labels); err != nil {
							return capture{}, err
						}
						out.exponential[metric.Name] = append(out.exponential[metric.Name], labels)
					}
					if err := add(p.Attrs, p.Time, 0, nil); err != nil {
						return capture{}, err
					}
				}
			case "histogram":
				for _, p := range metric.Histograms {
					var count uint64
					for _, n := range p.BucketCounts {
						count += n
					}
					if len(p.BucketCounts) != len(p.Bounds)+1 || count != p.Count || !slices.IsSorted(p.Bounds) {
						return capture{}, fmt.Errorf("%s: invalid histogram buckets", metric.Name)
					}
					if err := add(p.Attrs, p.Time, 0, p.Bounds); err != nil {
						return capture{}, err
					}
				}
			default:
				for _, p := range metric.Numbers {
					if err := add(p.Attrs, p.Time, p.Value, nil); err != nil {
						return capture{}, err
					}
				}
			}
		}
	}
	for _, res := range logs {
		if err := validEnvelope(res.Attrs, res.Scope.Name, true); err != nil {
			return capture{}, err
		}
		domain := res.Attrs["graph2otel.event_domain"].(string)
		indexed := map[string]string{"service_name": "graph2otel", "graph2otel_event_domain": domain}
		rkeys := slices.Sorted(maps.Keys(res.Attrs))
		for _, record := range res.Records {
			name := record.EventName
			prefix, _, ok := strings.Cut(name, ".")
			if !ok || prefix != domain {
				return capture{}, fmt.Errorf("log %q: wrong resource domain", name)
			}
			at, clock, err := logObservationTime(record)
			if err != nil {
				return capture{}, fmt.Errorf("log %q: %w", name, err)
			}
			if err := checkTenant(record.Attrs, tenant); err != nil {
				return capture{}, fmt.Errorf("log %s: %w", name, err)
			}
			if transport, _ := record.Attrs["ingest_transport"].(string); name != "graph2otel.startup" && transport == "" {
				return capture{}, fmt.Errorf("log %s: missing transport", name)
			}
			if err := checkVoiceLogClock(record); err != nil {
				return capture{}, fmt.Errorf("log %q: %w", name, err)
			}
			keys := recordShape(name, "log", "", domain, res.Scope.Name, clock, rkeys, record.Attrs, at)
			out.catalogue.logs[name] = append(out.catalogue.logs[name], logSample{domain: domain, keys: keys})
			metadata := make(map[string]string, len(record.Attrs)+1)
			if err := projector.project(record.Attrs, keys, metadata); err != nil {
				return capture{}, fmt.Errorf("log %s: %w", name, err)
			}
			for _, label := range []string{"service_name", "graph2otel_event_domain", "event_name"} {
				if _, exists := metadata[label]; exists {
					return capture{}, fmt.Errorf("log %s: conflicting record attribute %s", name, label)
				}
			}
			metadata["event_name"] = name
			out.records[name] = append(out.records[name], logRow{indexed: indexed, metadata: metadata})
		}
	}
	return out, nil
}

func validateExponentialPoint(p otlp.ExponentialHistogramPoint) error {
	// graph2otel 752c2ae provider.go pins MaxScale 20 and MaxSize 160;
	// its SDK's base-2 aggregator can downscale to -10.
	if p.Scale < -10 || p.Scale > 20 {
		return fmt.Errorf("unsupported exponential histogram scale %d", p.Scale)
	}
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	if !finite(p.Sum) || p.HasMinMax && (!finite(p.Min) || !finite(p.Max) || p.Min > p.Max) {
		return fmt.Errorf("invalid exponential histogram statistics")
	}
	if !finite(p.ZeroThreshold) || p.ZeroThreshold < 0 {
		return fmt.Errorf("invalid exponential histogram zero threshold")
	}
	if p.ZeroCount > p.Count {
		return fmt.Errorf("invalid exponential histogram bucket mass")
	}
	remaining := p.Count - p.ZeroCount
	for _, b := range [...]otlp.ExponentialBuckets{p.Positive, p.Negative} {
		if len(b.BucketCounts) > 160 || int64(b.Offset)+int64(len(b.BucketCounts))-1 > math.MaxInt32 {
			return fmt.Errorf("unsupported exponential histogram bucket range")
		}
		for _, n := range b.BucketCounts {
			// Subtract instead of summing so corrupt bucket counts cannot wrap.
			if n > remaining {
				return fmt.Errorf("invalid exponential histogram bucket mass")
			}
			remaining -= n
		}
	}
	if remaining != 0 {
		return fmt.Errorf("invalid exponential histogram bucket mass")
	}
	return nil
}

func logObservationTime(record otlp.LogRecord) (time.Time, string, error) {
	if record.ObservedTime.IsZero() {
		return time.Time{}, "", fmt.Errorf("missing collection timestamp")
	}
	collectionClock := voiceCollectionSnapshot(record.EventName)
	if entraSnapshot(record.EventName) {
		if record.Attrs["ingest_transport"] != "graph" {
			return time.Time{}, "", fmt.Errorf("Entra snapshot requires graph transport")
		}
		collectionClock = true
	}
	switch record.EventName {
	case "defender.exposure_graph_node", "defender.exposure_graph_edge", "defender.oauth_app", "defender.software", "defender.secure_config", "defender.vulnerability":
		// The pinned TVM mappers leave Event.Timestamp unset even for tables with scan dates.
		if record.Attrs["ingest_transport"] != "graph" {
			return time.Time{}, "", fmt.Errorf("TVM snapshot requires graph transport")
		}
		collectionClock = true
	case "intune.app_health", "intune.app_registration", "intune.autopilot.sync",
		"intune.cloud_pki_authority", "intune.cloud_pki_leaf_certificate", "intune.connector",
		"intune.device_app_health", "intune.device_battery_health", "intune.device_encryption",
		"intune.device_endpoint_analytics", "intune.device_hardware", "intune.device_malware_state",
		"intune.device_resource_performance", "intune.device_startup_process", "intune.device_work_from_anywhere",
		"intune.remediation_run_states", "intune.role_assignment", "intune.role_definition",
		"intune.windows_update_deployment", "intune.windows_update_policy":
		// At graph2otel 752c2ae these Graph state twins leave Event.Timestamp
		// unset. Endpoint Analytics boots instead use their parsed startTime.
		if record.Attrs["ingest_transport"] != "graph" {
			return time.Time{}, "", fmt.Errorf("Intune snapshot requires graph transport")
		}
		collectionClock = true
	case "intune.app_install_status", "intune.autopilot_deployment", "intune.autopilot_deployment_apps",
		"intune.autopilot_deployment_scripts", "intune.config_assignment_status", "intune.config_profile_device_status",
		"intune.config_setting_status", "intune.defender_agent", "intune.device_attestation",
		"intune.device_boot_security", "intune.devices_without_compliance_policy", "intune.epm_denied",
		"intune.epm_elevations", "intune.epm_elevations_by_publisher", "intune.epm_elevations_by_user",
		"intune.feature_update_device", "intune.firewall_status", "intune.noncompliant_setting":
		// The report export mappers at the same pin omit source time on
		// these snapshots. epmelevationevents supplies its own timestamp.
		if record.Attrs["ingest_transport"] != "report_export" {
			return time.Time{}, "", fmt.Errorf("Intune snapshot requires report_export transport")
		}
		collectionClock = true
	case "intune.device_certificate":
		// Both certificates and certinventoryreport emit this untimed twin.
		if route := record.Attrs["ingest_transport"]; route != "graph" && route != "report_export" {
			return time.Time{}, "", fmt.Errorf("Intune certificate requires graph or report_export transport")
		}
		collectionClock = true
	case "purview.dlp_policy", "purview.dlp_rule", "purview.ediscovery_case",
		"purview.ediscovery_case_operation", "purview.ediscovery_hold_source", "purview.ediscovery_legal_hold",
		"purview.retention_event_type", "purview.retention_label", "purview.sensitivity_label":
		// All five Purview mappers at graph2otel 752c2ae leave Event.Timestamp
		// unset, including operations that carry their own completion date.
		if record.Attrs["ingest_transport"] != "graph" {
			return time.Time{}, "", fmt.Errorf("Purview snapshot requires graph transport")
		}
		collectionClock = true
	case "defender.allow_block_list", "defender.mdo_policy", "defender.mdo_rule", "defender.mdo_unreferenced_policy", "defender.quarantine":
		if record.Attrs["ingest_transport"] != "exchange_online" {
			return time.Time{}, "", fmt.Errorf("Office snapshot requires exchange_online transport")
		}
		collectionClock = true
	case "defender.email", "defender.email_attachment", "defender.email_post_delivery", "defender.email_url", "defender.teams_message", "defender.teams_message_url":
		if record.Attrs["ingest_transport"] != "blob" {
			return time.Time{}, "", fmt.Errorf("Office event requires blob transport")
		}
	case "m365.exchange_accepted_domain", "m365.exchange_audit_config", "m365.exchange_connector",
		"m365.exchange_dkim_config", "m365.exchange_mailbox", "m365.exchange_org_config",
		"m365.exchange_audit_bypass", "m365.exchange_connection_filter_policy", "m365.exchange_outbound_spam_policy",
		"m365.exchange_remote_domain", "m365.exchange_transport_rule", "m365.inbox_rule", "m365.mailbox_delegation":
		// These direct Exchange Online mappers at graph2otel 752c2ae leave
		// Event.Timestamp unset. Configuration dates are attributes, not clocks.
		if record.Attrs["ingest_transport"] != "exchange_online" {
			return time.Time{}, "", fmt.Errorf("Exchange snapshot requires exchange_online transport")
		}
		collectionClock = true
	case "m365.mailbox_usage":
		// The Graph report has activity dates but no source event timestamp.
		if record.Attrs["ingest_transport"] != "graph" {
			return time.Time{}, "", fmt.Errorf("mailbox usage snapshot requires graph transport")
		}
		collectionClock = true
	case "teams.network_region", "teams.network_site", "teams.network_subnet", "teams.pstn_gateway", "teams.ip_phone_policy", "teams.sip_devices_configuration":
		// networktopology, pstngateways and sipdevicepolicy at graph2otel 752c2ae.
		collectionClock = true
	case "m365.team", "m365.team_channel", "m365.teams_app", "m365.service_message", "m365.collaboration_activity_user":
		// The teams, servicemessage and collaborationactivity mappers at the same pin
		// leave Event.Timestamp unset. The separate teamsusage report mappers set it.
		collectionClock = true
	case "mdca.discovery_stream", "mdca.discovered_app":
		// At graph2otel 752c2ae, clouddiscovery streamTwin and emitApp leave Event.Timestamp unset.
		if record.Attrs["ingest_transport"] != "graph" {
			return time.Time{}, "", fmt.Errorf("MDCA inventory snapshot requires graph transport")
		}
		collectionClock = true
	case "m365.sharepoint_settings", "m365.drive_storage":
		// At 752c2ae sharepointsettings.Collect and storage.emitTwin leave
		// Event.Timestamp unset. The storage activity date is a report field.
		collectionClock = true
	case "m365.service_health_issue":
		// servicehealth.issueTwin has no source timestamp. resolutionTwin sets the
		// source end time on the same event name; is_resolved is a string on both.
		switch record.Attrs["is_resolved"] {
		case "false":
			collectionClock = true
		case "true":
		default:
			return time.Time{}, "", fmt.Errorf("issue must carry its source is_resolved state")
		}
	}
	if collectionClock {
		if !record.Time.IsZero() {
			return time.Time{}, "", fmt.Errorf("snapshot has an invented source timestamp")
		}
		return record.ObservedTime, "collection", nil
	}
	if record.Time.IsZero() {
		return time.Time{}, "", fmt.Errorf("missing source timestamp")
	}
	if record.Time.After(record.ObservedTime) {
		return time.Time{}, "", fmt.Errorf("source timestamp follows collection")
	}
	return record.Time, "event", nil
}

func checkTenant(attrs map[string]any, want string) error {
	v, ok := attrs["tenant_id"]
	if want == "" && !ok || want != "" && v == want {
		return nil
	}
	return fmt.Errorf("point or record not in its declared tenant/process scope")
}

func validEnvelope(attrs map[string]any, scope string, log bool) error {
	if attrs["service.name"] != "graph2otel" || scope != exporterScope {
		return fmt.Errorf("unexpected graph2otel resource or instrumentation scope")
	}
	for _, key := range []string{"service.instance.id", "blueprint", "tenant_id"} {
		if _, exists := attrs[key]; exists {
			return fmt.Errorf("unexpected resource attribute %s", key)
		}
	}
	domain, hasDomain := attrs["graph2otel.event_domain"]
	if log {
		if d, ok := domain.(string); !ok || d == "" {
			return fmt.Errorf("log resource has no event domain")
		}
	} else if hasDomain {
		return fmt.Errorf("metric resource has a log event domain")
	}
	return nil
}

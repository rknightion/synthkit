// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const voiceTenant = "cccccccc-cccc-8ccc-cccc-cccccccccccc"

// Exact unobserved keys from the pinned catalogue union. These source fields
// are conditional or not modelled by this fixture. Their absence never covers
// the catalogue event; absence of any other pinned key is still an error.
var voiceCatalogueGaps = map[string][]string{
	"m365.teams.phone_number":       {"activation_state", "capabilities", "city", "country_code", "number_source", "operator_id", "supported_customer_actions"},
	"m365.teams.sip_device":         {"connection_last_modified_date_time", "connection_status", "health_status", "last_modified_date_time", "manufacturer", "model"},
	"m365.teams.user_configuration": {"created_date_time", "effective_policy_assignments", "enterprise_voice_enabled", "feature_types", "modified_date_time"},
	"teams.auto_attendant": {
		"auto_attendant_authorized_users", "auto_attendant_call_handling_types", "auto_attendant_language_id", "auto_attendant_operator_id",
		"auto_attendant_operator_type", "auto_attendant_time_zone_id", "auto_attendant_user_name_extension", "auto_attendant_voice_id",
	},
	"teams.auto_attendant_call": {
		"auto_attendant_call_flow", "auto_attendant_caller_action_counts", "auto_attendant_count", "auto_attendant_directory_search_method",
		"auto_attendant_transfer_action", "average_auto_attendant_chain_duration_seconds", "average_call_duration", "first_is_caller", "first_upn",
		"pstn_call_duration", "pstn_call_type", "pstn_connectivity_type", "record_timestamp", "total_audio_stream_duration",
	},
	"teams.call":             {"shared_reflexive_ip"},
	"teams.call_participant": {"text_fields_truncated"},
	"teams.call_queue": {
		"call_queue_agent_alert_time_seconds", "call_queue_authorized_users", "call_queue_language_id", "call_queue_overflow_threshold",
		"call_queue_routing_method_raw", "call_queue_timeout_threshold_seconds",
	},
	"teams.call_queue_call": {"call_queue_final_state_action", "first_upn", "pstn_call_duration", "pstn_call_type", "pstn_connectivity_type", "record_timestamp"},
	"teams.call_stream": {
		"average_audio_degradation", "callee_asn", "callee_asn_organization", "callee_geoip_city", "callee_geoip_country_code", "callee_geoip_latitude",
		"callee_geoip_longitude", "callee_reflexive_ip_address", "caller_asn", "caller_asn_organization", "caller_bandwidth_low_ratio",
		"caller_delay_event_ratio", "caller_feedback_text", "caller_feedback_tokens", "caller_geoip_city", "caller_geoip_country_code", "caller_geoip_latitude",
		"caller_geoip_longitude", "caller_received_quality_event_ratio", "caller_reflexive_ip_address", "caller_sent_quality_event_ratio",
		"caller_trace_route_hops_omitted", "caller_wifi_bssid", "caller_wifi_microsoft_driver", "caller_wifi_microsoft_driver_version",
		"caller_wifi_vendor_driver", "caller_wifi_vendor_driver_version", "caller_wifi_with_issue", "text_fields_truncated", "video_frame_loss_percent",
	},
	"teams.direct_routing_call": {"call_end_sub_reason", "media_bypass_enabled", "media_path_location", "signaling_location"},
	"teams.pstn_call": {
		"call_duration_source", "charge", "conference_id", "connection_charge", "currency", "destination_context", "destination_name",
		"license_capability", "operator", "tenant_country_code", "usage_country_code",
	},
}

func checkVoiceRemovals(t *testing.T, cat catalogue, metrics []otlp.MetricResource, logs []otlp.LogResource, baseline capture,
	pending fs.FS, reqs []requirement, healthWitness inputWitness, voiceWitnessFor func([]otlp.LogResource, capture) inputWitness) {
	t.Helper()
	// Preserve poor phone streams and healthy user streams. Neither alone
	// proves the selected user's poor-stream numerator.
	withoutPoorUsers := slices.Clone(logs)
	for i, frame := range logs {
		withoutPoorUsers[i].Records = slices.DeleteFunc(slices.Clone(frame.Records), func(row otlp.LogRecord) bool {
			return row.EventName == "teams.call_stream" && row.Attrs["stream_health"] == "poor" &&
				voiceText(row, "caller_user_principal_name") != "" && voiceText(row, "callee_user_principal_name") != ""
		})
	}
	for _, tc := range []struct {
		name    string
		metrics []otlp.MetricResource
		logs    []otlp.LogResource
		count   int
		anchors []string
	}{
		{"poor_user_streams", nil, withoutPoorUsers, 1, []string{
			"dashboard/teams/panel-4006/A/log/teams.call_stream",
		}},
		{"calls", withoutMetric(metrics, "teams.calls"), nil, 15, []string{
			"dashboard/main/panel-392/A/metric/teams.calls",
			"catalogue/metric/teams.calls", "dashboard/teams/panel-4/A/metric/teams.calls",
		}},
		{"queue_batch", nil, withoutEvent(logs, "teams.call_queue_batch"), 3, []string{
			"dashboard/main/panel-420/A/log/teams.call_queue_batch",
			"catalogue/log/teams.call_queue_batch", "dashboard/teams/panel-87/A/log/teams.call_queue_batch",
		}},
		{"phone_snapshot", nil, withoutEvent(logs, "m365.teams.phone_inventory_snapshot"), 2, []string{
			"catalogue/log/m365.teams.phone_inventory_snapshot", "dashboard/teams/panel-1012/A/log/m365.teams.phone_inventory_snapshot",
		}},
	} {
		t.Run("actual_voice_removal/"+tc.name, func(t *testing.T) {
			without, err := observed(cat, voiceTenant, tc.metrics, tc.logs)
			if err != nil {
				t.Fatal(err)
			}
			// Re-normalise the actual changed frames, reusing only the untouched
			// signal type of this same tenant. No synthetic replacement samples.
			rosterLogs := tc.logs
			if tc.metrics != nil {
				without.reuseLogWitness(baseline)
				rosterLogs = logs
			} else {
				without.reuseMetricWitness(baseline)
			}
			problems := checkPending(pending, reqs, jointWitness(healthWitness, voiceWitnessFor(rosterLogs, without)))
			if len(problems) != tc.count {
				t.Fatalf("removed %s: want %d missing inputs, got %v", tc.name, tc.count, problems)
			}
			for _, id := range tc.anchors {
				if !slices.ContainsFunc(problems, func(e error) bool {
					msg := e.Error()
					return (strings.HasPrefix(msg, id+":") || strings.HasPrefix(msg, id+" (")) && strings.Contains(msg, ": uncovered and not pending")
				}) {
					t.Errorf("%s: actual removal did not fail for %s: %v", tc.name, id, problems)
				}
			}
			for _, err := range problems {
				if !strings.Contains(err.Error(), ": uncovered and not pending") {
					t.Errorf("unexpected diagnostic after actual removal: %v", err)
				}
			}
			t.Logf("actual removal uncovered %d pinned inputs", len(problems))
		})
	}
}

func checkActualVoiceClockErrors(t *testing.T, cat catalogue, logs []otlp.LogResource) {
	t.Helper()
	one := func(event string, accept func(otlp.LogRecord) bool) otlp.LogResource {
		t.Helper()
		for _, frame := range logs {
			for _, row := range frame.Records {
				if row.EventName == event && (accept == nil || accept(row)) {
					row.Attrs = maps.Clone(row.Attrs)
					frame.Records = []otlp.LogRecord{row}
					return frame
				}
			}
		}
		t.Fatalf("no actual %s row for clock control", event)
		return otlp.LogResource{}
	}
	for _, tc := range []struct {
		name, want string
		frame      otlp.LogResource
		mutate     func(*otlp.LogRecord)
	}{
		{"invented_snapshot_time", "invented source timestamp", one("m365.teams.phone_number", nil),
			func(r *otlp.LogRecord) { r.Time = r.ObservedTime }},
		{"missing_collection_time", "missing collection timestamp", one("teams.call_queue", nil),
			func(r *otlp.LogRecord) { r.ObservedTime = time.Time{} }},
		{"missing_pstn_time", "missing source timestamp", one("teams.pstn_call", nil),
			func(r *otlp.LogRecord) { r.Time = time.Time{} }},
		{"fabricated_pstn_time", "does not match start_time", one("teams.pstn_call", nil),
			func(r *otlp.LogRecord) { r.Time = r.Time.Add(-time.Second) }},
		{"fabricated_failed_attempt_time", "does not match invite_time", one("teams.direct_routing_call", func(r otlp.LogRecord) bool {
			return r.Attrs["successful_call"] == false
		}), func(r *otlp.LogRecord) { r.Time, _ = time.Parse(time.RFC3339Nano, voiceText(*r, "failure_time")) }},
		{"fabricated_leg_end_time", "does not match end_date_time", one("teams.call_queue_call", nil),
			func(r *otlp.LogRecord) { r.Time = r.Time.Add(-time.Second) }},
		{"fabricated_processing_time", "differs from processing tick", one("teams.call_queue_batch", nil),
			func(r *otlp.LogRecord) { r.Time = r.Time.Add(-time.Second) }},
		{"wrong_transport", "wrong transport", one("teams.call_queue_call", nil),
			func(r *otlp.LogRecord) { r.Attrs["ingest_transport"] = "teams_admin" }},
		{"other_tenant", "not in its declared tenant", one("m365.teams.phone_inventory_snapshot", nil),
			func(r *otlp.LogRecord) { r.Attrs["tenant_id"] = fixtureTenant }},
	} {
		t.Run("actual_voice_clock/"+tc.name, func(t *testing.T) {
			tc.mutate(&tc.frame.Records[0])
			if _, err := observed(cat, voiceTenant, nil, []otlp.LogResource{tc.frame}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid %s accepted or wrong reason: %v; want %q", tc.frame.Records[0].EventName, err, tc.want)
			}
		})
	}
}

func runVoiceInputFixture(t *testing.T, start time.Time) ([]otlp.MetricResource, []otlp.LogResource) {
	t.Helper()
	raw, err := os.ReadFile(voiceFixture)
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	bp, err := blueprint.Load(raw, reg)
	if err != nil {
		t.Fatal(err)
	}
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	run := runner.New(runner.Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, runner.Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		run.DrainQueues(ctx)
	})
	if err := run.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var frames []otlp.LogResource
	clockControls := map[string]bool{}
	for i := range 181 {
		now := start.Add(time.Duration(i) * time.Minute)
		if err := run.RunOnce(ctx, now); err != nil {
			t.Fatalf("voice tick %d: %v", i, err)
		}
		// RunOnce flushes the sink. Newly captured frames belong to this tick,
		// independently of either timestamp carried by their records.
		previous := len(frames)
		frames = logs.Captured()
		for _, frame := range frames[previous:] {
			for _, row := range frame.Records {
				switch row.EventName {
				case "teams.pstn_call", "teams.direct_routing_call":
				default:
					continue
				}
				if now.Sub(start)%(5*time.Minute) != 0 {
					t.Fatalf("%s: emitted outside a report due slot at %s", row.EventName, now)
				}
				if err := checkVoiceReportCollectionTick(row, now); err != nil {
					t.Fatal(err)
				}
				if !clockControls[row.EventName] {
					clockControls[row.EventName] = true
					t.Run("actual_voice_clock/event_as_collection/"+row.EventName, func(t *testing.T) {
						if row.Time.IsZero() || row.Time.Equal(now) {
							t.Fatal("clock control requires a source time distinct from its collection tick")
						}
						row.ObservedTime = row.Time
						if err := checkVoiceReportCollectionTick(row, now); err == nil {
							t.Fatal("accepted source time as collection time")
						}
					})
				}
			}
		}
	}
	for _, event := range []string{"teams.pstn_call", "teams.direct_routing_call"} {
		if !clockControls[event] {
			t.Fatalf("no actual %s row captured at a report due slot", event)
		}
	}
	checkVoicePacketLoss(t, start, frames)
	return metrics.Captured(), frames
}

// Use source time because the first poll can follow recovery. Require the
// pinned mapper's directional impacts on the same classified audio row.
func checkVoicePacketLoss(t *testing.T, start time.Time, frames []otlp.LogResource) {
	t.Helper()
	onset, recovery := start.Add(30*time.Minute), start.Add(45*time.Minute)
	var before, after, forward, reverse bool
	for _, frame := range frames {
		for _, row := range frame.Records {
			a := row.Attrs
			if row.EventName != "teams.call_stream" || a["media"] != "audio" {
				continue
			}
			if a["stream_health"] == "good" {
				before = before || row.Time.Before(onset)
				after = after || !row.Time.Before(recovery)
			}
			if a["stream_health_cause"] != "packet_loss" {
				continue
			}
			loss, ok := a["average_packet_loss_rate"].(float64)
			if row.Time.Before(onset) || !row.Time.Before(recovery) || a["stream_health"] != "poor" || !ok || !(loss > .1) {
				t.Fatalf("unexpected audio packet loss verdict at %s, loss %g", row.Time, loss)
			}
			switch a["direction"] {
			case "callerToCallee":
				forward = forward || a["caller_impact"] == "impacting" && a["callee_impact"] == "impacted"
			case "calleeToCaller":
				reverse = reverse || a["caller_impact"] == "impacted" && a["callee_impact"] == "impacting"
			}
		}
	}
	if !before || !after || !forward || !reverse {
		t.Fatalf("voice packet loss evidence: healthy before=%t after=%t, impacts forward=%t reverse=%t", before, after, forward, reverse)
	}
}

func checkVoiceReportCollectionTick(row otlp.LogRecord, now time.Time) error {
	if !row.ObservedTime.Equal(now) {
		return fmt.Errorf("%s: observation timestamp %s does not equal collection tick %s", row.EventName, row.ObservedTime, now)
	}
	return nil
}

func voiceCollectionSnapshot(name string) bool {
	switch name {
	case "m365.teams.phone_inventory_snapshot", "m365.teams.phone_number", "m365.teams.sip_device", "m365.teams.user_configuration",
		"teams.auto_attendant", "teams.call_queue", "teams.call_queue_diagnostic":
		return true
	}
	return false
}

// At 752c2ae, callrecords uses the call/stream start, phonewindow uses the
// report start (or the Direct Routing attempt fallback), and VAAC uses leg end.
// The two synthetic processing markers use the actual observation tick. The
// participant's start is checked against its call/version below, not invented.
func checkVoiceLogClock(row otlp.LogRecord) error {
	var field, transport string
	switch row.EventName {
	case "m365.teams.phone_inventory_snapshot", "m365.teams.phone_number", "m365.teams.sip_device", "m365.teams.user_configuration", "teams.call_participant":
		transport = "graph"
	case "teams.auto_attendant", "teams.call_queue", "teams.call_queue_diagnostic":
		transport = "teams_admin"
	case "teams.call", "teams.call_stream", "teams.pstn_call":
		transport, field = "graph", "start_time"
	case "teams.direct_routing_call":
		transport, field = "graph", "start_time"
		if _, present := row.Attrs[field]; !present {
			field = "invite_time"
			if _, present := row.Attrs[field]; !present {
				field = "failure_time"
			}
		}
	case "teams.auto_attendant_call", "teams.call_queue_call":
		transport, field = "vaac", "end_date_time"
	case "teams.direct_routing_poll", "teams.call_queue_batch":
		transport = "graph"
		if row.EventName == "teams.call_queue_batch" {
			transport = "vaac"
		}
		if !row.Time.Equal(row.ObservedTime) {
			return fmt.Errorf("source timestamp differs from processing tick")
		}
	default:
		return nil
	}
	if row.Attrs["ingest_transport"] != transport {
		return fmt.Errorf("wrong transport, want %s", transport)
	}
	if field != "" {
		at, err := time.Parse(time.RFC3339Nano, voiceText(row, field))
		if err != nil || at.IsZero() || !row.Time.Equal(at) {
			return fmt.Errorf("source timestamp does not match %s", field)
		}
	}
	return nil
}

func voiceInputClocks(t *testing.T, start time.Time, frames []otlp.LogResource) map[string][]otlp.LogRecord {
	t.Helper()
	byName := map[string][]otlp.LogRecord{}
	snapshotKeys := map[string]map[string]bool{}
	for _, frame := range frames {
		for _, row := range frame.Records {
			name := row.EventName
			byName[name] = append(byName[name], row)
			if !voiceCollectionSnapshot(name) {
				continue
			}
			if err := validEnvelope(frame.Attrs, frame.Scope.Name, true); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			domain, _, _ := strings.Cut(name, ".")
			transport := "graph"
			if domain == "teams" {
				transport = "teams_admin"
			}
			elapsed := row.ObservedTime.Sub(start)
			if !row.Time.IsZero() || row.ObservedTime.IsZero() || elapsed < 0 || elapsed > 3*time.Hour || elapsed%time.Hour != 0 ||
				row.Attrs["ingest_transport"] != transport || frame.Attrs["graph2otel.event_domain"] != domain || checkTenant(row.Attrs, voiceTenant) != nil {
				t.Fatalf("%s: missing or incorrect tenant, envelope or collection-only clock", name)
			}
			if snapshotKeys[name] == nil {
				snapshotKeys[name] = map[string]bool{}
			}
			for k := range row.Attrs {
				snapshotKeys[name][k] = true
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(snapshotKeys)) {
		t.Logf("collection-only input: %s rows=%d attribute union=%v", name, len(byName[name]), slices.Sorted(maps.Keys(snapshotKeys[name])))
	}
	return byName
}

func voiceText(row otlp.LogRecord, key string) string {
	value, _ := row.Attrs[key].(string)
	return value
}

func checkVoiceInputJoins(t *testing.T, start time.Time, logs map[string][]otlp.LogRecord) {
	t.Helper()
	first := func(name string) otlp.LogRecord {
		for _, row := range logs[name] {
			if row.ObservedTime.Equal(start) {
				return row
			}
		}
		t.Fatalf("%s: missing startup snapshot", name)
		return otlp.LogRecord{}
	}
	aa, cq := first("teams.auto_attendant"), first("teams.call_queue")
	aaID, cqID := voiceText(aa, "auto_attendant_id"), voiceText(cq, "call_queue_id")
	aaAccount, cqAccount := voiceText(aa, "auto_attendant_application_instances"), voiceText(cq, "call_queue_application_instances")
	ids := []string{aaID, cqID, aaAccount, cqAccount}
	if slices.Contains(ids, "") || !distinct(ids) || voiceText(aa, "auto_attendant_menu_target_ids") != cqAccount {
		t.Fatal("voice application configurations, resource accounts and menu target do not join the authored inventory")
	}
	phoneByAccount := map[string]string{}
	idle := 0
	for _, row := range logs["m365.teams.phone_number"] {
		if !row.ObservedTime.Equal(start) {
			continue
		}
		if voiceText(row, "assignment_status") == "unassigned" {
			if _, ok := row.Attrs["assignment_target_id"]; ok {
				t.Fatal("idle number has an assignment target")
			}
			idle++
			continue
		}
		phoneByAccount[voiceText(row, "assignment_target_id")] = voiceText(row, "telephone_number")
	}
	if idle != 3 || len(phoneByAccount) != 3 || phoneByAccount[aaAccount] == "" || phoneByAccount[cqAccount] == "" {
		t.Fatal("missing assigned numbers or incorrect idle reservations")
	}
	seenAccount := map[string]bool{}
	for _, row := range logs["m365.teams.user_configuration"] {
		if id := voiceText(row, "id"); row.ObservedTime.Equal(start) && phoneByAccount[id] != "" {
			var phones []struct{ TelephoneNumber string }
			if err := json.Unmarshal([]byte(voiceText(row, "telephone_numbers")), &phones); err != nil || len(phones) != 1 || phones[0].TelephoneNumber != phoneByAccount[id] {
				t.Fatal("owner telephone entry did not join its reserved number")
			}
			seenAccount[id] = true
		}
	}
	if len(seenAccount) != len(phoneByAccount) {
		t.Fatal("missing user-configuration rows for assigned number owners")
	}
	if voiceText(first("m365.teams.sip_device"), "software_update_readout") != "not_reported" {
		t.Fatal("unobserved SIP device update status was treated as reported")
	}
	first("m365.teams.phone_inventory_snapshot")

	// Join the three Graph detail rows within one version at one observation
	// tick. A same-name attribute from another call or revision cannot qualify.
	type graphVersion struct {
		id       string
		version  int64
		observed time.Time
	}
	versions := map[graphVersion]uint8{}
	callStarts := map[graphVersion]time.Time{}
	for i, name := range []string{"teams.call", "teams.call_participant", "teams.call_stream"} {
		for _, row := range logs[name] {
			id := voiceText(row, "call_id")
			version, ok := row.Attrs["version"].(int64)
			key := graphVersion{id, version, row.ObservedTime}
			if id == "" || !ok {
				t.Fatalf("%s: missing typed call/version identity", name)
			}
			switch name {
			case "teams.call":
				callStarts[key] = row.Time
			case "teams.call_participant":
				if at, ok := callStarts[key]; !ok || !row.Time.Equal(at) {
					t.Fatal("participant source timestamp does not match its observed call version")
				}
			}
			versions[key] |= 1 << i
		}
	}
	graphIDs := map[string]bool{}
	for version, bits := range versions {
		if bits == 0b111 {
			graphIDs[version.id] = true
		}
	}
	if len(graphIDs) == 0 {
		t.Error("no Graph call, participant and stream at one observed version")
	}
	pstnJoins, connectedDR, failedDR := 0, 0, 0
	eventClock := func(row otlp.LogRecord, field string) {
		t.Helper()
		at, err := time.Parse(time.RFC3339Nano, voiceText(row, field))
		if err != nil || !row.Time.Equal(at) {
			t.Errorf("%s: source clock does not match %s", row.EventName, field)
		}
	}
	for _, row := range logs["teams.pstn_call"] {
		eventClock(row, "start_time")
		if voiceText(row, "user_id") == cqAccount && voiceText(row, "callee_number") == phoneByAccount[cqAccount] &&
			voiceText(row, "connectivity_type") == "calling_plan" && graphIDs[voiceText(row, "call_id")] {
			pstnJoins++
		}
	}
	for _, row := range logs["teams.direct_routing_call"] {
		if voiceText(row, "user_id") != aaAccount || voiceText(row, "callee_number") != phoneByAccount[aaAccount] ||
			voiceText(row, "trunk_fqdn") != "primary.voice.example.com" {
			t.Fatal("Direct Routing row did not use the authored trunk, number and account")
		}
		success, ok := row.Attrs["successful_call"].(bool)
		if !ok {
			t.Fatal("Direct Routing attempt missing typed source success flag")
		}
		if success {
			connectedDR++
			eventClock(row, "start_time")
		} else {
			failedDR++
			eventClock(row, "invite_time")
			for _, field := range []string{"start_time", "end_time", "call_id"} {
				if _, present := row.Attrs[field]; present {
					t.Errorf("failed Direct Routing attempt invented %s", field)
				}
			}
			if row.Attrs["duration_seconds"] != float64(0) {
				t.Error("failed Direct Routing attempt did not retain explicit zero connected seconds")
			}
		}
	}
	if pstnJoins == 0 || connectedDR == 0 || failedDR == 0 {
		t.Error("missing call-record/Calling Plan or authored connected/failed Direct Routing join")
	}
	t.Logf("same-world rows: %d Graph detail joins, %d Calling Plan joins, %d connected and %d failed Direct Routing attempts", len(graphIDs), pstnJoins, connectedDR, failedDR)
	for _, spec := range []struct{ name, key, id string }{
		{"teams.auto_attendant_call", "auto_attendant", aaID},
		{"teams.call_queue_call", "queue", cqID},
	} {
		if len(logs[spec.name]) == 0 {
			t.Errorf("missing %s", spec.name)
		}
		for _, row := range logs[spec.name] {
			end, err := time.Parse(time.RFC3339Nano, voiceText(row, "end_date_time"))
			if voiceText(row, spec.key) != spec.id || err != nil || !row.Time.Equal(end) || row.ObservedTime.Sub(row.Time) < 15*time.Minute {
				t.Fatalf("%s: wrong configuration join, leg-end time or VAAC collection lag", spec.name)
			}
		}
	}
	if len(logs["teams.call_queue_batch"]) == 0 || len(logs["teams.call_queue_diagnostic"]) != 0 {
		t.Error("missing queue analytics batch or an invented diagnostic on clean admin input")
	}
	for _, row := range logs["teams.call_queue_batch"] {
		if !row.Time.Equal(row.ObservedTime) {
			t.Error("queue batch should use its processing clock")
		}
	}
}

func checkVoiceInputValues(t *testing.T, start time.Time, frames []otlp.MetricResource) {
	t.Helper()
	positive := map[string]bool{}
	for _, frame := range frames {
		for _, metric := range frame.Metrics {
			for _, p := range metric.Numbers {
				positive[metric.Name] = positive[metric.Name] || p.Value > 0
				if metric.Name == "m365.teams.phone_numbers.unassigned" && p.Time.Equal(start) && p.Value != 3 {
					t.Errorf("idle gauge = %v, want 3", p.Value)
				}
			}
			for _, p := range metric.Histograms {
				positive[metric.Name] = positive[metric.Name] || p.Count > 0
			}
		}
	}
	for _, name := range []string{"teams.calls", "teams.streams", "teams.pstn.calls", "teams.direct_routing.calls", "teams.auto_attendant.calls", "teams.call_queue.wait_time", "m365.teams.phone_numbers.unassigned"} {
		if !positive[name] {
			t.Errorf("%s: missing positive numeric sample or histogram count", name)
		}
	}
}

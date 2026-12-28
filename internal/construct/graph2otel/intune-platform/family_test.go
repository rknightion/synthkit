// SPDX-License-Identifier: AGPL-3.0-only

package intuneplatform

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type observation struct {
	common.Emitter
	metrics    map[string]otlp.Metric
	logs       map[string][]otlp.LogRecord
	transports map[string][]common.Transport
	intervals  []common.Collector
}

func (o *observation) Metric(m otlp.Metric) { o.metrics[m.Name] = m }
func (o *observation) Log(transport common.Transport, record otlp.LogRecord) {
	o.logs[record.EventName] = append(o.logs[record.EventName], record)
	o.transports[record.EventName] = append(o.transports[record.EventName], transport)
}
func (o *observation) CollectorInterval(c common.Collector) { o.intervals = append(o.intervals, c) }

func platformTick(t *testing.T, f common.Family, w *common.World, now time.Time) *observation {
	t.Helper()
	o := &observation{metrics: map[string]otlp.Metric{}, logs: map[string][]otlp.LogRecord{}, transports: map[string][]common.Transport{}}
	if err := f.Emit(t.Context(), &common.Tick{World: w, Now: now, Emitter: o}); err != nil {
		t.Fatal(err)
	}
	return o
}

func platformWorld() *common.World {
	return &common.World{Seed: 7, TenantID: "10000000-0000-8000-8000-000000000001", Users: []common.User{{ID: "fixture-user-a", UPN: "tester-a@example.com", DisplayName: "Test User A"}, {ID: "fixture-user-b", UPN: "tester-b@example.com", DisplayName: "Test User B"}}}
}

func TestPlatformBuildStubParity(t *testing.T) {
	off, err := (Config{}).Build()
	if err != nil || off.Emit != nil || off.AccountPolls != nil || off.AfterPolls != nil || len(off.Collectors) != 0 || len(off.Signals) != 0 {
		t.Fatalf("disabled stub: %+v, %v", off, err)
	}
	f, err := (Config{Enabled: true}).Build()
	if err != nil || f.Emit == nil || f.AccountPolls != nil || f.AfterPolls != nil {
		t.Fatalf("enabled stub: %+v, %v", f, err)
	}
	want := []common.Collector{{Name: "intune.connectors", Transport: common.TransportGraph, Interval: 15 * time.Minute}}
	if !slices.Equal(f.Collectors, want) || !slices.Equal(f.Signals, []core.SignalClass{core.OTLPMetrics}) {
		t.Errorf("stub declarations changed: collectors=%v, signals=%v", f.Collectors, f.Signals)
	}
	w := platformWorld()
	start := time.Date(2026, 1, 5, 9, 30, 0, 0, time.UTC)
	for _, now := range []time.Time{start, start.Add(time.Minute), start.Add(12 * time.Hour)} {
		o := platformTick(t, f, w, now)
		if !slices.Equal(o.intervals, want) || len(o.logs) != 0 || len(o.metrics) != 0 {
			t.Errorf("stub emitted more than the connector interval at %v: intervals=%v, log families=%d, metric families=%d", now, o.intervals, len(o.logs), len(o.metrics))
		}
	}
}

func fullRosterProjection(t *testing.T, w *common.World) common.Family {
	t.Helper()
	roster, err := devicefacts.NewRoster(w, len(w.Users))
	if err != nil {
		t.Fatal(err)
	}
	f, err := (Config{Enabled: true}).BuildWithRoster(w, roster)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestPlatformCollectorCadence(t *testing.T) {
	off, err := (Config{}).BuildWithRoster(nil, nil)
	if err != nil || off.Emit != nil || off.AccountPolls != nil || off.AfterPolls != nil || len(off.Collectors) != 0 || len(off.Signals) != 0 {
		t.Fatalf("disabled: %+v, %v", off, err)
	}
	w := platformWorld()
	f := fullRosterProjection(t, w)
	want := map[string]struct {
		transport common.Transport
		interval  time.Duration
	}{
		"intune.apple_tokens":                {common.TransportGraph, 6 * time.Hour},
		"intune.audit_events":                {common.TransportGraph, 15 * time.Minute},
		"intune.certificates":                {common.TransportGraph, 30 * time.Minute},
		"intune.cert_inventory":              {common.TransportReportExport, 6 * time.Hour},
		"intune.cloud_pc_audit":              {common.TransportBlob, 15 * time.Minute},
		"intune.cloud_pki":                   {common.TransportGraph, 12 * time.Hour},
		"intune.connectors":                  {common.TransportGraph, 15 * time.Minute},
		"intune.epm_denied":                  {common.TransportReportExport, 6 * time.Hour},
		"intune.epm_elevation_events":        {common.TransportReportExport, 6 * time.Hour},
		"intune.epm_elevations":              {common.TransportReportExport, 6 * time.Hour},
		"intune.epm_elevations_by_publisher": {common.TransportReportExport, 6 * time.Hour},
		"intune.epm_elevations_by_user":      {common.TransportReportExport, 6 * time.Hour},
		"intune.rbac":                        {common.TransportGraph, 6 * time.Hour},
	}
	seen := map[string]struct {
		transport common.Transport
		interval  time.Duration
	}{}
	for _, c := range f.Collectors {
		seen[c.Name] = struct {
			transport common.Transport
			interval  time.Duration
		}{c.Transport, c.Interval}
	}
	if len(f.Collectors) != len(want) || !maps.Equal(seen, want) {
		t.Fatalf("collector registry: %+v", seen)
	}
	start := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	first := platformTick(t, f, w, start)
	if len(first.logs["intune.connector"]) != 1 || len(first.logs["intune.device_certificate"]) < 2 || len(first.metrics["intune.cloud_pki.days_until_expiry"].Numbers) != 2 {
		t.Fatal("initial poll omitted snapshot families")
	}
	at := start.Add(time.Minute)
	quiet := platformTick(t, f, w, at)
	if len(quiet.logs) != 0 || len(quiet.metrics["intune.epm_elevation_events.count"].Numbers) != 0 {
		t.Fatal("logs or cumulative EPM sum repeated before poll interval")
	}
	for name, metric := range first.metrics {
		if metric.Kind == otlp.MetricGauge {
			metric.Numbers = slices.Clone(metric.Numbers)
			for i := range metric.Numbers {
				metric.Numbers[i].Time = at
			}
			if !reflect.DeepEqual(quiet.metrics[name], metric) {
				t.Errorf("%s lost its standing value or current timestamp", name)
			}
		}
	}
	if again := platformTick(t, f, w, at); len(again.metrics)+len(again.logs) != 0 {
		t.Fatal("duplicate observation at the same instant")
	}
	at15 := platformTick(t, f, w, start.Add(15*time.Minute))
	if len(at15.logs["intune.connector"]) != 1 || len(at15.logs["intune.device_certificate"]) != 0 {
		t.Fatal("15-minute connector and 30-minute certificate cadence overlap")
	}
	at30 := platformTick(t, f, w, start.Add(30*time.Minute))
	const expiry = "intune.apple_token.days_until_expiry"
	if len(at30.logs["intune.device_certificate"]) == 0 || metricTotal(at30.metrics[expiry]) != metricTotal(first.metrics[expiry]) {
		t.Fatal("30-minute certificate and 6-hour token cadence overlap")
	}
	at6h := platformTick(t, f, w, start.Add(6*time.Hour))
	if metricTotal(at6h.metrics[expiry]) != metricTotal(first.metrics[expiry])-3*0.25 {
		t.Fatal("three token expiries did not refresh after six hours")
	}
}

func TestPlatformPopulationAndEventWindows(t *testing.T) {
	w := platformWorld()
	f := fullRosterProjection(t, w)
	start := time.Date(2026, 1, 5, 9, 30, 0, 0, time.UTC)
	first := platformTick(t, f, w, start)
	users := map[string]string{}
	for _, u := range w.Users {
		users[u.UPN] = u.ID
	}
	devices := map[string]any{}
	for i, record := range first.logs["intune.device_certificate"] {
		if !record.Time.IsZero() {
			t.Fatal("a certificate snapshot acquired source event time")
		}
		if first.transports[record.EventName][i] != common.TransportReportExport {
			continue
		}
		if users[record.Attrs["upn"].(string)] != record.Attrs["user_id"] {
			t.Fatal("certificate inventory user is not in the tenant")
		}
		devices[record.Attrs["device_id"].(string)] = record.Attrs["device_name"]
	}
	for _, check := range []struct {
		metric string
		want   int
	}{
		{"certificate.state.count", len(w.Users) + 1},
		{"certificate.days_until_expiry", len(w.Users) + 1},
		{"cert_inventory.state", len(w.Users)},
		{"cert_inventory.days_until_expiry", len(w.Users)},
		{"cloud_pki.leaf_certificates", len(w.Users)},
		{"cloud_pki.authorities", 2},
	} {
		if got := metricTotal(first.metrics["intune."+check.metric]); got != float64(check.want) {
			t.Errorf("%s = %g, want %d", check.metric, got, check.want)
		}
	}
	for _, leaf := range first.logs["intune.cloud_pki_leaf_certificate"] {
		if devices[leaf.Attrs["device_id"].(string)] != leaf.Attrs["device_name"] || users[leaf.Attrs["user_principal_name"].(string)] != leaf.Attrs["user_id"] {
			t.Fatal("PKI leaf does not join certificate inventory and tenant user")
		}
	}
	if definitions, assignments := first.logs["intune.role_definition"], first.logs["intune.role_assignment"]; len(definitions) != 1 || len(assignments) != 1 || definitions[0].Attrs["assignment_count"] != 1 || definitions[0].Attrs["role_id"] != assignments[0].Attrs["role_id"] {
		t.Fatal("RBAC definitions and assignments do not reconcile")
	}
	// graph2otel's SetBool stamps log-twin flags as "true"/"false" strings.
	if d, a := first.logs["intune.role_definition"][0].Attrs, first.logs["intune.role_assignment"][0].Attrs; d["is_built_in"] != "true" || d["is_built_in_role_definition"] != "true" || a["is_built_in"] != "true" {
		t.Errorf("RBAC built-in flags are not pinned strings: definition %v/%v, assignment %v", d["is_built_in"], d["is_built_in_role_definition"], a["is_built_in"])
	}

	initial := checkEPM(t, first, devices, users, start.Add(-30*24*time.Hour), start, 0, map[any]bool{})
	hash := first.logs["intune.epm_elevations"][0].Attrs["file_hash"]
	if denied := first.logs["intune.epm_denied"][0].Attrs["hash"]; hash == nil || denied == nil || denied == hash {
		t.Fatal("application and denied file fingerprints must distinguish the binaries")
	}
	for _, event := range first.logs["intune.epm_elevation_events"] {
		if event.Attrs["file_hash"] != hash || event.Attrs["parent_process_name"] == nil {
			t.Fatal("elevation event lost its application or process context")
		}
	}
	for _, suffix := range []string{"epm_elevations.count", "epm_elevations_by_publisher.count", "epm_elevations_by_user.count"} {
		if got := metricTotal(first.metrics["intune."+suffix]); got != initial {
			t.Errorf("%s = %g, cold EPM event count = %g", suffix, got, initial)
		}
	}
	var userTotal int
	for _, l := range first.logs["intune.epm_elevations_by_user"] {
		if _, found := users[l.Attrs["upn"].(string)]; !found {
			t.Fatal("EPM report user is not in the tenant")
		}
		asInt := func(key string) int {
			n, err := strconv.Atoi(l.Attrs[key].(string))
			if err != nil {
				t.Fatal(err)
			}
			return n
		}
		if asInt("managed_count")+asInt("unmanaged_count") != asInt("total_count") {
			t.Fatal("EPM by-user row does not reconcile")
		}
		userTotal += asInt("total_count")
	}
	if float64(userTotal) != initial || metricTotal(first.metrics["intune.epm_denied.denials"]) != float64(len(first.logs["intune.epm_denied"])) {
		t.Fatal("EPM report count does not reconcile with its source rows")
	}
	audit := first.logs["intune.audit_event"]
	if len(audit) != 1 || !audit[0].Time.Equal(start.Add(-23*time.Minute)) || users[audit[0].Attrs["actor_user_principal_name"].(string)] != audit[0].Attrs["actor_user_id"] {
		t.Fatal("Graph audit source time or actor identity did not survive collection")
	}
	if again := platformTick(t, f, w, start.Add(15*time.Minute)); len(again.logs["intune.audit_event"]) != 0 || len(again.logs["intune.epm_elevation_events"]) != 0 {
		t.Fatal("event window replayed an already collected event")
	}
	later := start.Add(6 * time.Hour)
	second := platformTick(t, f, w, later)
	if len(second.logs["intune.cloud_pc_audit"]) != 1 || second.transports["intune.cloud_pc_audit"][0] != common.TransportBlob {
		t.Fatal("late collection did not recover the Cloud PC blob event")
	}
	cloud := second.logs["intune.cloud_pc_audit"][0]
	if !cloud.Time.Equal(start.Add(37*time.Minute)) || cloud.Attrs["actor_application_id"] == nil ||
		cloud.Attrs["actor_application_id"] != audit[0].Attrs["actor_application_id"] || cloud.Attrs["modified_property_names"] != "DisplayName,ResetEnabled" {
		t.Fatal("Cloud PC audit lost source time, actor application or property names")
	}
	ids := map[any]bool{}
	for _, record := range first.logs["intune.epm_elevation_events"] {
		ids[record.Attrs["elevation_id"]] = true
	}
	checkEPM(t, second, devices, users, start, later, initial, ids)
}

func TestPlatformCertificateExpiryBoundaries(t *testing.T) {
	w := platformWorld()
	for i := len(w.Users); i < 50; i++ {
		w.Users = append(w.Users, common.User{ID: fmt.Sprintf("fixture-user-%d", i), UPN: fmt.Sprintf("tester-%d@example.com", i), DisplayName: fmt.Sprintf("Test User %d", i)})
	}
	f := fullRosterProjection(t, w)
	start := time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC)
	platformTick(t, f, w, start)
	later := platformTick(t, f, w, start.Add(15*24*time.Hour))
	var pending, atSeven, expired bool
	var revokedGraph, revokedReport, revokedLeaf any
	for _, log := range later.logs["intune.device_certificate"] {
		if log.Attrs["state_bucket"] == "revoked" && log.Severity == otlp.SeverityWarn {
			revokedReport = log.Attrs["thumbprint"]
		}
		if log.Attrs["source"] != "managed_device" {
			continue
		}
		switch log.Attrs["issuance_state"] {
		case "issuePending":
			pending = true
			if _, found := log.Attrs["expiration_date_time"]; found {
				t.Fatal("pending certificate invented an expiry")
			}
		case "revoked":
			revokedGraph = log.Attrs["thumbprint"]
		case "issued":
		default:
			t.Fatalf("unrecognised issuance state %v", log.Attrs["issuance_state"])
		}
	}
	for _, log := range later.logs["intune.cloud_pki_leaf_certificate"] {
		if log.Attrs["certificate_status"] == "revoked" {
			revokedLeaf = log.Attrs["thumbprint"]
			if log.Attrs["revocation_date_time"] == nil || log.Severity != otlp.SeverityInfo {
				t.Fatal("revoked leaf must retain its revocation time at INFO")
			}
		} else if _, ok := log.Attrs["revocation_date_time"]; ok {
			t.Fatal("unexpected revocation on an active or expired leaf")
		}
		switch log.Attrs["user_id"] {
		case w.Users[0].ID:
			expired = log.Attrs["certificate_status"] == "expired" && log.Attrs["expiry_bucket"] == "expired"
		case w.Users[1].ID:
			atSeven = log.Attrs["certificate_status"] == "active" && log.Attrs["expiry_bucket"] == "lt_7d" && log.Severity == otlp.SeverityWarn
		}
	}
	if revokedGraph == nil || revokedGraph != revokedReport || revokedGraph != revokedLeaf {
		t.Fatal("revoked certificate does not reconcile across Graph, inventory and Cloud PKI")
	}
	var discrepancy bool
	for _, ca := range later.logs["intune.cloud_pki_authority"] {
		if declared, ok := ca.Attrs["declared_valid_to"]; ok {
			discrepancy = ca.Attrs["expiry_source"] == "certificate" && declared != ca.Attrs["valid_to"] && ca.Severity == otlp.SeverityWarn
		}
	}
	if !discrepancy {
		t.Fatal("missing warning for a declared expiry that disagrees with the authority certificate")
	}
	if !pending || !atSeven || !expired || metricTotal(later.metrics["intune.cloud_pki.leaf_certificates"]) != 49 {
		t.Fatalf("Cloud PKI boundary or issuance population drift: pending=%t seven-day warning=%t expired=%t", pending, atSeven, expired)
	}
	for _, check := range []struct{ metric, bucket string }{{"certificate.days_until_expiry", "7d_30d"}, {"cert_inventory.days_until_expiry", "under_30d"}} {
		found := false
		for _, p := range later.metrics["intune."+check.metric].Numbers {
			found = found || p.Attrs["expiry_bucket"] == check.bucket || p.Attrs["bucket"] == check.bucket
		}
		if !found {
			t.Fatalf("missing %s bucket on %s", check.bucket, check.metric)
		}
	}
}

func metricTotal(metric otlp.Metric) (total float64) {
	for _, point := range metric.Numbers {
		total += point.Value
	}
	return total
}

func checkEPM(t *testing.T, o *observation, devices map[string]any, users map[string]string, from, to time.Time, previous float64, ids map[any]bool) float64 {
	t.Helper()
	records := o.logs["intune.epm_elevation_events"]
	for _, r := range records {
		if !r.Time.After(from) || r.Time.After(to) || ids[r.Attrs["elevation_id"]] || r.Attrs["elevation_id"] == "" {
			t.Fatal("invalid EPM source time or repeated event ID")
		}
		ids[r.Attrs["elevation_id"]] = true
		id, name := r.Attrs["device_id"].(string), r.Attrs["device_name"]
		if id == "" || name == nil || name == "" || users[r.Attrs["upn"].(string)] == "" || r.Attrs["result"] != "0" {
			t.Fatal("EPM event is missing endpoint or user evidence, or has an unsupported result")
		}
		switch r.Attrs["elevation_type"] {
		case managedElevation:
			if devices[id] != name {
				t.Fatal("managed EPM event does not join the certificate inventory device")
			}
		case unmanagedElevation:
			if _, exists := devices[id]; exists {
				t.Fatal("unmanaged EPM event falsely joined the certificate inventory device")
			}
		default:
			t.Fatal("unsupported EPM type")
		}
	}
	m := o.metrics["intune.epm_elevation_events.count"]
	if len(records) == 0 || m.Kind != otlp.MetricSum || !m.Monotonic || m.Temporality != otlp.TemporalityCumulative || metricTotal(m)-previous != float64(len(records)) {
		t.Fatal("EPM cumulative increment does not match the collected events")
	}
	return metricTotal(m)
}

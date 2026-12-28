// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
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

const fixtureTenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"

func TestGraph2otelOfflineCoverage(t *testing.T) {
	raw, err := os.ReadFile("../../e2e/fixtures/graph2otel-coverage.yaml")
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
	collectionStart := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	// Monday through Thursday includes business and overnight windows and crosses
	// the fixture's naturally phased Teams issue, updates and resolution. Retain
	// the 72-hour span and sample every five minutes to include intervening exports
	// between the fastest completed snapshot polls (15 minutes) without retaining
	// four redundant cached copies of the report gauges per sample.
	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	end := start.Add(72 * time.Hour)
	for now := start; !now.After(end); now = now.Add(5 * time.Minute) {
		if err := run.RunOnce(ctx, now); err != nil {
			t.Fatalf("collection tick %s: %v", now, err)
		}
	}
	t.Logf("offline collection elapsed %s", time.Since(collectionStart))
	metricFrames, logFrames := metrics.Captured(), logs.Captured()
	t.Run("native_log_types", func(t *testing.T) { checkNativeLogTypes(t, fixtureTenant, logFrames) })
	catalogue := pinnedCatalogue(t)
	inventory, err := observed(catalogue, fixtureTenant, metricFrames, logFrames)
	if err != nil {
		t.Fatal(err)
	}
	for name, rows := range inventory.points {
		inventory.points[name] = distinctPoints(rows)
	}
	voiceStart := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	voiceMetrics, voiceLogs := runVoiceInputFixture(t, voiceStart)
	voice, err := observed(catalogue, voiceTenant, voiceMetrics, voiceLogs)
	if err != nil {
		t.Fatal(err)
	}
	reqs := pinnedRequirements(t)
	loadExplanations(t, reqs)
	pending := os.DirFS("testdata/pending")
	if err := requireEmptyPending(pending); err != nil {
		t.Fatal(err)
	}
	t.Run("reject_reintroduced_pending", checkPendingReintroduction)
	// Each requirement's entire expression must be witnessed within the
	// capture for its family. Never pool rows (or their keys) across tenants.
	// The first standing export after the cold census poll and the dedicated
	// service-health and report-source-gap captures stay intact during unrelated removal controls.
	census := captureMainCensus(t, metricFrames, start.Add(5*time.Minute))
	serviceHealth := captureMainServiceHealth(t, raw, start)
	reportGapFrames := captureReportSourceGap(t)
	reportGap, err := observed(catalogue, fixtureTenant, reportGapFrames, nil)
	if err != nil {
		t.Fatal(err)
	}
	defenderAlerts := captureDefenderAlerts(t, catalogue)
	audit, queryAudit, activityAudit := captureAuditCatalogue(t, catalogue)
	devices := captureDeviceInputs(t, catalogue)
	directory, reducedDirectory := captureDirectory(t, catalogue, start)
	risk := captureEntraRisk(t, catalogue)
	network := captureBlockedTraffic(t, catalogue)
	blockedInputs := network.fixtureWitness(catalogue, directoryTenant)
	directoryInputs := directory.fixtureWitness(catalogue, directoryTenant)
	riskInputs := risk.fixtureWitness(catalogue, riskTenant)
	queryInputs := queryAudit.fixtureWitness(catalogue, fixtureTenant)
	activityInputs := activityAudit.fixtureWitness(catalogue, fixtureTenant)
	healthWitnessFor := func(c capture) inputWitness {
		existing := census.witness(catalogue, fixtureTenant, census.hasTenantOption, c.fixtureWitness(catalogue, fixtureTenant))
		existing = serviceHealth.witness(catalogue, fixtureTenant, serviceHealth.hasTenantOption, existing)
		existing = deviceWitness(catalogue, devices, reportGapWitness(catalogue, reportGap, existing))
		existing = withRiskCensus(risk, withDirectoryCensus(directory, defenderAlerts(existing)))
		primary := auditCatalogueWitness(audit, existing)
		// Only try a second complete capture for a missing dashboard input.
		// Each attempt binds its picker to its own tenant and poll window.
		return func(r requirement) (bool, error) {
			if ok, err := primary(r); r.expr == nil || ok || err != nil {
				return ok, err
			}
			switch r.signal.family {
			case "entra-signin":
				if blockedTrafficRequirement(r) {
					return blockedInputs(r)
				}
			case "entra-directory":
				return directoryInputs(r)
			case "entra-risk":
				return riskInputs(r)
			case "m365-audit":
				return queryInputs(r)
			case "selfobs-exporter":
				if r.signal.name == "graph2otel.o365activity.http.client.request.duration" {
					return activityInputs(r)
				}
			}
			return false, nil
		}
	}
	healthWitness := memoWitness(healthWitnessFor(inventory))
	// Model an explicit Call ID text input from one captured original call.
	roster := originalCallRoster(voiceLogs, voiceTenant, "")
	if len(roster.Records) == 0 {
		t.Fatal("no same-collection original Teams call, stream and user roster")
	}
	callID := voiceText(roster.Records[0], "call_id")
	siteInputs := captureTeamsSiteInputs(t, catalogue, voiceStart)
	queueInputs := captureMainQueueInventory(t)
	voiceWitnessFor := func(logs []otlp.LogResource, capture capture) inputWitness {
		bound := capture.withBindings(catalogue, siteInputs, voiceTenant, capture.witness)
		selected := withTeamsCallRoster(catalogue, logs, voiceTenant, callID, bound)
		existing := withTeamsSitePickers(catalogue, siteInputs, selected)
		return queueInputs.witness(catalogue, voiceTenant, existing)
	}
	voiceWitness := memoWitness(voiceWitnessFor(voiceLogs, voice))
	var covered []string
	witness := jointWitness(healthWitness, voiceWitness)
	problems := checkPending(pending, reqs, func(r requirement) (bool, error) {
		yes, err := witness(r)
		if yes {
			covered = append(covered, r.id)
		}
		return yes, err
	})
	shapes := make([]captureShape, 0, len(inventory.shapes))
	var multiDay bool
	for _, k := range slices.Sorted(maps.Keys(inventory.shapes)) {
		shape := inventory.shapes[k]
		shapes = append(shapes, shape)
		if shape.Signal == "graph2otel.collector.expected_interval" && shape.Last.Sub(shape.First) >= 48*time.Hour {
			multiDay = true
		}
	}
	if !multiDay {
		t.Error("scheduled collector interval did not span more than one day of emitted sample time")
	}
	var voiceShapes []captureShape
	for _, k := range slices.Sorted(maps.Keys(voice.shapes)) {
		voiceShapes = append(voiceShapes, voice.shapes[k])
	}
	var deviceShapes []captureShape
	for _, k := range slices.Sorted(maps.Keys(devices.shapes)) {
		deviceShapes = append(deviceShapes, devices.shapes[k])
	}
	manifest, err := json.Marshal(struct {
		Start, End   time.Time
		Shapes       []captureShape
		VoiceShapes  []captureShape
		DeviceShapes []captureShape
		Covered      []string
	}{start, end, shapes, voiceShapes, deviceShapes, covered})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("graph2otel offline input evidence: fixture_sha256=%x manifest_sha256=%x %s", sha256.Sum256(raw), sha256.Sum256(manifest), manifest)
	for _, err := range problems {
		t.Error(err)
	}
	if t.Failed() {
		t.FailNow()
	}
	t.Run("report_archive_bytes", func(t *testing.T) { checkReportArchive(t, start, metricFrames, logFrames) })
	checkMainExporter(t, catalogue, reqs, metricFrames, inventory, witness, healthWitnessFor)
	checkMainBindings(t, catalogue, reqs, inventory, devices, directory, risk, network, queryAudit)
	checkPartialEvents(t, catalogue, inventory, risk)
	checkDeviceInputs(t, catalogue, devices, inventory, pending, reqs, witness)
	checkDirectoryRemoval(t, pending, reqs, witness, reducedDirectory)
	checkEntraCensusRemoval(t, pending, reqs, witness, risk, inventory, catalogue)
	t.Run("office", func(t *testing.T) { checkOffice(t, catalogue, reqs, metricFrames, logFrames) })
	checkMessageTrace(t, catalogue, reqs, metricFrames, logFrames, end)
	checkEntraActivityClocks(t, start, end, logFrames)
	checkEntraActivityRemovals(t, catalogue, inventory, pending, reqs, voiceWitness, healthWitnessFor, network)
	checkCompletedSourceCapture(t, start, metricFrames, logFrames)
	checkVoiceInputJoins(t, voiceStart, voiceInputClocks(t, voiceStart, voiceLogs))
	checkVoiceInputValues(t, voiceStart, voiceMetrics)
	checkActualVoiceClockErrors(t, catalogue, voiceLogs)
	checkVoiceRemovals(t, catalogue, voiceMetrics, voiceLogs, voice, pending, reqs, healthWitness, voiceWitnessFor)
	checkBoundInputs(t, catalogue, reqs, inventory.observation, voice.observation, siteInputs)
	checkTeamsSitePickerRemovals(t, catalogue, pending, reqs, witness, siteInputs)
	checkTeamsCallRosterRemovals(t, catalogue, pending, reqs, witness, roster, callID)
	checkMainNetworkRemovals(t, catalogue, pending, reqs, witness, metricFrames)
	checkMainQueueRemovals(t, catalogue, pending, reqs, witness, queueInputs)
	checkMainCensusRemovals(t, catalogue, pending, reqs, witness, census, queueInputs)
	checkMainServiceHealthRemovals(t, catalogue, pending, reqs, witness, serviceHealth, queueInputs)
	checkReportWatermarkRemoval(t, catalogue, pending, reqs, witness, reportGapFrames)
	checkReportGapErrorRemoval(t, catalogue, pending, reqs, witness, reportGapFrames)

	t.Run("detected_licence_tier", func(t *testing.T) {
		const metric = "graph2otel.tenant.license_tier"
		const panel = "dashboard/teams/panel-4115/A/metric/" + metric
		for _, frame := range metricFrames {
			for _, m := range frame.Metrics {
				if m.Name == metric && (len(m.Numbers) != 1 || m.Numbers[0].Value != 1 || !maps.Equal(m.Numbers[0].Attrs, map[string]any{"tenant_id": fixtureTenant, "tier": "entra_p1"})) {
					t.Fatalf("unexpected directory licence capability: %+v", m)
				}
			}
		}
		without := inventory.withoutInstrument(catalogue, metric)
		removed := jointWitness(healthWitnessFor(without), voiceWitness)
		want := map[string]bool{"catalogue/metric/" + metric: true, panel: true}
		for _, r := range reqs {
			if !want[r.id] {
				continue
			}
			if ok, err := witness(r); !ok || err != nil {
				t.Fatalf("%s: expected premium licence witness, got %v, %v", r.id, ok, err)
			}
			if ok, err := removed(r); ok || err != nil {
				t.Fatalf("%s: removing the licence gauge left %v, %v", r.id, ok, err)
			}
			delete(want, r.id)
		}
		if len(want) > 0 {
			t.Fatalf("missing licence requirements %v", want)
		}
	})

	t.Run("actual_emitted_item_removal", func(t *testing.T) {
		const metric = "graph2otel.collector.expected_interval"
		var affected []requirement
		for _, req := range reqs {
			if req.signal.name != metric {
				continue
			}
			yes, err := witness(req)
			if err != nil {
				t.Fatal(err)
			}
			if yes {
				affected = append(affected, req)
			}
		}
		// Verify the removal against the complete ratchet (the remaining pending IDs
		// are still valid), using the exact inventory that went green immediately above.
		if len(affected) == 0 {
			t.Fatal("no witness for the scheduled collector interval")
		}
		without := inventory.withoutInstrument(catalogue, metric)
		problems := checkPending(pending, reqs, jointWitness(healthWitnessFor(without), voiceWitness))
		if len(problems) != len(affected) {
			t.Fatalf("removed one instrument: got %v across %d affected requirements", problems, len(affected))
		}
		for i, req := range affected {
			msg := problems[i].Error()
			if !strings.Contains(msg, req.id) || !strings.Contains(msg, "uncovered and not pending") || req.title != "" && !strings.Contains(msg, req.title) {
				t.Fatalf("removed instrument not diagnosed in context: %s", msg)
			}
			t.Logf("removal correctly failed: %s", msg)
		}
	})

	t.Run("actual_emitted_log_removal", func(t *testing.T) {
		const event = "teams.network_region"
		without := inventory.withoutEvents(event)
		problems := checkPending(pending, reqs, jointWitness(healthWitnessFor(without), voiceWitness))
		want := []string{"catalogue/log/teams.network_region", "dashboard/teams/panel-4101/A/log/teams.network_region (Network regions)"}
		if len(problems) != len(want) {
			t.Fatalf("removed one named event: got %v", problems)
		}
		for i, prefix := range want {
			msg := problems[i].Error()
			if !strings.HasPrefix(msg, prefix+": uncovered and not pending") {
				t.Fatalf("removed event not diagnosed in context: %s", msg)
			}
			t.Logf("log removal correctly failed: %s", msg)
		}
	})

	t.Run("actual_completed_source_and_startup_removal", func(t *testing.T) {
		without := inventory.withoutInstrument(catalogue, "graph2otel.collection.outcomes").
			withoutEvents("graph2otel.startup", "m365.service_health_post")
		problems := checkPending(pending, reqs, jointWitness(healthWitnessFor(without), voiceWitness))
		want := []string{
			"catalogue/metric/graph2otel.collection.outcomes",
			"catalogue/log/graph2otel.startup",
			"dashboard/teams/panel-1041/A/log/graph2otel.startup (graph2otel process starts)",
			"dashboard/teams/panel-4114/A/log/m365.service_health_post (Service health issue posts)",
			"dashboard/main/panel-488/A/metric/graph2otel.collection.outcomes (Collector run rate by reconciled result)",
			"dashboard/main/panel-551/A/log/graph2otel.startup (Starts, versions and configuration fingerprints)",
			"dashboard/main/annotation/0/log/graph2otel.startup (graph2otel starts, versions and config changes)",
		}
		if len(problems) != len(want) {
			t.Fatalf("removed completed-source and startup items: got %v", problems)
		}
		for i, prefix := range want {
			msg := problems[i].Error()
			if !strings.HasPrefix(msg, prefix+": uncovered and not pending") {
				t.Fatalf("removed item not diagnosed in context: %s", msg)
			}
			t.Logf("completed-source or startup removal correctly failed: %s", msg)
		}
	})
}

type inputWitness func(requirement) (bool, error)

func jointWitness(health, voice inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		switch r.signal.family {
		case "teams-calls", "teams-call-metrics", "teams-pstn", "teams-voiceapps", "teams-phone":
			return voice(r)
		default:
			return health(r)
		}
	}
}

// Removal controls reuse only the untouched tenant's verdicts.
func memoWitness(witness inputWitness) inputWitness {
	type verdict struct {
		covered bool
		err     error
	}
	seen := map[string]verdict{}
	return func(r requirement) (bool, error) {
		v, ok := seen[r.id]
		if !ok {
			v.covered, v.err = witness(r)
			seen[r.id] = v
		}
		return v.covered, v.err
	}
}

func checkCompletedSourceCapture(t *testing.T, start time.Time, metrics []otlp.MetricResource, logs []otlp.LogResource) {
	t.Helper()
	for _, source := range []struct {
		collector, transport string
		interval             time.Duration
	}{
		{"teams.network_topology", "teams_admin", time.Hour},
		{"defender.exposure_graph", "graph", 6 * time.Hour},
		{"defender.oauth_app", "graph", 6 * time.Hour},
		{"defender.secure_config", "graph", 6 * time.Hour},
		{"defender.software_inventory", "graph", 6 * time.Hour},
		{"defender.vulnerabilities", "graph", 6 * time.Hour},
		{"m365.teams_usage", "graph", 6 * time.Hour},
		{"m365.servicehealth", "graph", 15 * time.Minute},
	} {
		// One initial completion, one cached export and the next due completion.
		want := map[time.Time]float64{start: 1, start.Add(5 * time.Minute): 1, start.Add(source.interval): 2}
		seen := map[time.Time]bool{}
		for _, frame := range metrics {
			for _, metric := range frame.Metrics {
				if metric.Name != "graph2otel.collection.outcomes" {
					continue
				}
				for _, p := range metric.Numbers {
					count, due := want[p.Time]
					if !due || p.Attrs["io.m7kni.exporter.collector.name"] != source.collector {
						continue
					}
					if seen[p.Time] || p.Value != count || !p.Start.Equal(start) || p.Attrs["result"] != "success" || p.Attrs["ingest_transport"] != source.transport {
						t.Fatalf("%s at %s: wrong source, duplicate or incorrect completed run count (got %g, want %g)", source.collector, p.Time, p.Value, count)
					}
					seen[p.Time] = true
				}
			}
		}
		if len(seen) != len(want) {
			t.Fatalf("%s: missing native completed run points, observed %v", source.collector, seen)
		}
		t.Logf("completed source %s: native counts 1/1/2 at start, +5m and +%s", source.collector, source.interval)
	}
	checkStartup(t, fixtureTenant, start, logs)
}

func checkStartup(t *testing.T, tenant string, start time.Time, logs []otlp.LogResource) {
	t.Helper()
	var startups int
	for _, frame := range logs {
		for _, record := range frame.Records {
			if record.EventName != "graph2otel.startup" {
				continue
			}
			startups++
			if _, hasTransport := record.Attrs["ingest_transport"]; hasTransport || record.Attrs["tenant_id"] != tenant ||
				!record.Time.Equal(start) || !record.ObservedTime.Equal(start) || record.Severity != otlp.SeverityInfo {
				t.Fatal("startup record did not retain the source process-start clock and undecorated INFO envelope")
			}
		}
	}
	if startups != 1 {
		t.Fatalf("expected one startup across all exports, got %d", startups)
	}
}

func withoutMetric(frames []otlp.MetricResource, name string) []otlp.MetricResource {
	out := slices.Clone(frames)
	for i := range out {
		out[i].Metrics = slices.DeleteFunc(slices.Clone(out[i].Metrics), func(m otlp.Metric) bool { return m.Name == name })
	}
	return out
}

func withoutEvent(frames []otlp.LogResource, name string) []otlp.LogResource {
	out := slices.Clone(frames)
	for i := range out {
		out[i].Records = slices.DeleteFunc(slices.Clone(out[i].Records), func(record otlp.LogRecord) bool { return record.EventName == name })
	}
	return out
}

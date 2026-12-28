// SPDX-License-Identifier: AGPL-3.0-only

package mdca_test

import (
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/graph2otel/mdca"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type log struct {
	transport common.Transport
	otlp.LogRecord
}

type capture struct {
	common.Emitter
	logs    []log
	metrics []otlp.Metric
}

func (c *capture) Log(transport common.Transport, record otlp.LogRecord) {
	c.logs = append(c.logs, log{transport, record})
}

func (c *capture) Metric(metric otlp.Metric)        { c.metrics = append(c.metrics, metric) }
func (*capture) CollectorInterval(common.Collector) {}

func TestDiscoveryPolls(t *testing.T) {
	if off, err := (mdca.Config{}).Build(""); err != nil || off.Emit != nil || len(off.Collectors)+len(off.Signals) != 0 {
		t.Fatalf("disabled family contributed signals or collectors: %+v, %v", off, err)
	}
	users := 120
	world, err := common.NewWorld("mdca-test", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	on, err := (mdca.Config{Enabled: true}).Build(world.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	wantCollectors := []common.Collector{
		{Name: "mdca.cloud_discovery", Transport: common.TransportGraph, Interval: time.Hour},
		{Name: "mdca.discovery_parse", Transport: common.TransportMDCA, Interval: 10 * time.Minute},
	}
	if !slices.Equal(on.Collectors, wantCollectors) {
		t.Errorf("collectors = %+v, want %+v", on.Collectors, wantCollectors)
	}

	start := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	var lastSuccess, lastParsePoll time.Time
	var lastTransactions, lastApps float64
	var lastCategories, lastRisks map[string]float64
	var lastFiles float64
	var streamID string
	queued := map[string]time.Time{}
	completed := map[string]bool{}
	counts := map[string]float64{}
	seriesStart := map[string]time.Time{}
	seenMetrics := map[string]string{}
	seenLogKeys := map[string]map[string]bool{}
	var previousIDs []string
	var sawFailure, sawJoinedStates, sawOmittedRisk, sawDomainCap bool
	var latestUpload time.Time
	var sawEmptyParsePoll bool
	for minute := range 8 * 24 * 60 {
		at := start.Add(time.Duration(minute) * time.Minute)
		var out capture
		tick := &common.Tick{World: world, Now: at, Emitter: &out, Polls: &common.PollBatch{}}
		if err := on.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if minute%10 != 0 && len(out.logs) != 0 {
			t.Fatalf("off-grid log at %v", at)
		}
		categories, risks := map[string]float64{}, map[string]float64{}
		var graphIDs []string
		var streamAttrs map[string]any
		var parseRows int
		for _, event := range out.logs {
			attrs := event.Attrs
			if seenLogKeys[event.EventName] == nil {
				seenLogKeys[event.EventName] = map[string]bool{}
			}
			for k := range attrs {
				seenLogKeys[event.EventName][k] = true
			}
			switch event.EventName {
			case "mdca.discovery_stream", "mdca.discovered_app":
				if event.transport != common.TransportGraph || !event.Time.IsZero() || event.Severity != otlp.SeverityInfo || minute%60 != 0 {
					t.Fatalf("invalid Graph snapshot at %v: %+v", at, event)
				}
				if event.EventName == "mdca.discovery_stream" {
					streamAttrs = attrs
					if streamID == "" {
						streamID = attrs["id"].(string)
					}
					if attrs["id"] != streamID || attrs["is_snapshot_report"] != "false" || attrs["anonymize_user_data"] != "true" || attrs["apps_truncated"] != "false" {
						t.Fatalf("bad stream identity or boolean wire values: %v", attrs)
					}
					continue
				}
				if sid := attrs["stream_id"]; streamID != "" && sid != streamID {
					t.Fatalf("app belongs to %v, want %s", sid, streamID)
				}
				graphIDs = append(graphIDs, attrs["id"].(string))
				categories[attrs["category"].(string)]++
				if risk, ok := attrs["risk_score"].(float64); ok {
					band := "critical"
					switch {
					case risk <= 3:
						band = "low"
					case risk <= 6:
						band = "medium"
					case risk <= 8:
						band = "high"
					}
					if attrs["risk_band"] != band {
						t.Fatalf("risk mismatch: %v", attrs)
					}
					risks[band]++
				} else {
					if _, ok := attrs["risk_band"]; ok {
						t.Fatal("band without a score")
					}
					sawOmittedRisk = true
				}
				if domains, ok := attrs["domains"].(string); ok {
					list := strings.Split(domains, ",")
					count := int(attrs["domain_count"].(float64))
					if len(list) != min(count, 50) || attrs["domains_truncated"] != strconv.FormatBool(count > 50) {
						t.Fatalf("bad domain cap: %v", attrs)
					}
					sawDomainCap = sawDomainCap || count > 50
					for _, domain := range list {
						if !strings.HasSuffix(domain, ".example") {
							t.Fatalf("non-reserved domain: %q", domain)
						}
					}
				} else if attrs["domain_count"] != nil || attrs["domains_truncated"] != "false" {
					t.Fatalf("absent domains presented as a measurement: %v", attrs)
				}
				if attrs["user_count"].(float64) > float64(len(world.Users)) || attrs["transactions_count"].(float64) <= 0 {
					t.Fatalf("bad population or traffic: %v", attrs)
				}
			case "mdca.discovery_parse":
				parseRows++
				if event.transport != common.TransportMDCA || event.Time.IsZero() || event.Time.After(at.Add(-5*time.Minute)) || (streamID != "" && attrs["input_stream_id"] != streamID) {
					t.Fatalf("bad governance event at %v: %+v", at, event)
				}
				id := attrs["id"].(string)
				if completed[id] {
					t.Fatalf("completed task replayed: %s", id)
				}
				if attrs["state"] == "pending" {
					if !queued[id].IsZero() || len(attrs) != 3 || event.Body != "Cloud Discovery parse queued" || event.Severity != otlp.SeverityInfo {
						t.Fatalf("bad queued task: %+v", event)
					}
					queued[id] = event.Time
					latestUpload = event.Time
					continue
				}
				if attrs["state"] != "completed" {
					t.Fatalf("unexpected task state: %v", attrs)
				}
				completed[id] = true
				if created := queued[id]; !created.IsZero() {
					if delay := event.Time.Sub(created); delay <= 0 || delay > 16*time.Minute {
						t.Fatalf("bad verdict delay: %s", delay)
					}
					sawJoinedStates = true
				} else if minute != 0 {
					t.Fatalf("missing queued twin for %s", id)
				}
				success := attrs["is_success"].(bool)
				template := attrs["template"].(string)
				counts[template+":"+strconv.FormatBool(success)]++
				if success {
					if template != "REPOOPER_COMPLETION_STATUS_BASELOGPARSER_PARSED_LOG_FILE_ALL_RELEVANT" || event.Body != "Cloud Discovery parse succeeded" || event.Severity != otlp.SeverityInfo {
						t.Fatalf("bad success: %+v", event)
					}
					lastSuccess = event.Time
					lastTransactions, _ = strconv.ParseFloat(attrs["transactions_count"].(string), 64)
					lastApps, _ = strconv.ParseFloat(attrs["cloud_services_count"].(string), 64)
					if lastTransactions < lastApps || lastApps <= 0 {
						t.Fatalf("bad counts: %v", attrs)
					}
				} else {
					if template != "REPOOPER_COMPLETION_STATUS_BASELOGPARSER_UNEXPECTED_FORMAT" || event.Body != "Cloud Discovery parse FAILED" || event.Severity != otlp.SeverityError || len(attrs) != 5 {
						t.Fatalf("bad failure: %+v", event)
					}
					sawFailure = true
				}
			default:
				t.Fatalf("unknown event %q", event.EventName)
			}
		}
		var wantPolls []common.CompletedPoll
		if minute%60 == 0 {
			wantPolls = append(wantPolls, common.CompletedPoll{
				Collector: "mdca.cloud_discovery", Finished: at, Result: common.PollSuccess,
			})
		}
		if minute%10 == 0 {
			lastParsePoll = at
			result := common.PollSuccess
			if parseRows == 0 {
				result = common.PollEmpty
				sawEmptyParsePoll = true
			}
			wantPolls = append(wantPolls, common.CompletedPoll{
				Collector: "mdca.discovery_parse", Finished: at, Result: result, Watermark: &latestUpload,
			})
		}
		if got := tick.Polls.Completed(); !reflect.DeepEqual(got, wantPolls) {
			t.Fatalf("MDCA poll completions at %v: got %+v, want %+v", at, got, wantPolls)
		}
		if minute%60 == 0 {
			if len(graphIDs) == 0 || streamAttrs["apps_discovered"] != float64(len(graphIDs)) || (previousIDs != nil && !slices.Equal(previousIDs, graphIDs)) {
				t.Fatalf("missing or unstable Graph twins: %v, %v", graphIDs, streamAttrs)
			}
			previousIDs = graphIDs
			lastCategories, lastRisks = categories, risks
			lastFiles = streamAttrs["log_file_count"].(float64)
		}
		want := map[string]map[string]float64{
			"mdca.cloud_discovery.apps":            lastCategories,
			"mdca.cloud_discovery.apps.by_risk":    lastRisks,
			"mdca.cloud_discovery.streams":         {"false": 1},
			"mdca.cloud_discovery.log_files.total": {"": lastFiles},
			"mdca.cloud_discovery.apps_truncated":  {"": 0},
		}
		if !lastSuccess.IsZero() {
			want["mdca.discovery.parse.last_success.age"] = map[string]float64{streamID: lastParsePoll.Sub(lastSuccess).Seconds()}
			want["mdca.discovery.parse.transactions"] = map[string]float64{streamID: lastTransactions}
			want["mdca.discovery.parse.cloud_services"] = map[string]float64{streamID: lastApps}
		}
		if minute%10 == 0 && len(counts) > 0 {
			want["mdca.discovery.parse.tasks"] = counts
		}
		for _, metric := range out.metrics {
			key, unit := metricKeyUnit(t, metric.Name)
			seenMetrics[metric.Name] = metric.Unit
			if metric.Unit != unit {
				t.Fatalf("%s unit = %s, want %s", metric.Name, metric.Unit, unit)
			}
			values := map[string]float64{}
			for _, point := range metric.Numbers {
				series := ""
				if key != "" {
					series = point.Attrs[key].(string)
				}
				if !point.Time.Equal(at) || point.Attrs["ingest_transport"] != nil {
					t.Fatalf("bad point: %+v", point)
				}
				if metric.Name == "mdca.discovery.parse.tasks" {
					series = point.Attrs["template"].(string) + ":" + point.Attrs["is_success"].(string)
					if len(point.Attrs) != 3 || point.Attrs["input_stream_id"] != streamID || metric.Kind != otlp.MetricSum || !metric.Monotonic || metric.Temporality != otlp.TemporalityCumulative || point.Start.IsZero() || point.Start.After(at) {
						t.Fatalf("bad counter: %+v, %+v", metric, point)
					}
					if before := seriesStart[series]; !before.IsZero() && !point.Start.Equal(before) {
						t.Fatalf("counter start changed: %s", series)
					}
					seriesStart[series] = point.Start
				} else if metric.Kind != otlp.MetricGauge || !point.Start.IsZero() || len(point.Attrs) != min(len(key), 1) {
					t.Fatalf("bad gauge: %+v, %+v", metric, point)
				}
				if _, exists := values[series]; exists {
					t.Fatalf("duplicate point for %s: %s", metric.Name, series)
				}
				values[series] = point.Value
			}
			if !maps.Equal(values, want[metric.Name]) {
				t.Fatalf("%s = %v, want %v", metric.Name, values, want[metric.Name])
			}
			delete(want, metric.Name)
		}
		if len(want) != 0 {
			t.Fatalf("at %v missing metrics %v", at, want)
		}
		if minute == 1 {
			for _, replay := range []time.Time{at, start} {
				var out capture
				tick := &common.Tick{World: world, Now: replay, Emitter: &out, Polls: &common.PollBatch{}}
				if err := on.Emit(t.Context(), tick); err != nil {
					t.Fatal(err)
				}
				if len(out.logs)+len(out.metrics)+len(tick.Polls.Completed()) != 0 {
					t.Fatalf("duplicate or backdated observations at %v: %+v, polls %+v", replay, out, tick.Polls.Completed())
				}
			}
		}
	}
	if !sawEmptyParsePoll {
		t.Error("no completed parse poll with an empty event window")
	}
	if len(seenMetrics) != 9 || !sawFailure || !sawJoinedStates || !sawOmittedRisk || !sawDomainCap {
		t.Fatalf("incomplete witness: %v, failure=%v states=%v omitted risk=%v capped domains=%v", seenMetrics, sawFailure, sawJoinedStates, sawOmittedRisk, sawDomainCap)
	}
	wantLogKeys := map[string]string{
		"mdca.discovered_app":   "category display_name domain_count domains domains_truncated download_bytes id ip_address_count last_seen_date_time risk_band risk_score stream_display_name stream_id tags transactions_count upload_bytes user_count",
		"mdca.discovery_stream": "anonymize_machine_data anonymize_user_data apps_discovered apps_truncated created_date_time display_name id is_snapshot_report last_data_received_date_time last_modified_date_time log_file_count supported_entity_types supported_traffic_types",
		"mdca.discovery_parse":  "cloud_services_count id input_stream_id is_success state template transactions_count",
	}
	for event, keys := range wantLogKeys {
		if got := slices.Sorted(maps.Keys(seenLogKeys[event])); !slices.Equal(got, strings.Fields(keys)) {
			t.Errorf("%s attributes = %v, want %s", event, got, keys)
		}
	}
}

func TestPassiveProjectionRejectsOtherTenant(t *testing.T) {
	makeWorld := func(id string) *common.World {
		t.Helper()
		world, err := common.NewWorld("mdca-same-seed", common.TenantConfig{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		return world
	}
	bound := makeWorld("aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa")
	foreign := makeWorld("bbbbbbbb-bbbb-8bbb-abbb-bbbbbbbbbbbb")
	if _, err := mdca.NewPassiveProjection(""); err == nil {
		t.Error("accepted an empty tenant ID")
	}
	family, err := mdca.NewPassiveProjection(bound.TenantID)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC)
	for i, tc := range []struct {
		world *common.World
		ok    bool
	}{{foreign, false}, {nil, false}, {bound, true}, {foreign, false}, {nil, false}} {
		var out capture
		err := family.Emit(t.Context(), &common.Tick{World: tc.world, Now: at.Add(time.Duration(i) * time.Hour), Emitter: &out})
		if tc.ok != (err == nil) || tc.ok != (len(out.logs) > 0) || (!tc.ok && len(out.metrics) != 0) {
			t.Fatalf("step %d: err=%v logs=%d metrics=%d", i, err, len(out.logs), len(out.metrics))
		}
	}
}

func metricKeyUnit(t *testing.T, name string) (string, string) {
	t.Helper()
	switch name {
	case "mdca.cloud_discovery.apps":
		return "category", "{app}"
	case "mdca.cloud_discovery.apps.by_risk":
		return "risk_band", "{app}"
	case "mdca.cloud_discovery.streams":
		return "is_snapshot_report", "{stream}"
	case "mdca.cloud_discovery.log_files.total":
		return "", "{file}"
	case "mdca.cloud_discovery.apps_truncated":
		return "", "{stream}"
	case "mdca.discovery.parse.last_success.age":
		return "input_stream_id", "s"
	case "mdca.discovery.parse.transactions", "mdca.discovery.parse.cloud_services", "mdca.discovery.parse.tasks":
		return "input_stream_id", "1"
	default:
		t.Fatalf("unknown metric %s", name)
		return "", ""
	}
}

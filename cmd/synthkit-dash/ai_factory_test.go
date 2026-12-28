// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/blueprint"
	"github.com/rknightion/synthkit/internal/core/coretest"
	"github.com/rknightion/synthkit/internal/dashgen"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const factoryBlueprint = "../../blueprints/ai-factory.yaml"

// TestAIFactoryViews checks the CLI output against the same series exercised by
// runner.TestAIFactoryIncidents. Its seven scheduled windows prove the changes.
// Capture label values too, since a dump alone cannot detect a wrong BMC suffix.
func TestAIFactoryViews(t *testing.T) {
	e := load(t, generated(t, factoryBlueprint))
	samples := factorySamples(t)
	views := map[string][]string{
		"overview": {"devicestatus", "runai_allocated_gpu_count_per_gpu"},
		"jobs":     {"runai_requested_gpus_per_workload", "slurm_jobs_running", "rf_summary_metrics_power"},
		"gpu":      {"DCGM_FI_DEV_SM_CLOCK", "DCGM_FI_DEV_GPU_TEMP"},
		"node":     {"redfish_health", "devicestatus", "redfish_temperature"},
		"storage":  {"vast_view_metrics_ViewMetrics_read_md_latency_sum", "vast_view_metrics_ViewMetrics_read_md_latency_count"},
		"fabric":   {"rf_summary_metrics_power", `source_type="syslog"`},
		"nvl72":    {"nmxm_domain_health_count", "nmxm_gpu_health_count"},
		"support":  {`unit="kernel"`, `source_type="idrac"`},
		"pipeline": {"otelcol_exporter_queue_size", "otelcol_exporter_send_failed_metric_points_total"},
	}
	wantVars := []string{"cluster", "fabric", "gpu", "job", "node", "platform", "project", "rack", "site", "storage_cluster"}
	for name, drivers := range views {
		t.Run(name, func(t *testing.T) {
			raw := e.tree["ai-factory-"+name+".json"]
			var doc struct {
				Spec struct {
					Tags  []string
					Links []struct {
						Type                              string
						Tags                              []string
						IncludeVars, KeepTime, AsDropdown bool
					}
					Variables []struct {
						Spec struct {
							Name        string
							SkipURLSync bool
							Query       json.RawMessage
						}
					}
				}
			}
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			spec := doc.Spec
			if len(spec.Links) != 1 {
				t.Fatalf("links: %+v", spec.Links)
			}
			link := spec.Links[0]
			if link.Type != "dashboards" || !link.IncludeVars || !link.KeepTime || !link.AsDropdown ||
				!slices.Equal(link.Tags, []string{"ai-factory-operations"}) || !slices.Contains(spec.Tags, link.Tags[0]) {
				t.Fatalf("broken cross-navigation: %+v, tags %v", link, spec.Tags)
			}
			var names []string
			for _, v := range spec.Variables {
				if len(v.Spec.Query) > 0 && v.Spec.Query[0] == '{' {
					var query struct {
						Group      string
						Datasource struct{ Name string }
						Spec       struct{ Query string }
					}
					if err := json.Unmarshal(v.Spec.Query, &query); err != nil {
						t.Fatal(err)
					}
					parts := regexp.MustCompile(`^label_values\((.+), (\w+)\)$`).FindStringSubmatch(query.Spec.Query)
					if parts == nil {
						t.Fatalf("invalid variable query %q", query.Spec.Query)
					}
					checkFactoryQuery(t, dashgen.Query{Expression: parts[1], DatasourceGroup: query.Group, DatasourceName: query.Datasource.Name}, samples, parts[2])
				}
				if !v.Spec.SkipURLSync {
					names = append(names, v.Spec.Name)
				}
			}
			slices.Sort(names)
			if !slices.Equal(names, wantVars) {
				t.Fatalf("URL variables: %v", names)
			}
			inv, err := dashgen.InventoryFromDashboard(raw)
			if err != nil {
				t.Fatal(err)
			}
			var expressions []string
			for _, p := range inv.Panels {
				if len(p.Queries) == 0 {
					t.Fatalf("no query for %s", p.ID)
				}
				for _, q := range p.Queries {
					checkFactoryQuery(t, q, samples)
					expressions = append(expressions, q.Expression)
				}
			}
			text := strings.Join(expressions, "\n")
			for _, driver := range drivers {
				if !strings.Contains(text, driver) {
					t.Errorf("missing %s", driver)
				}
			}
			if name == "nvl72" && strings.Contains(text, "DCGM_") {
				t.Error("DCGM is HGX only")
			}
		})
	}
}

func factorySamples(t *testing.T) map[string][]map[string]string {
	t.Helper()
	data, err := os.ReadFile(factoryBlueprint)
	if err != nil {
		t.Fatal(err)
	}
	windows, err := os.ReadFile("../../e2e/fixtures/ai-factory-incidents.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reg := runner.Catalog()
	res, err := blueprint.Load(append(data, windows...), reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := blueprint.ValidateSet([]*blueprint.Resolved{res}); err != nil {
		t.Fatal(err)
	}
	prom, logs := &coretest.MetricCapture{}, &coretest.LogCapture{}
	r := runner.New(runner.Sinks{Metrics: prom, Logs: logs, Traces: &coretest.TraceCapture{}, OTLPMetrics: otlp.NewMetrics("", "", "", true)}, reg, runner.Options{SendShards: 1, SendCapacity: 50000})
	if err := r.AddBlueprint(res); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := r.JoinQueues(ctx); err != nil {
			t.Error(err)
		}
	}()
	// Initial switch state, kernel Xid and the edge-triggered power supply event.
	for _, minute := range []int{0, 1, 9} {
		if err := r.RunOnce(t.Context(), time.Date(2026, 10, 3, 0, minute, 0, 0, time.UTC)); err != nil {
			t.Fatal(err)
		}
	}
	rows := map[string][]map[string]string{}
	for _, s := range prom.All() {
		rows[s.Name] = append(rows[s.Name], s.Labels)
	}
	for _, s := range logs.Streams {
		if len(s.Lines) > 0 {
			rows[""] = append(rows[""], s.Labels)
		}
	}
	return rows
}

// These templates use only literal and regex equality in braced selectors.
// Match each operand separately, including both sides of each latency ratio.
func checkFactoryQuery(t *testing.T, q dashgen.Query, rows map[string][]map[string]string, required ...string) {
	t.Helper()
	selection := strings.NewReplacer(
		"$cluster", "(ai-factory-pilot|compute-user)", "$node", "hgx-node-0000", "$gpu", "0",
		"$platform", "hgx", "$rack", "(hgx|nvl)", "$site", "site-a", "$fabric", "backend",
		"$storage_cluster", "storage-a", "$project", "serving", "$job", "serving-a",
	)
	expr := selection.Replace(q.Expression)
	selectors := regexp.MustCompile(`(\w*)\{([^}]+)\}`).FindAllStringSubmatch(expr, -1)
	if len(selectors) == 0 || strings.Contains(expr, "$") {
		t.Fatalf("unrecognised query: %s", expr)
	}
	for _, sel := range selectors {
		group := "prometheus"
		if sel[1] == "" {
			group = "loki"
		}
		if q.DatasourceGroup != group || q.DatasourceName != "target-"+group {
			t.Fatalf("wrong datasource: %+v", q)
		}
		candidates := slices.Clone(rows[sel[1]])
		for matcher := range strings.SplitSeq(sel[2], ",") {
			key, value, ok := strings.Cut(matcher, "=")
			if !ok {
				t.Fatal(matcher)
			}
			pattern := strings.Trim(strings.TrimPrefix(value, "~"), `"`)
			if !strings.HasPrefix(value, "~") {
				pattern = regexp.QuoteMeta(pattern)
			}
			re := regexp.MustCompile("^(" + pattern + ")$")
			candidates = slices.DeleteFunc(candidates, func(row map[string]string) bool {
				return row[key] == "" || !re.MatchString(row[key])
			})
		}
		for _, label := range required {
			candidates = slices.DeleteFunc(candidates, func(row map[string]string) bool { return row[label] == "" })
		}
		if len(candidates) == 0 {
			t.Errorf("no emitted sample for %s", sel[0])
		}
	}
}

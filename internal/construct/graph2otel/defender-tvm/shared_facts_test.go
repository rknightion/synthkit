// SPDX-License-Identifier: AGPL-3.0-only

package defendertvm_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	tvm "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-tvm"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capture struct {
	t          *testing.T
	logs       map[string][]otlp.LogRecord
	metrics    map[string]otlp.Metric
	collectors []common.Collector
}

func (c *capture) Log(transport common.Transport, r otlp.LogRecord) {
	c.t.Helper()
	if transport != common.TransportGraph || !r.Time.IsZero() {
		c.t.Fatal("a snapshot must be a Graph observation without source time")
	}
	c.logs[r.EventName] = append(c.logs[r.EventName], r)
}

func (c *capture) Metric(m otlp.Metric)                    { c.metrics[m.Name] = m }
func (c *capture) CollectorInterval(meta common.Collector) { c.collectors = append(c.collectors, meta) }
func (c *capture) StartupLog(otlp.LogRecord)               { c.t.Fatal("unexpected startup log") }
func (c *capture) ProcessMetric(otlp.Metric)               { c.t.Fatal("unexpected process metric") }
func (c *capture) SeriesTotal()                            { c.t.Fatal("unexpected process total") }

func TestSuppliedFactsProjectOnlySourcedIdentityFields(t *testing.T) {
	users := 48
	world, err := common.NewWorld("tvm-facts-test", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	devices, err := devicefacts.NewRoster(world, 5)
	if err != nil {
		t.Fatal(err)
	}
	// Supply a non-prefix cohort and omit one device registration observation.
	devices = []devicefacts.Device{devices[4], devices[1]}
	devices[1].EntraID = ""
	apps, err := directoryfacts.NewApplicationInventory(world)
	if err != nil {
		t.Fatal(err)
	}
	originalDevices, originalApps := slices.Clone(devices), slices.Clone(apps.Applications)
	originalApps[0].App.DisplayName = "Fictional Shared Application"
	originalApps[0].Principal.DisplayName = "Fictional Shared Principal"
	apps.Applications = originalApps[:1:1]
	wantApp := apps.Applications[0]
	f, err := (tvm.Config{Enabled: true}).BuildWithFacts(world.TenantID, devices, &apps)
	if err != nil {
		t.Fatal(err)
	}
	out := &capture{t: t, logs: map[string][]otlp.LogRecord{}, metrics: map[string]otlp.Metric{}}
	if err := f.Emit(t.Context(), &common.Tick{World: world, Now: time.Unix(600, 0), Emitter: out}); err != nil {
		t.Fatal(err)
	}
	byID, byName := map[string]devicefacts.Device{}, map[string]devicefacts.Device{}
	for _, d := range originalDevices {
		byID[string(d.DefenderID)], byName[d.Name] = d, d
	}
	seen := map[string]bool{}
	for _, r := range out.logs["defender.software"] {
		id, _ := r.Attrs["device_id"].(string)
		d, ok := byID[id]
		if !ok || r.Attrs["device_name"] != d.Name {
			t.Fatal("software did not use supplied hunting identity")
		}
		seen[id] = true
		if r.Attrs["os_platform"] != "Windows11" || r.Attrs["os_version"] != "10.0.26100" {
			t.Fatal("software must carry the Windows platform and build for its hunting identity")
		}
		if _, found := r.Attrs["aad_device_id"]; found {
			t.Fatal("software must not acquire an AadDeviceId projection")
		}
	}
	if len(seen) != len(devices) {
		t.Error("software did not cover the supplied cohort")
	}
	deviceNodes := 0
	principal, registration := false, false
	for _, r := range out.logs["defender.exposure_graph_node"] {
		a := r.Attrs
		// Pinned logKV joins every []string attribute into one comma-separated string.
		joinedIDs, idsOK := a["entity_ids"].(string)
		joinedKinds, kindsOK := a["entity_id_types"].(string)
		categories, categoriesOK := a["categories"].(string)
		if !idsOK || !kindsOK || !categoriesOK || categories == "" {
			t.Fatalf("exposure node lists must be joined strings: ids=%T types=%T categories=%T", a["entity_ids"], a["entity_id_types"], a["categories"])
		}
		ids, kinds := strings.Split(joinedIDs, ","), strings.Split(joinedKinds, ",")
		switch a["node_label"] {
		case "device":
			deviceNodes++
			if a["os_platform"] != "Windows11" || a["os_platform_friendly_name"] != "Windows11" || a["os_version_friendly_name"] != "24H2" {
				t.Fatal("graph device lost the Windows platform or release label")
			}
			if _, found := a["os_version"]; found {
				t.Error("graph device must not claim an unsupported OS version")
			}
			name, _ := a["device_name"].(string)
			d, ok := byName[name]
			if !ok {
				t.Fatal("exposure device node was not selected from the supplied roster")
			}
			if len(ids) != 1 || !slices.Equal(kinds, []string{"DeviceInventoryId"}) || len(ids[0]) != 40 || byID[ids[0]].Name != "" || a["device_id"] != nil {
				t.Fatal("graph device conflated its graph and hunting namespaces")
			}
			nodeID, _ := a["node_id"].(string)
			if len(nodeID) != 32 {
				t.Fatal("missing separate graph node identity")
			}
			value, present := a["aad_device_id"]
			if (d.EntraID == "" && present) || (d.EntraID != "" && value != string(d.EntraID)) {
				t.Fatal("exposure device registration must be sourced and optional")
			}
			if _, found := a["is_hybrid_azure_ad_joined"]; found {
				t.Fatal("registration does not establish hybrid join")
			}
		case "serviceprincipal":
			if a["account_enabled"] != "true" || categories != "application_identity,identities,identity" {
				t.Fatalf("pinned SetBool and category wire values: enabled=%#v categories=%q", a["account_enabled"], categories)
			}
			if a["app_id"] == string(wantApp.App.AppID) {
				principal = slices.Equal(kinds, []string{"AadObjectId"}) && slices.Equal(ids, []string{"tenantid=" + world.TenantID + ";objectid=" + string(wantApp.Principal.ObjectID)}) && a["node_name"] == wantApp.Principal.DisplayName
			}
		case "Microsoft Entra OAuth App":
			registration = registration || (slices.Equal(kinds, []string{"AadApplicationId"}) && slices.Equal(ids, []string{string(wantApp.App.AppID)}))
		}
	}
	if deviceNodes != len(devices) || !principal || !registration {
		t.Fatalf("wrong joined graph census: device nodes=%d, principal=%v, logical app=%v", deviceNodes, principal, registration)
	}
	// The non-prefix roster has no older viewer or corresponding bulletin.
	if len(out.logs) != 5 || len(out.logs["defender.exposure_graph_edge"]) != 1 || len(out.logs["defender.secure_config"]) != 2 || len(out.logs["defender.vulnerability"]) != 0 {
		t.Fatal("expected software, configuration, graph nodes, one app edge and OAuth inventory")
	}
	seenApp := false
	for _, r := range out.logs["defender.oauth_app"] {
		if r.Attrs["app_name"] == wantApp.App.DisplayName {
			seenApp = true
			permissions, _ := r.Attrs["permission_values"].(string)
			if consented := r.Attrs["admin_consented"]; (consented != "true" && consented != "false") || r.Attrs["is_verified_publisher"] != "false" ||
				permissions == "" || r.Attrs["permissions_count"] != float64(len(strings.Split(permissions, ","))) {
				t.Errorf("pinned OAuth wire values: consented=%#v verified=%#v permissions=%#v", consented, r.Attrs["is_verified_publisher"], r.Attrs["permission_values"])
			}
			if r.Attrs["oauth_app_id"] == r.Attrs["service_principal_id"] {
				t.Error("OAuth app and principal inventory keys must differ")
			}
			for _, key := range []string{"oauth_app_id", "service_principal_id"} {
				id, _ := r.Attrs[key].(string)
				if id == "" || id == string(wantApp.App.AppID) || id == string(wantApp.App.ObjectID) || id == string(wantApp.Principal.ObjectID) {
					t.Errorf("OAuth %s used an unsupported directory alias or omitted its inventory key", key)
				}
			}
		}
	}
	if !seenApp || !slices.Equal(devices, originalDevices) || !slices.Equal(apps.Applications, []directoryfacts.ApplicationPair{wantApp}) {
		t.Fatal("missing OAuth observation or mutated shared facts")
	}
}

func TestSharedFactsRejectOtherTenant(t *testing.T) {
	makeWorld := func(id string) *common.World {
		t.Helper()
		w, err := common.NewWorld("same-seed", common.TenantConfig{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	a := makeWorld("aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa")
	b := makeWorld("bbbbbbbb-bbbb-8bbb-abbb-bbbbbbbbbbbb")
	apps, err := directoryfacts.NewApplicationInventory(a)
	if err != nil {
		t.Fatal(err)
	}
	devices, err := devicefacts.NewRoster(a, 1)
	if err != nil {
		t.Fatal(err)
	}
	cfg := tvm.Config{Enabled: true}
	if _, err := cfg.BuildWithFacts(b.TenantID, nil, &apps); err == nil {
		t.Error("accepted another tenant's application inventory")
	}
	f, err := cfg.BuildWithFacts(a.TenantID, devices, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := &capture{t: t, logs: map[string][]otlp.LogRecord{}, metrics: map[string]otlp.Metric{}}
	if err := f.Emit(t.Context(), &common.Tick{World: b, Now: time.Unix(600, 0), Emitter: out}); err == nil || len(out.logs) != 0 || len(out.metrics) != 0 || len(out.collectors) != 0 {
		t.Fatal("emitted a snapshot with another tenant's bound device facts")
	}
}

func TestBoundEmptyFactsDoNotCreateUnobservedInventory(t *testing.T) {
	w, err := common.NewWorld("tvm-empty-facts", common.TenantConfig{})
	if err != nil {
		t.Fatal(err)
	}
	f, err := (tvm.Config{Enabled: true}).BuildWithFacts(w.TenantID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := &capture{t: t, logs: map[string][]otlp.LogRecord{}, metrics: map[string]otlp.Metric{}}
	tick := &common.Tick{World: w, Now: time.Unix(600, 0), Emitter: out, Polls: &common.PollBatch{}}
	if err := f.Emit(t.Context(), tick); err != nil {
		t.Fatal(err)
	}
	if len(out.logs) != 0 || len(out.metrics) != 0 {
		t.Fatal("emitted inventory without supplied facts")
	}
	want := []common.Collector{
		{Name: "defender.exposure_graph", Transport: common.TransportGraph, Interval: 6 * time.Hour},
		{Name: "defender.oauth_app", Transport: common.TransportGraph, Interval: 6 * time.Hour},
		{Name: "defender.secure_config", Transport: common.TransportGraph, Interval: 6 * time.Hour},
		{Name: "defender.software_inventory", Transport: common.TransportGraph, Interval: 6 * time.Hour},
		{Name: "defender.vulnerabilities", Transport: common.TransportGraph, Interval: 6 * time.Hour},
	}
	polls := tick.Polls.Completed()
	if len(polls) != len(want) {
		t.Fatalf("got %d empty completions", len(polls))
	}
	for i, p := range polls {
		if p.Collector != want[i].Name || p.Result != common.PollEmpty || p.Finished != tick.Now || p.Watermark != nil {
			t.Errorf("invalid empty completion %+v", p)
		}
	}
	if !slices.Equal(f.Collectors, want) || !slices.Equal(out.collectors, want) {
		t.Fatal("missing explicit family collector metadata")
	}
}

func TestTVMReportClockAndJoins(t *testing.T) {
	n := 50
	w, err := common.NewWorld("tvm-reports", common.TenantConfig{UserCount: &n})
	if err != nil {
		t.Fatal(err)
	}
	devices, err := devicefacts.NewRoster(w, n)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := directoryfacts.NewApplicationInventory(w)
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := (tvm.Config{}).BuildWithFacts(w.TenantID, devices, &apps)
	if err != nil || disabled.Emit != nil || len(disabled.Collectors)+len(disabled.Signals) != 0 {
		t.Fatalf("disabled TVM contributed a family: %v", err)
	}
	family, err := (tvm.Config{Enabled: true}).BuildWithFacts(w.TenantID, devices, &apps)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 1, 2, 17, 0, 0, time.UTC)
	for _, step := range []struct {
		after time.Duration
		due   bool
	}{{0, true}, {time.Hour, false}, {6 * time.Hour, true}, {25 * time.Hour, true}, {29 * time.Hour, false}, {30 * time.Hour, true}} {
		out := &capture{t: t, logs: map[string][]otlp.LogRecord{}, metrics: map[string]otlp.Metric{}}
		tick := &common.Tick{World: w, Now: start.Add(step.after), Emitter: out, Polls: &common.PollBatch{}}
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if len(out.metrics) != 17 {
			t.Fatalf("%v: got %d gauges", step, len(out.metrics))
		}
		for name, m := range out.metrics {
			for _, p := range m.Numbers {
				if !p.Time.Equal(tick.Now) {
					t.Fatalf("stale %s at %v", name, step)
				}
			}
		}
		polls := tick.Polls.Completed()
		if !step.due {
			if len(out.logs)+len(polls) != 0 {
				t.Fatal("a cached export repeated a twin or completion")
			}
			continue
		}
		if len(polls) != 5 || len(out.logs) != 6 {
			t.Fatalf("expected five completions and six event types at %v", step)
		}
		for i, p := range polls {
			if p.Collector != family.Collectors[i].Name || p.Result != common.PollSuccess || p.Finished != tick.Now || p.Watermark != nil {
				t.Errorf("invalid snapshot completion %+v", p)
			}
		}
		nodes := map[any]map[string]any{}
		for _, r := range out.logs["defender.exposure_graph_node"] {
			nodes[r.Attrs["node_id"]] = r.Attrs
		}
		for _, r := range out.logs["defender.exposure_graph_edge"] {
			a := r.Attrs
			source, target := nodes[a["source_node_id"]], nodes[a["target_node_id"]]
			if source["node_label"] != "Microsoft Entra OAuth App" || target["node_label"] != "serviceprincipal" || source["entity_ids"] != target["app_id"] || source["node_name"] != a["source_node_name"] || target["node_name"] != a["target_node_name"] {
				t.Fatal("edge did not join its application and principal")
			}
		}
		old := map[any]map[string]any{}
		for _, r := range out.logs["defender.software"] {
			if r.Attrs["end_of_support_status"] == "EOS Version" {
				old[r.Attrs["device_id"]] = r.Attrs
			}
		}
		for _, r := range out.logs["defender.vulnerability"] {
			a := r.Attrs
			in := old[a["device_id"]]
			if in == nil || in["software_name"] != a["software_name"] || in["software_version"] != a["software_version"] || a["cve_id"] != "FICTIONAL-001" || a["cvss_vector"] != nil || a["recommended_security_update"] != nil {
				t.Fatal("bulletin missing its install or carrying absent details")
			}
		}
		var impact float64
		failed := 0
		for _, r := range out.logs["defender.secure_config"] {
			if r.Attrs["is_compliant"] == "false" {
				failed++
				impact += r.Attrs["configuration_impact"].(float64)
				if r.Severity != otlp.SeverityWarn {
					t.Fatal("missing warning")
				}
			}
		}
		for name, want := range map[string]float64{
			"defender.secure_config.assessments":          40,
			"defender.secure_config.noncompliant_devices": float64(failed),
			"defender.secure_config.impact_at_risk":       impact,
			"defender.vulnerability.instances":            float64(len(old)),
			"defender.vulnerability.cves":                 1,
			"defender.vulnerability.affected_devices":     float64(len(old)),
			"defender.exposure_graph.edges":               float64(len(out.logs["defender.exposure_graph_edge"])),
			"defender.exposure_graph.excluded_labels":     0,
		} {
			var got float64
			for _, p := range out.metrics[name].Numbers {
				got += p.Value
			}
			if got != want {
				t.Errorf("%s = %v, want %v", name, got, want)
			}
		}
	}
}

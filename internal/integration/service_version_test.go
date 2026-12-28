// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"os"
	"path/filepath"
	"testing"
)

const serviceVersionBlueprint = `
name: version-fixture
timezone: UTC
environments:
  - name: prod
    cloud: {provider: aws, account_id: "111122223333", region: eu-west-1, vpc_id: vpc-fixture}
    cluster:
      type: eks
      name: fixture-cluster
      node_groups: [{name: general, instance_type: m6i.large, desired: 2}]
      observability: {cloudwatch: false}
workloads:
  - type: web_service
    name: fixture-web
    runs_on: fixture-cluster
    version: 2.3.4
    rum: true
    traffic: {off_peak_rps: 5, peak_rps: 5}
    pyroscope: {enabled: true, types: [process_cpu], span_profiles: true}
  - type: web_service
    name: fixture-beyla
    runs_on: fixture-cluster
    version: 3.4.5
    traffic: {off_peak_rps: 5, peak_rps: 5}
    observability: {beyla: {context: ebpf_only}}
  - type: app
    name: fixture-app
    runs_on: fixture-cluster
    traffic: {off_peak_rps: 5, peak_rps: 5}
    services:
      - name: fixture-entry
        type: web
        runtime: go
        entry: true
        version: 4.5.6
        pyroscope: {enabled: true, types: [process_cpu], span_profiles: true}
        calls: [fixture-default]
      - name: fixture-default
        type: web
        runtime: go
        pyroscope: {enabled: true, types: [process_cpu]}
`

func TestResolvedServiceVersionAcrossSignals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "version-fixture.yaml")
	if err := os.WriteFile(path, []byte(serviceVersionBlueprint), 0o600); err != nil {
		t.Fatal(err)
	}
	out := duRun(t, path)

	versions := map[string]map[string]bool{}
	record := func(signal, service, version string) {
		key := signal + " " + service
		if versions[key] == nil {
			versions[key] = map[string]bool{}
		}
		versions[key][version] = true
	}

	spanServices := map[string]string{}
	for _, resource := range out.traces.Resources {
		service, _ := resource.Attrs["service.name"].(string)
		version, _ := resource.Attrs["service.version"].(string)
		record("trace", service, version)
		for _, span := range resource.Spans {
			spanServices[span.SpanID] = service
		}
	}
	for _, profile := range out.profiles.series {
		labels := map[string]string{}
		for _, label := range profile.Labels {
			labels[label.Name] = label.Value
		}
		service := labels["service_name"]
		record("profile", service, labels["version"])
		if labels["blueprint"] != "version-fixture" || labels["pyroscope_spy"] != "gospy" {
			t.Errorf("profile %s has unexpected SDK labels: %v", service, labels)
		}
		for _, key := range []string{"source", "span_id"} {
			if _, present := labels[key]; present {
				t.Errorf("profile %s has unexpected series label %q", service, key)
			}
		}
		joined := false
		for _, sample := range profile.Profile.Sample {
			for _, label := range sample.Label {
				if profile.Profile.StringTable[label.Key] != "span_id" {
					continue
				}
				spanID := profile.Profile.StringTable[label.Str]
				if spanServices[spanID] != service {
					t.Errorf("profile %s sample span joined to %q", service, spanServices[spanID])
				}
				joined = true
			}
		}
		if (service == "fixture-web" || service == "fixture-entry") && !joined {
			t.Errorf("profile %s has no sample span labels", service)
		}
	}
	for _, payload := range out.rum.All() {
		record("faro", payload.Meta.App.Name, payload.Meta.App.Version)
	}
	for _, series := range out.metrics.All() {
		switch series.Name {
		case "traces_spanmetrics_calls_total", "target_info", "traces_target_info":
			record(series.Labels["source"]+" "+series.Name, series.Labels["service_name"], series.Labels["service_version"])
		}
	}

	for _, want := range []struct {
		output  string
		version string
	}{
		{"profile fixture-web", "2.3.4"},
		{"trace fixture-web", "2.3.4"},
		{"tempo traces_spanmetrics_calls_total fixture-web", "2.3.4"},
		{"trace fixture-web-frontend", "2.3.4"},
		{"faro fixture-web-frontend", "2.3.4"},
		{"trace fixture-beyla", "3.4.5"},
		{"beyla traces_spanmetrics_calls_total fixture-beyla", "3.4.5"},
		{"beyla target_info fixture-beyla", "3.4.5"},
		{"beyla traces_target_info fixture-beyla", "3.4.5"},
		{"profile fixture-entry", "4.5.6"},
		{"trace fixture-entry", "4.5.6"},
		{"profile fixture-default", "1.0.0"},
		{"trace fixture-default", "1.0.0"},
	} {
		got := versions[want.output]
		if len(got) != 1 || !got[want.version] {
			t.Errorf("%s has versions %v, want only %q", want.output, got, want.version)
		}
	}
}

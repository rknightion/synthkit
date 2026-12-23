// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/inventory"
	"github.com/rknightion/synthkit/internal/runner"
	"github.com/rknightion/synthkit/internal/sink/loki"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestSynthInventoryDeclaresTheRunnerSelectorLabel(t *testing.T) {
	schema := withSynthProvenance(inventory.New())
	if schema.Provenance == nil {
		t.Fatal("provenance: the synth export must declare its own producer provenance")
	}
	if !reflect.DeepEqual(schema.Provenance.SelectorLabels, []string{runner.BlueprintLabel}) {
		t.Fatalf("selector labels=%v, want the constant the runner defines", schema.Provenance.SelectorLabels)
	}
}

func TestSynthInventoryDeclaresNoSubstrate(t *testing.T) {
	// With BLUEPRINT_NAMES='*' the export is the union of every blueprint, so no single
	// substrate describes it. Declaring one would silently exclude every corpus document
	// captured on another substrate. See reality-corpus/REFRESH.md.
	schema := withSynthProvenance(inventory.New())
	if schema.Provenance.Substrate != "" {
		t.Fatalf("substrate=%q, want an undeclared substrate until the export is substrate-scoped", schema.Provenance.Substrate)
	}
}

func TestSynthInventoryCarriesRunnerAllowListSuppressions(t *testing.T) {
	schema := withMetricSuppressions(inventory.New(), []runner.MetricSuppression{{
		Name: "node_disk_read_bytes_total", Producer: "promrw",
		AllowListVersion: "4.5.0", AllowListVariant: "node-exporter=default",
	}})
	if got := schema.AllowListSuppressions; len(got) != 1 || got[0].Name != "node_disk_read_bytes_total" || got[0].Producer.Name != "promrw" || got[0].Producer.AllowListVersion != "4.5.0" || got[0].Producer.AllowListVariant != "node-exporter=default" {
		t.Fatalf("allow-list suppressions=%+v, want runner provenance", got)
	}
}

func TestLokiDumpKeepsSourceLessFamiliesSeparate(t *testing.T) {
	sink := loki.New("", "", "", true)
	sink.Capture = true
	sink.Quiet = true
	err := sink.Write(context.Background(), []loki.Stream{
		{Labels: map[string]string{"namespace": "demo", "container": "proxy"}, Lines: []loki.Line{{T: time.Unix(1, 0), Body: "pod", Meta: map[string]string{"pod": "proxy-1"}}}},
		{Labels: map[string]string{"action": "manifest", "k8s_kind": "Pod"}, Lines: []loki.Line{{T: time.Unix(1, 0), Body: "manifest"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	streams, metadata := lokiDumpInventory(sink)
	if len(streams) != 2 {
		t.Fatalf("dump fused source-less families: %v", streams)
	}
	if !reflect.DeepEqual(streams[inventory.LogFamilyPodLogs], []string{"container", "namespace"}) {
		t.Fatalf("pod stream keys = %v", streams)
	}
	if !reflect.DeepEqual(metadata[inventory.LogFamilyPodLogs], []string{"pod"}) {
		t.Fatalf("pod metadata = %v", metadata)
	}
	if !reflect.DeepEqual(streams[inventory.LogFamilyKubernetesManifests], []string{"action", "k8s_kind"}) {
		t.Fatalf("manifest keys = %v", streams)
	}
}

func TestOTLPLogDumpGroupsNamedEventsAndPreservesPodOutput(t *testing.T) {
	sink := otlp.NewLogs("", "", "", true)
	sink.Quiet = true
	const podSection = `== otlp logs (transport otlp_logs): service → resource attrs / record attrs ==
api
  resource=[k8s.pod.name service.name]
  record=[log.iostream logtag]
`
	const legacy = podSection + "\n"
	if err := sink.Write(t.Context(), []otlp.LogResource{{
		Attrs:   map[string]any{"service.name": "api", "k8s.pod.name": "api-1"},
		Records: []otlp.LogRecord{{Attrs: map[string]any{"log.iostream": "stdout", "logtag": "F"}}},
	}}); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	writeOTLPLogInventory(&out, sink)
	if got := out.String(); got != legacy {
		t.Fatalf("pod-only dump = %q, want %q", got, legacy)
	}
	if err := sink.Write(t.Context(), []otlp.LogResource{
		{Attrs: map[string]any{"service.name": "graph2otel", "graph2otel.event_domain": "teams"}, Records: []otlp.LogRecord{
			{EventName: "teams.pstn_call", Attrs: map[string]any{"tenant_id": "example", "named_key": "named"}},
			{Attrs: map[string]any{"unnamed_key": "unnamed"}},
			{EventName: "teams.call_participant", Attrs: map[string]any{"ingest_transport": "graph"}},
		}},
		{Attrs: map[string]any{"service.name": "graph2otel", "graph2otel.event_domain": "teams", "service.version": "test"}, Records: []otlp.LogRecord{
			{EventName: "teams.pstn_call", Attrs: map[string]any{"ingest_transport": "graph"}},
		}},
		{Records: []otlp.LogRecord{{EventName: "m365.teams_device_usage"}}},
	}); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	writeOTLPLogInventory(&out, sink)
	const mixed = podSection + `graph2otel
  resource=[graph2otel.event_domain service.name]
  record=[unnamed_key]

== otlp logs (transport otlp_logs): event_name → resource attrs / record attrs ==
m365.teams_device_usage
  resource=[]
  record=[]
teams.call_participant
  resource=[graph2otel.event_domain service.name]
  record=[ingest_transport]
teams.pstn_call
  resource=[graph2otel.event_domain service.name service.version]
  record=[ingest_transport named_key tenant_id]

`
	if got := out.String(); got != mixed {
		t.Errorf("mixed dump:\n%s\nwant:\n%s", got, mixed)
	}
}

// SPDX-License-Identifier: AGPL-3.0-only

package selfobscollectors

import (
	"maps"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestStartupFactsAndBuildInfo(t *testing.T) {
	const tenant = "00000000-0000-4000-8000-000000000001"
	const fingerprint = "8eb113d986bf4553"
	build := buildIdentity{version: "dev", goVersion: "go1.27.4"}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	canonical := []byte(`{"fixture":"teams-only"}`)
	event, ok := build.startup(tenant, start, canonical)
	attrs := map[string]any{
		"version": "dev", "go.version": "go1.27.4", "config.fingerprint": fingerprint,
		"config.tenant_count": 1, "tenant_id": tenant,
	}
	if !ok || event.EventName != "graph2otel.startup" || event.Time != start || event.Severity != otlp.SeverityInfo ||
		event.SeverityText != "INFO" || event.Body != "graph2otel dev started; config fingerprint "+fingerprint ||
		!maps.Equal(event.Attrs, attrs) {
		t.Fatalf("startup = %+v, %t", event, ok)
	}
	if _, ok := build.startup(tenant, time.Time{}, canonical); ok {
		t.Fatal("startup with unknown process-start time was published")
	}
	if _, ok := build.startup(tenant, start, nil); ok {
		t.Fatal("startup with unknown configuration was published")
	}

	at := start.Add(time.Minute)
	info := build.info(at)
	if info.Name != "graph2otel.build_info" || info.Unit != "1" || info.Kind != otlp.MetricGauge || len(info.Numbers) != 1 {
		t.Fatalf("unexpected build-info instrument: %+v", info)
	}
	point := info.Numbers[0]
	if point.Value != 1 || point.Time != at || !point.Start.IsZero() || !maps.Equal(point.Attrs,
		map[string]any{"version": event.Attrs["version"], "go.version": event.Attrs["go.version"]}) {
		t.Fatalf("build-info point does not match startup's process identity: %+v", point)
	}
}

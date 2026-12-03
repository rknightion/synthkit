// SPDX-License-Identifier: AGPL-3.0-only

package selfobscollectors

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type buildIdentity struct {
	version, goVersion string
}

func (b buildIdentity) attrs() map[string]any {
	return map[string]any{"version": b.version, "go.version": b.goVersion}
}

func (b buildIdentity) info(now time.Time) otlp.Metric {
	return otlp.Metric{
		Name:        "graph2otel.build_info",
		Unit:        "1",
		Description: "Constant 1 build-info gauge; carries the graph2otel version and Go runtime version as attributes.",
		Numbers:     []otlp.NumberPoint{{Time: now, Value: 1, Attrs: b.attrs()}},
	}
}

// startup projects a marker for one synthetic exporter declaration, which
// has exactly one tenant. The caller supplies canonical credential-free
// declaration bytes and emits the marker once at simulated process startup.
func (b buildIdentity) startup(tenant string, started time.Time, canonical []byte) (otlp.LogRecord, bool) {
	if tenant == "" || started.IsZero() || len(canonical) == 0 {
		return otlp.LogRecord{}, false
	}
	hash := sha256.New()
	hash.Write([]byte("graph2otel/config-fingerprint/v1\x00"))
	hash.Write(canonical)
	fingerprint := hex.EncodeToString(hash.Sum(nil)[:8])
	attrs := b.attrs()
	attrs["config.fingerprint"] = fingerprint
	attrs["config.tenant_count"] = 1
	attrs["tenant_id"] = tenant
	// This is an exporter event, not a collector event. Source deliberately
	// bypasses the ingest transport decorator.
	return otlp.LogRecord{
		EventName: "graph2otel.startup", Time: started, Severity: otlp.SeverityInfo, SeverityText: "INFO",
		Body: fmt.Sprintf("graph2otel %s started; config fingerprint %s", b.version, fingerprint), Attrs: attrs,
	}, true
}

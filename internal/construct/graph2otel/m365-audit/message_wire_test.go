// SPDX-License-Identifier: AGPL-3.0-only

package m365audit_test

import (
	"compress/gzip"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"testing"

	m365audit "github.com/rknightion/synthkit/internal/construct/graph2otel/m365-audit"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestMessageAttributionNativeWire(t *testing.T) {
	episode := auditEpisode(t, auditTenant, auditNonce)
	input := releaseObservation()
	resources := []otlp.LogResource{{
		Records: []otlp.LogRecord{
			m365audit.WithMessageAttribution(input, auditTenant, common.TransportAuditQuery, episode.NetworkID(), episode),
			m365audit.WithMessageAttribution(input, auditTenant, common.TransportO365Activity, episode.NetworkID(), episode),
		},
	}}
	wire := make(chan []byte, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/logs" || r.Header.Get("Content-Encoding") != "gzip" {
			t.Error("expected a gzipped OTLP logs POST")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		defer zr.Close()
		body, err := io.ReadAll(zr)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		select {
		case wire <- body:
		default:
			t.Error("unexpected extra OTLP logs POST")
		}
	}))
	defer srv.Close()
	if err := otlp.NewLogs(srv.URL, "", "", false).Write(t.Context(), resources); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	select {
	case raw = <-wire:
	default:
		t.Fatal("no native log request")
	}
	num, typ, n := protowire.ConsumeTag(raw)
	if n < 0 || num != 1 || typ != protowire.BytesType {
		t.Fatal("invalid OTLP logs envelope")
	}
	block, m := protowire.ConsumeBytes(raw[n:])
	if m < 0 || n+m != len(raw) {
		t.Fatal("expected one resource logs block")
	}
	var decoded logspb.ResourceLogs
	if err := proto.Unmarshal(block, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.ScopeLogs) != 1 || len(decoded.ScopeLogs[0].LogRecords) != 2 {
		t.Fatal("expected the Query and Activity control records")
	}
	if len(decoded.GetResource().GetAttributes()) != 0 {
		t.Fatal("unexpected resource attributes; message identity belongs to the record")
	}
	for i, got := range decoded.ScopeLogs[0].LogRecords {
		want := maps.Clone(input.Attrs)
		if i == 0 {
			want["network_message_id"] = string(episode.NetworkID())
		}
		attrs := make(map[string]any)
		for _, attr := range got.Attributes {
			attrs[attr.Key] = attr.Value.GetStringValue()
		}
		if got.EventName != input.EventName || got.TimeUnixNano != uint64(input.Time.UnixNano()) ||
			got.ObservedTimeUnixNano != uint64(input.ObservedTime.UnixNano()) || got.Body.GetStringValue() != input.Body ||
			got.SeverityNumber != logspb.SeverityNumber(input.Severity) || len(got.TraceId) != 0 || len(got.SpanId) != 0 ||
			len(got.Attributes) != len(want) || !maps.Equal(attrs, want) {
			t.Errorf("native record %d changed the observation or its scoped pivot: %v", i, got)
		}
	}
}

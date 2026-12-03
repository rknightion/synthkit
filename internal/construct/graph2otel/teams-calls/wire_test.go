// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"
)

func TestAudioFECUsesOptionalStringOnOTLPWire(t *testing.T) {
	start := time.Date(2026, 2, 2, 9, 0, 0, 0, time.UTC)
	v := callfacts.Version{Call: &Call{ID: "call-fec", Start: start}, Number: 1}
	for _, sample := range []struct {
		id    string
		value *bool
	}{{"on", ptr(true)}, {"off", ptr(false)}, {"absent", nil}} {
		v.Record.Streams = append(v.Record.Streams, callfacts.StreamObservation{
			Media: "audio", Stream: Stream{ID: sample.id, Start: start, Measurements: Measurements{AudioFECUsed: sample.value}},
		})
	}
	var logs []otlp.LogRecord
	for name, log := range ProjectLogs("tenant-fixture", v) {
		if name == "teams.call_stream" {
			logs = append(logs, log)
		}
	}
	payload := make(chan []byte, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/logs" {
			http.NotFound(w, r)
			return
		}
		body, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer body.Close()
		data, err := io.ReadAll(body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case payload <- data:
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "duplicate log request", http.StatusBadRequest)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := otlp.NewLogs(srv.URL, "", "", false).Write(ctx, []otlp.LogResource{{Records: logs}}); err != nil {
		t.Fatal(err)
	}
	var data logspb.LogsData // same repeated ResourceLogs field as the HTTP request
	select {
	case raw := <-payload:
		if err := proto.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("missing OTLP request")
	}
	resources := data.GetResourceLogs()
	if len(resources) != 1 || len(resources[0].GetScopeLogs()) != 1 {
		t.Fatalf("missing wire resource/scope: %v", resources)
	}
	records := resources[0].GetScopeLogs()[0].GetLogRecords()
	if len(records) != 3 {
		t.Fatalf("got %d media streams, want 3", len(records))
	}
	expected := map[string]string{"on": "true", "off": "false", "absent": ""}
	for _, record := range records {
		var id string
		var got *commonpb.AnyValue
		var present bool
		for _, attr := range record.GetAttributes() {
			switch attr.GetKey() {
			case "stream_id":
				id = attr.GetValue().GetStringValue()
			case "audio_fec_used":
				got, present = attr.GetValue(), true
			}
		}
		want, ok := expected[id]
		if !ok {
			t.Fatalf("unexpected or duplicate stream ID %q", id)
		}
		delete(expected, id)
		if want == "" {
			if present {
				t.Errorf("stream %s: unexpected audio_fec_used %v", id, got)
			}
			continue
		}
		if value, stringType := got.GetValue().(*commonpb.AnyValue_StringValue); !stringType || value.StringValue != want {
			t.Errorf("stream %s: audio_fec_used = %v, want string %q", id, got, want)
		}
	}
}

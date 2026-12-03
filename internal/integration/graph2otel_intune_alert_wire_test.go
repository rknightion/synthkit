// SPDX-License-Identifier: AGPL-3.0-only

package integration

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/construct/graph2otel"
	intunedevices "github.com/rknightion/synthkit/internal/construct/graph2otel/intune-devices"
	"github.com/rknightion/synthkit/internal/core"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestGraph2otelIntuneComplianceAlertWire(t *testing.T) {
	users := 250
	topology, err := common.ResolveTopology("intune-event-contract", common.TenantConfig{UserCount: &users})
	if err != nil {
		t.Fatal(err)
	}
	world := topology.NewWorld()
	roster, err := devicefacts.NewRoster(world, users)
	if err != nil {
		t.Fatal(err)
	}
	family, err := (intunedevices.Config{Enabled: true}).BuildWithRoster(world, roster)
	if err != nil {
		t.Fatal(err)
	}
	exporter, err := graph2otel.BuildWithTopology(topology, []common.Family{family}, nil)
	if err != nil {
		t.Fatal(err)
	}
	bodies := make(chan []byte, 1)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/logs" || r.Header.Get("Content-Encoding") != "gzip" {
			http.Error(w, "expected a gzip OTLP log POST", http.StatusBadRequest)
			return
		}
		gz, err := gzip.NewReader(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		defer gz.Close()
		body, err := io.ReadAll(gz)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		select {
		case bodies <- body:
			w.WriteHeader(http.StatusOK)
		default:
			http.Error(w, "unexpected extra log POST", http.StatusBadRequest)
		}
	}))
	defer receiver.Close()

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// This fixture has a failed policy re-evaluation in the completed source window.
	poll := time.Date(2026, 6, 3, 23, 45, 0, 0, time.UTC)
	if err := exporter.Tick(ctx, poll, &core.World{OTLPLogs: otlp.NewLogs(receiver.URL, "", "", false)}); err != nil {
		t.Fatal(err)
	}
	var body []byte
	select {
	case body = <-bodies:
	default:
		t.Fatal("no OTLP log POST received")
	}
	ownerByDevice := make(map[string]string, len(roster))
	for _, device := range roster {
		ownerByDevice[string(device.IntuneID)] = device.UserID
	}
	alerts := 0
	for len(body) > 0 {
		// ExportLogsServiceRequest field 1 is repeated ResourceLogs.
		num, typ, tag := protowire.ConsumeTag(body)
		if tag < 0 || num != 1 || typ != protowire.BytesType {
			t.Fatal("unexpected OTLP log envelope")
		}
		encoded, n := protowire.ConsumeBytes(body[tag:])
		if n < 0 {
			t.Fatal(protowire.ParseError(n))
		}
		body = body[tag+n:]
		var resource logspb.ResourceLogs
		if err := proto.Unmarshal(encoded, &resource); err != nil {
			t.Fatal(err)
		}
		for _, scope := range resource.GetScopeLogs() {
			for _, row := range scope.GetLogRecords() {
				if row.GetEventName() != "intune.compliance_alert" {
					continue
				}
				alerts++
				attrs := make(map[string]string, len(row.GetAttributes()))
				for _, attr := range row.GetAttributes() {
					attrs[attr.GetKey()] = attr.GetValue().GetStringValue()
				}
				if _, present := attrs["scenario_name"]; present {
					t.Error("native compliance alert carries scenario_name without a modeled source value")
				}
				if owner := ownerByDevice[attrs["device_id"]]; owner == "" || owner != attrs["intune_user_id"] || attrs["tenant_id"] != world.TenantID {
					t.Error("native compliance alert lost the managed-device and user join")
				}
				if attrs["ingest_transport"] != "blob" || attrs["operational_log_category"] != "DeviceCompliance" || attrs["alert_type"] != "Managed Device Not Compliant" || row.GetSeverityNumber() != logspb.SeverityNumber_SEVERITY_NUMBER_WARN {
					t.Error("native compliance alert lost its blob classification or severity")
				}
				source := time.Unix(0, int64(row.GetTimeUnixNano()))
				if !source.After(poll.Add(-20*time.Minute)) || source.After(poll.Add(-5*time.Minute)) || row.GetObservedTimeUnixNano() != uint64(poll.UnixNano()) {
					t.Errorf("native compliance alert outside its source or observation window: %v", source)
				}
			}
		}
	}
	if alerts == 0 {
		t.Fatal("no native compliance alert reached the OTLP receiver")
	}
}

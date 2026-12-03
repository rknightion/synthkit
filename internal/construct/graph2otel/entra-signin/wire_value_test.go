// SPDX-License-Identifier: AGPL-3.0-only

package entrasignin

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func TestEntraNativeLogWireValues(t *testing.T) {
	at := time.Date(2026, 12, 3, 9, 15, 0, 0, time.UTC)
	issued := at.Add(-3 * time.Minute)
	app := activityRecord{
		actor:  principal{objectID: "00000000-0000-8000-a000-000000000001"},
		domain: "example.org", method: "GET", path: "/v1.0/users", at: at, issuedAt: issued,
		status: 200, wids: []string{"00000000-0000-8000-a000-000000000002", "00000000-0000-8000-a000-000000000003"},
		roles: []string{"User.Read.All", "Group.Read.All"},
	}
	delegated := app
	delegated.user = common.User{ID: "00000000-0000-8000-a000-000000000004"}
	delegated.roles, delegated.scopes = nil, []string{"User.Read", "Group.Read.All"}
	delegated.wids, delegated.replay = nil, true
	appWithoutPermissions := app
	appWithoutPermissions.roles, appWithoutPermissions.wids = nil, nil

	cases := []struct {
		name   string
		record otlp.LogRecord
		want   map[string]any // nil means the attribute must not exist.
	}{
		{"interactive slice", (signInRecord{at: at, eventTypes: []string{"interactiveUser"}}).log(), map[string]any{
			"sign_in_event_types": "interactiveUser", "status_error_code": int64(0),
		}},
		{"multiple source types", (signInRecord{at: at, eventTypes: []string{"interactiveUser", "nonInteractiveUser"}}).log(), map[string]any{
			"sign_in_event_types": "interactiveUser,nonInteractiveUser",
		}},
		{"no source or default slice", (signInRecord{at: at}).log(), map[string]any{
			"sign_in_event_types": nil,
		}},
		{"app activity", app.log(), map[string]any{
			"roles": "User.Read.All,Group.Read.All", "scopes": nil,
			"wids":          "00000000-0000-8000-a000-000000000002,00000000-0000-8000-a000-000000000003",
			"identity_type": "app", "is_replay": false, "token_issued_at": "2026-12-03T09:12:00Z", "response_status_code": int64(200),
		}},
		{"delegated activity", delegated.log(), map[string]any{
			"roles": nil, "scopes": "User.Read,Group.Read.All", "wids": nil,
			"identity_type": "user", "is_replay": true,
		}},
		{"no permission lists", appWithoutPermissions.log(), map[string]any{
			"roles": nil, "scopes": nil, "wids": nil,
		}},
	}
	var records []otlp.LogRecord
	for _, tc := range cases {
		records = append(records, tc.record)
	}
	decoded := decodeEntraLogBatch(t, records)
	if len(decoded) != len(cases) {
		t.Fatalf("decoded %d native logs; want %d", len(decoded), len(cases))
	}
	for i, tc := range cases {
		got := decoded[i]
		if got.GetEventName() != tc.record.EventName || got.GetTimeUnixNano() != uint64(at.UnixNano()) {
			t.Errorf("%s: event name or source timestamp changed: %s / %d", tc.name, got.GetEventName(), got.GetTimeUnixNano())
		}
		attrs := make(map[string]*commonpb.AnyValue)
		for _, kv := range got.GetAttributes() {
			attrs[kv.GetKey()] = kv.GetValue()
		}
		for name, want := range tc.want {
			value, present := attrs[name]
			ok := false
			switch want := want.(type) {
			case nil:
				ok = !present
			case string:
				v, isString := value.GetValue().(*commonpb.AnyValue_StringValue)
				ok = isString && v.StringValue == want
			case bool:
				v, isBool := value.GetValue().(*commonpb.AnyValue_BoolValue)
				ok = isBool && v.BoolValue == want
			case int64:
				v, isInt := value.GetValue().(*commonpb.AnyValue_IntValue)
				ok = isInt && v.IntValue == want
			}
			if !ok {
				t.Errorf("%s: %s = %T (%v), present=%t; want %T (%v)", tc.name, name, value.GetValue(), value, present, want, want)
			}
		}
	}
}

type wireLogTransport func(*http.Request) (*http.Response, error)

func (f wireLogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func decodeEntraLogBatch(t *testing.T, records []otlp.LogRecord) []*logspb.LogRecord {
	t.Helper()
	var body []byte
	// Capture the real sink's request in memory. This test is not parallel:
	// new OTLP sinks use the default transport and expose no client override.
	previous := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = previous })
	http.DefaultTransport = wireLogTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		body, err = io.ReadAll(zr)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(""))}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	sink := otlp.NewLogs("https://receiver.example.org", "", "", false)
	if err := sink.Write(ctx, []otlp.LogResource{{Records: records}}); err != nil {
		t.Fatal(err)
	}
	number, kind, n := protowire.ConsumeTag(body)
	if n < 0 || number != 1 || kind != protowire.BytesType {
		t.Fatalf("bad ExportLogsServiceRequest envelope: field=%d kind=%v", number, kind)
	}
	raw, size := protowire.ConsumeBytes(body[n:])
	if size < 0 || n+size != len(body) {
		t.Fatal("expected exactly one ResourceLogs in the envelope")
	}
	resource := &logspb.ResourceLogs{}
	if err := proto.Unmarshal(raw, resource); err != nil {
		t.Fatal(err)
	}
	if len(resource.GetScopeLogs()) != 1 {
		t.Fatal("expected exactly one ScopeLogs")
	}
	return resource.GetScopeLogs()[0].GetLogRecords()
}

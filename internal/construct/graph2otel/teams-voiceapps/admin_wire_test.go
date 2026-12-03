// SPDX-License-Identifier: AGPL-3.0-only

package teamsvoiceapps

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/callfacts"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/proto"
)

func TestVoiceAdminFlagsAndConfigHashOnNativeWire(t *testing.T) {
	w, err := common.NewWorld("voice-admin-wire", common.TenantConfig{
		UserCount: new(101),
		Sites:     []common.SiteConfig{{Name: "Office", Country: "GB", TimeZone: "Europe/London", PhoneCount: 2}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Reverse the world roster so a sort or a different clipping boundary is visible.
	var agents []voicefacts.AgentSpec
	var ids []string
	for i := len(w.Users) - 1; i >= 0; i-- {
		ids = append(ids, w.Users[i].ID)
		agents = append(agents, voicefacts.AgentSpec{UserID: w.Users[i].ID, OptedIn: i == len(w.Users)-1})
	}
	if len(ids) != 101 {
		t.Fatalf("need 101 actual agents, got %d", len(ids))
	}
	site := w.Sites[0].ID
	inv := buildInventory(t, w, voicefacts.Spec{
		Numbers:    []voicefacts.NumberSpec{{E164: w.PhoneRanges[0].Numbers[0], Route: callfacts.CallingPlan, AppKey: "menu"}},
		Attendants: []voicefacts.AttendantSpec{{Key: "menu", Name: "Front Desk", SiteID: site, MenuQueueKeys: []string{"help"}}},
		Queues:     []voicefacts.QueueSpec{{Key: "help", Name: "Help", SiteID: site, Agents: agents}},
	})
	aa, cq := inv.Attendants()[0].App, inv.Queues()[0].App
	_, project := NewProjection(inv, map[string]QueuePolicy{cq.ID: {RoutingMethod: 3, Timeout: 2500 * time.Millisecond}}, nil)
	at := time.Date(2031, 1, 3, 10, 0, 0, 0, time.UTC)
	out := &voiceRecording{}
	tick := &common.Tick{World: w, Now: at, Emitter: out}
	ingress := inv.ServiceNumbers()[0]
	call := serviceCall(ingress, ingress.Routes[0], at, at.Add(12*time.Second), "wire")
	if err := project(t.Context(), tick, &callfacts.Batch{Calls: []*callfacts.Call{call}}); err != nil {
		t.Fatal(err)
	}
	tick.Now = at.Add(20 * time.Minute)
	if err := project(t.Context(), tick, nil); err != nil {
		t.Fatal(err)
	}
	for i, r := range out.logs {
		// The parent normally stamps these at the emitter boundary.
		r.Attrs["tenant_id"] = w.TenantID
		r.Attrs["ingest_transport"] = string(out.transports[i])
	}
	wire := decodeVoiceLogs(t, out.logs)

	// Full fixture maps at the pinned admin hash boundary, independent of the
	// emitted attributes. In particular lists are still JSON arrays here.
	wantAA := map[string]any{
		"id": aa.ID, "name": "Front Desk", "call_flow_count": 1, "schedule_count": 0,
		"voice_response_enabled": "false", "mainline_attendant_enabled": "false",
		"application_instances": []string{aa.AccountID}, "application_instances_count": 1,
		"authorized_users_count": 0, "hide_authorized_users_count": 0, "call_handling_types_count": 0,
		"greeting_texts": []string{"Thank you for calling."}, "greeting_texts_count": 1,
		"menu_prompt_texts": []string{"Use the keypad to select an option."}, "menu_prompt_texts_count": 1,
		"menu_option_actions": []string{"TransferCallToTarget", "DisconnectCall"}, "menu_option_actions_count": 2,
		"menu_option_target_types": []string{"ApplicationEndpoint", "none"}, "menu_option_target_types_count": 2,
		"menu_target_ids": []string{cq.AccountID}, "menu_target_ids_count": 1,
	}
	wantCQ := map[string]any{
		"id": cq.ID, "name": "Help", "routing_method": "LongestIdle", "routing_method_raw": 3,
		"overflow_action": "DisconnectWithBusy", "overflow_action_raw": 0,
		"timeout_action": "Disconnect", "timeout_action_raw": 0, "timeout_threshold_seconds": 2.5,
		"no_agent_action": "Queue", "no_agent_action_raw": 0, "no_agent_apply_to": "NewCalls", "no_agent_apply_to_raw": 0,
		"conference_mode": "true", "allow_opt_out": "true", "use_default_music_on_hold": "true",
		"enable_wrap_time": "false", "wrap_time_duration_seconds": 0, "agents_capped": "false",
		"agents_in_sync_with_distribution_lists": "false", "presence_aware_routing": "false", "is_callback_enabled": "false",
		"application_instances": []string{cq.AccountID}, "application_instances_count": 1,
		"authorized_users_count": 0, "obo_resource_account_ids_count": 0, "distribution_lists_count": 0,
		"compliance_recording_for_call_queue_ids_count": 0,
		"overflow_prompt_texts_count":                   0, "overflow_prompt_file_names_count": 0,
		"timeout_prompt_texts_count": 0, "timeout_prompt_file_names_count": 0,
		"no_agent_prompt_texts_count": 0, "no_agent_prompt_file_names_count": 0,
		"agent_ids": ids[:100], "agent_ids_count": 101, "agent_ids_truncated": "true", "agent_opt_in_count": 1,
	}
	checkAdminTwin(t, wire["teams.auto_attendant"], "auto_attendant_", wantAA, w.TenantID)
	checkAdminTwin(t, wire["teams.call_queue"], "call_queue_", wantCQ, w.TenantID)
	if leg := wire["teams.call_queue_call"]; leg == nil || !proto.Equal(leg["first_is_caller"], &commonpb.AnyValue{
		Value: &commonpb.AnyValue_BoolValue{BoolValue: false},
	}) || leg["ingest_transport"].GetStringValue() != "vaac" {
		t.Errorf("answered VAAC leg must keep explicit native false: %v", leg)
	}
	if leg := wire["teams.auto_attendant_call"]; leg == nil || leg["first_is_caller"] != nil || leg["agent_name"] != nil {
		t.Errorf("VAAC menu leg must not infer a caller discriminator or agent: %v", leg)
	}
}

func checkAdminTwin(t *testing.T, got map[string]*commonpb.AnyValue, prefix string, want map[string]any, tenant string) {
	t.Helper()
	var lines []string
	expected := map[string]any{"config_hash_version": 1, "tenant_id": tenant, "ingest_transport": "teams_admin"}
	for suffix, value := range want {
		key := prefix + suffix
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, key+"\x00"+string(encoded)+"\n")
		if list, ok := value.([]string); ok {
			value = strings.Join(list, ",")
		}
		expected[key] = value
	}
	slices.Sort(lines)
	expected["config_sha256"] = fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(lines, ""))))
	for key, value := range expected {
		v := &commonpb.AnyValue{}
		switch value := value.(type) {
		case string:
			v.Value = &commonpb.AnyValue_StringValue{StringValue: value}
		case int:
			v.Value = &commonpb.AnyValue_IntValue{IntValue: int64(value)}
		case float64:
			v.Value = &commonpb.AnyValue_DoubleValue{DoubleValue: value}
		default:
			t.Fatalf("unsupported wire expectation: %T", value)
		}
		if !proto.Equal(got[key], v) {
			t.Errorf("%s: got %v, want %v", key, got[key], v)
		}
	}
	for key := range got {
		if _, ok := expected[key]; !ok {
			t.Errorf("unexpected %s attribute %s", prefix, key)
		}
	}
}

// Capture the real sink's gzipped protobuf without opening a socket.
func decodeVoiceLogs(t *testing.T, records []otlp.LogRecord) map[string]map[string]*commonpb.AnyValue {
	t.Helper()
	var decoded logspb.LogsData // Same field-one envelope as ExportLogsServiceRequest.
	// This test is not parallel: restore the process default before returning.
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	http.DefaultTransport = voiceWireTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		if r.Method != http.MethodPost || r.URL.Path != "/v1/logs" || r.Header.Get("Content-Encoding") != "gzip" {
			return nil, fmt.Errorf("expected gzipped OTLP log POST")
		}
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			return nil, err
		}
		defer zr.Close()
		raw, err := io.ReadAll(zr)
		if err != nil {
			return nil, err
		}
		if err := proto.Unmarshal(raw, &decoded); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, Body: http.NoBody}, nil
	})
	if err := otlp.NewLogs("http://example.invalid", "", "", false).Write(t.Context(), []otlp.LogResource{{Records: records}}); err != nil {
		t.Fatal(err)
	}
	got := make(map[string]map[string]*commonpb.AnyValue)
	for _, resource := range decoded.ResourceLogs {
		for _, scope := range resource.ScopeLogs {
			for _, record := range scope.LogRecords {
				if _, duplicate := got[record.EventName]; duplicate {
					t.Fatalf("duplicate event %q in fixture", record.EventName)
				}
				attrs := make(map[string]*commonpb.AnyValue)
				for _, attr := range record.Attributes {
					attrs[attr.Key] = attr.Value
				}
				got[record.EventName] = attrs
			}
		}
	}
	return got
}

type voiceWireTransport func(*http.Request) (*http.Response, error)

func (f voiceWireTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"fmt"
	"maps"
	"slices"
	"testing"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestNativeLogTypeControls(t *testing.T) {
	base := otlp.LogResource{
		Attrs: map[string]any{"service.name": "graph2otel", "graph2otel.event_domain": "m365"},
		Scope: otlp.Scope{Name: exporterScope},
	}
	record := func(event string, attrs map[string]any) otlp.LogRecord {
		attrs["tenant_id"], attrs["ingest_transport"] = fixtureTenant, "graph"
		return otlp.LogRecord{EventName: event, Attrs: attrs}
	}
	rows := []otlp.LogRecord{
		record("m365.team", map[string]any{"is_archived": false}),
		record("m365.team_channel", map[string]any{"is_archived": "false"}),
		record("m365.teams_app", map[string]any{"has_rsc_permissions": "true", "rsc_permissions": "Read.Group,Write.Group"}),
		record("m365.teams_app", map[string]any{"has_rsc_permissions": "false"}),
		record("m365.service_message", map[string]any{"services": "Example mail,Example chat"}),
		record("m365.collaboration_activity_user", map[string]any{"assigned_products": "Example mail + Example chat"}),
		record("m365.service_health_post", map[string]any{"body_truncated": "false"}),
		record("m365.service_health_post", map[string]any{"body_truncated": "true", "description_original_length": float64(8193)}),
	}
	base.Records = rows
	if got := nativeLogTypeProblems(fixtureTenant, []otlp.LogResource{base}); len(got) != 0 {
		t.Fatalf("valid native rows: %v", got)
	}
	for _, tc := range []struct {
		name string
		row  int
		keep bool
		edit func(*otlp.LogResource, *otlp.LogRecord)
		want string
	}{
		{"team string with good sibling", 0, true, setNativeLogAttr("is_archived", "false"), "m365.team/graph is_archived: wrong type or value (got string, want bool)"},
		{"channel bool with good sibling", 1, true, setNativeLogAttr("is_archived", false), "m365.team_channel/graph is_archived: wrong type or value (got bool, want string boolean)"},
		{"services array with good sibling", 4, true, setNativeLogAttr("services", []string{"Example mail", "Example chat"}), "m365.service_message/graph services: wrong type or value (got []string, want non-empty string)"},
		{"resource is not record", 4, false, func(f *otlp.LogResource, r *otlp.LogRecord) {
			f.Attrs["services"] = r.Attrs["services"]
			delete(r.Attrs, "services")
		}, "m365.service_message/graph services: missing required record attribute"},
		{"wrong tenant", 4, false, setNativeLogAttr("tenant_id", "other-fixture-tenant"), "m365.service_message/graph: missing witness"},
		{"wrong route", 4, false, setNativeLogAttr("ingest_transport", "blob"), "m365.service_message/graph: missing witness"},
		{"wrong resource", 4, false, func(f *otlp.LogResource, _ *otlp.LogRecord) {
			f.Attrs["graph2otel.event_domain"] = "entra"
		}, "m365.service_message/graph: missing witness"},
		{"wrong scope", 4, false, func(f *otlp.LogResource, _ *otlp.LogRecord) {
			f.Scope.Name = "example-scope"
		}, "m365.service_message/graph: missing witness"},
		{"wrong event", 4, false, func(_ *otlp.LogResource, r *otlp.LogRecord) {
			r.EventName = "m365.other"
		}, "m365.service_message/graph: missing witness"},
		{"missing key", 0, false, func(_ *otlp.LogResource, r *otlp.LogRecord) {
			delete(r.Attrs, "is_archived")
		}, "m365.team/graph is_archived: missing required record attribute"},
		{"missing granted app", 2, false, nil, "m365.teams_app/graph has_rsc_permissions=true: missing witness"},
		{"granted app missing grants", 2, false, func(_ *otlp.LogResource, r *otlp.LogRecord) {
			delete(r.Attrs, "rsc_permissions")
		}, "m365.teams_app/graph has_rsc_permissions=true rsc_permissions: missing required record attribute"},
		{"ungranted app empty grants", 3, false, setNativeLogAttr("rsc_permissions", ""), "m365.teams_app/graph has_rsc_permissions=false rsc_permissions: unexpected presence"},
		{"ordinary post with length", 6, false, setNativeLogAttr("description_original_length", 0), "m365.service_health_post/graph body_truncated=false description_original_length: unexpected presence"},
		{"truncated post with integer length", 7, false, setNativeLogAttr("description_original_length", 8193), "m365.service_health_post/graph body_truncated=true description_original_length: wrong type or value (got int, want double)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rest := base
			if !tc.keep {
				rest.Records = slices.Delete(slices.Clone(rows), tc.row, tc.row+1)
			}
			frames := []otlp.LogResource{rest}
			if tc.edit != nil {
				changed := base
				changed.Attrs = maps.Clone(base.Attrs)
				r := rows[tc.row]
				r.Attrs = maps.Clone(r.Attrs)
				tc.edit(&changed, &r)
				changed.Records = []otlp.LogRecord{r}
				frames = append(frames, changed)
			}
			if got := nativeLogTypeProblems(fixtureTenant, frames); !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("got %v; want %q", got, tc.want)
			}
			t.Logf("rejected control: %s", tc.want)
		})
	}
}

func setNativeLogAttr(key string, value any) func(*otlp.LogResource, *otlp.LogRecord) {
	return func(_ *otlp.LogResource, r *otlp.LogRecord) { r.Attrs[key] = value }
}

// checkNativeLogTypes checks pre-encoding records, independently of projected
// labels and the pending ratchet. It does not check OTLP bytes or Loki.
func checkNativeLogTypes(t *testing.T, tenant string, logs []otlp.LogResource) {
	t.Helper()
	for _, problem := range nativeLogTypeProblems(tenant, logs) {
		t.Error(problem)
	}
}

func nativeLogTypeProblems(tenant string, logs []otlp.LogResource) []string {
	// graph2otel 752c2aeca0c2d70e1e5f5db4b9557771e77f1df3:
	// telemetry.logKV preserves bool and double, and comma-joins []string.
	const (
		team      = "m365.team/graph"
		channel   = "m365.team_channel/graph"
		app       = "m365.teams_app/graph"
		granted   = app + " has_rsc_permissions=true"
		ungranted = app + " has_rsc_permissions=false"
		message   = "m365.service_message/graph"
		activity  = "m365.collaboration_activity_user/graph"
		post      = "m365.service_health_post/graph"
		ordinary  = post + " body_truncated=false"
		truncated = post + " body_truncated=true"
	)
	seen := map[string]int{}
	problems := map[string]bool{} // Report repeated defects once across completed polls.
	for _, frame := range logs {
		if frame.Attrs["graph2otel.event_domain"] != "m365" || validEnvelope(frame.Attrs, frame.Scope.Name, true) != nil {
			continue
		}
		for _, r := range frame.Records {
			if r.Attrs["ingest_transport"] != "graph" || checkTenant(r.Attrs, tenant) != nil {
				continue
			}
			check := func(row, key, want string) {
				if problem := nativeLogAttrProblem(r.Attrs, key, want); problem != "" {
					problems[row+" "+key+": "+problem] = true
				}
			}
			switch r.EventName + "/graph" {
			case team: // teams.logTwin vs channelTwin: only the channel uses SetBool.
				seen[team]++
				check(team, "is_archived", "bool")
			case channel:
				seen[channel]++
				check(channel, "is_archived", "string boolean")
			case app: // teams.appTwin: select by the flag, not by the grant list under test.
				check(app, "has_rsc_permissions", "string boolean")
				switch r.Attrs["has_rsc_permissions"] {
				case "true":
					seen[granted]++
					check(granted, "rsc_permissions", "non-empty string")
				case "false":
					seen[ungranted]++
					check(ungranted, "rsc_permissions", "absent")
				}
			case message: // servicemessage.messageTwin: SetStrs; fixture messages have a service.
				seen[message]++
				check(message, "services", "non-empty string")
			case activity: // collaborationactivity.emitTwin: SetStr passes through a sourced value.
				if _, present := r.Attrs["assigned_products"]; present {
					seen[activity]++
					check(activity, "assigned_products", "non-empty string")
				}
			case post: // servicehealth.addPostContent: original length only when truncated.
				check(post, "body_truncated", "string boolean")
				switch r.Attrs["body_truncated"] {
				case "false":
					seen[ordinary]++
					check(ordinary, "description_original_length", "absent")
				case "true":
					check(truncated, "description_original_length", "double")
				}
			}
		}
	}
	// The stock F4 fixture does not promise a truncated post. The health leaf's
	// TestOversizedPostKeepsValidUTF8AndOriginalLength covers that source variant.
	for _, row := range []string{team, channel, granted, ungranted, message, activity, ordinary} {
		if seen[row] == 0 {
			problems[row+": missing witness"] = true
		}
	}
	return slices.Sorted(maps.Keys(problems))
}

func nativeLogAttrProblem(attrs map[string]any, key, want string) string {
	value, present := attrs[key]
	if want == "absent" {
		if present {
			return "unexpected presence"
		}
		return ""
	}
	if !present {
		return "missing required record attribute"
	}
	var ok bool
	switch want {
	case "bool":
		_, ok = value.(bool)
	case "double":
		_, ok = value.(float64)
	case "string boolean":
		ok = value == "true" || value == "false"
	case "non-empty string":
		s, isString := value.(string)
		ok = isString && s != ""
	}
	if ok {
		return ""
	}
	return fmt.Sprintf("wrong type or value (got %T, want %s)", value, want)
}

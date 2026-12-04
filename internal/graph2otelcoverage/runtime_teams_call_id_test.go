// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const teamsCallRosterID = "dashboard/teams/panel-1001/A/log/teams.call_participant"

// A blank ID here lets the offline fixture choose an example from a real call.
// The witness below requires an explicit nonblank ID and never selects another.
func originalCallRoster(frames []otlp.LogResource, tenant, callID string) otlp.LogResource {
	type key struct {
		id string
		at time.Time
	}
	original := func(row otlp.LogRecord) bool {
		id := voiceText(row, "call_id")
		return row.Attrs["tenant_id"] == tenant && row.Attrs["version"] == int64(1) &&
			id != "" && (callID == "" || id == callID) && !row.ObservedTime.IsZero()
	}
	for _, frame := range frames {
		calls, streams := map[key]otlp.LogRecord{}, map[key]otlp.LogRecord{}
		for _, row := range frame.Records {
			if !original(row) {
				continue
			}
			k := key{voiceText(row, "call_id"), row.ObservedTime}
			switch row.EventName {
			case "teams.call":
				calls[k] = row
			case "teams.call_stream":
				if voiceText(row, "stream_id") != "" {
					streams[k] = row
				}
			}
		}
		for _, row := range frame.Records {
			if row.EventName != "teams.call_participant" || !original(row) || voiceText(row, "identity_kind") != "user" {
				continue
			}
			k := key{voiceText(row, "call_id"), row.ObservedTime}
			call, hasCall := calls[k]
			stream, hasStream := streams[k]
			if hasCall && hasStream && row.Time.Equal(call.Time) {
				frame.Records = []otlp.LogRecord{call, stream, row}
				return frame
			}
		}
	}
	return otlp.LogResource{}
}

func withTeamsCallRoster(c catalogue, frames []otlp.LogResource, tenant, callID string, fallback inputWitness) inputWitness {
	return func(r requirement) (bool, error) {
		if r.id != teamsCallRosterID {
			return fallback(r)
		}
		if tenant == "" || callID == "" {
			return false, nil
		}
		frame := originalCallRoster(frames, tenant, callID)
		if len(frame.Records) == 0 {
			return false, nil
		}
		i, err := observed(c, tenant, nil, []otlp.LogResource{frame})
		if err != nil {
			return false, err
		}
		return i.teamsCallRosterInput(r, tenant, callID)
	}
}

// Bind only the pinned nonempty Call ID text input. Comparing the normalized
// percent encodings is exact raw ID equality for the selected fixture value.
// This is positive input evidence, not interpolation, navigation or LogQL execution.
func (i observation) teamsCallRosterInput(r requirement, tenant, callID string) (bool, error) {
	const gate = `{{if eq "${call_id:percentencode}" ""}}{{else}}{{if (eq (.call_id | urlquery | replace "+" "%20") "${call_id:percentencode}")}}yes{{end}}{{end}}`
	x := r.expr
	if r.id != teamsCallRosterID || r.context == nil || r.context.variables["call_id"]["kind"] != "TextVariable" ||
		x == nil || x.typ != stream || len(r.selectors) != 1 || r.selectors[0] != x || len(x.stages) != 6 {
		return false, nil
	}
	s := x.stages
	isFilter := func(stage logStage, m matcher) bool {
		return stage.op == "filter" && stage.filter != nil && stage.filter.op == "" && stage.filter.match == m
	}
	if !isFilter(s[0], matcher{"event_name", "=", "teams.call_participant"}) ||
		!isFilter(s[1], matcher{"tenant_id", "=~", "$tenant"}) ||
		s[2].op != "label_format" || len(s[2].formats) != 1 || s[2].formats[0].dest != "g2o_match" ||
		s[2].formats[0].rename || s[2].formats[0].value != gate ||
		!isFilter(s[3], matcher{"g2o_match", "=", "yes"}) || s[4].op != "drop" || !slices.Equal(s[4].keys, []string{"g2o_match"}) || s[5].op != "keep" {
		return false, nil
	}
	// Keep the pinned tenant matcher (explicit saved All), and narrow the
	// input further to the fixture tenant. Do not discover tenant options.
	if all, known := matcherValue(s[1].filter.match, r.context); !known || all != ".*" {
		return false, nil
	}
	exact := func(key, value string) logStage {
		return logStage{op: "filter", filter: &labelFilter{match: matcher{key, "=", value}}}
	}
	bound := *x
	bound.stages = slices.Replace(slices.Clone(s), 2, 5, exact("tenant_id", tenant), exact("call_id", callID))
	r.expr, r.selectors = &bound, []*queryExpr{&bound}
	return i.witness(r)
}

func checkTeamsCallRosterRemovals(t *testing.T, c catalogue, pending fs.FS, reqs []requirement, baseline inputWitness, frame otlp.LogResource, callID string) {
	t.Helper()
	withoutField := frame
	withoutField.Records = slices.Clone(frame.Records)
	row := &withoutField.Records[2]
	row.Attrs = maps.Clone(row.Attrs)
	delete(row.Attrs, "user_principal_name")
	for _, tc := range []struct {
		name, tenant, id string
		frames           []otlp.LogResource
	}{
		{"wrong_tenant", fixtureTenant, callID, []otlp.LogResource{frame}},
		{"wrong_call_id", voiceTenant, callID + "-different", []otlp.LogResource{frame}},
		{"blank_call_id", voiceTenant, "", []otlp.LogResource{frame}},
		{"removed_stream", voiceTenant, callID, withoutEvent([]otlp.LogResource{frame}, "teams.call_stream")},
		{"removed_kept_field", voiceTenant, callID, []otlp.LogResource{withoutField}},
	} {
		t.Run("actual_teams_call_roster_input/"+tc.name, func(t *testing.T) {
			// Only this target's input changed; preserve all other verdicts from the
			// full capture and require exactly this diagnostic from the real ratchet.
			problems := checkPending(pending, reqs, withTeamsCallRoster(c, tc.frames, tc.tenant, tc.id, baseline))
			if len(problems) != 1 || !strings.HasPrefix(problems[0].Error(), teamsCallRosterID+" (") ||
				!strings.HasSuffix(problems[0].Error(), ": uncovered and not pending in teams-calls.json") {
				t.Fatalf("expected only the selected roster target to be uncovered, got %v", problems)
			}
			t.Logf("selected input control correctly failed: %v", problems[0])
		})
	}
}

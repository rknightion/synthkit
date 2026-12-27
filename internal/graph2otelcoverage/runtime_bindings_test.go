// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const collectorLabel = "io_m7kni_exporter_collector_name"

// For each requirement, try one literal option at a time across every
// occurrence. Different selectors cannot silently choose different sites.
// The picker and target captures are separate so a control can supply a real
// option from the wrong tenant while keeping all target rows unchanged.
func (i observation) withBindings(c catalogue, picker observation, tenant string, fallback inputWitness) inputWitness {
	type key struct{ board, name string }
	options := map[key][]string{}
	return func(r requirement) (bool, error) {
		if r.context == nil || r.expr == nil {
			return fallback(r)
		}
		ctx := *r.context
		board, _, _ := strings.Cut(strings.TrimPrefix(r.id, "dashboard/"), "/")
		collector := false
		sites := false
		for _, s := range r.selectors {
			for _, m := range s.matchers {
				collector = collector || m.value == "$collector"
				sites = sites || m.value == "$sites"
			}
		}
		if board != "teams" && r.signal.family != "selfobs-collectors" && !collector && !strings.HasPrefix(r.signal.family, "teams-") && r.signal.family != "m365-teams" {
			return fallback(r)
		}
		if r.expr.op == "label_values" {
			options, err := picker.scopedLabelValues(c, r.context, tenant, variableTenantExact)
			if errors.Is(err, errScopedVariableUnsupported) {
				return false, nil
			}
			return len(options) > 0, err
		}
		choice := "tenant"
		if sites {
			choice = "sites"
		}
		if collector {
			choice = "collector"
		}
		k := key{board, choice}
		values, ok := options[k]
		if !ok {
			variable := ctx.variables[choice]
			spec := obj(variable["spec"])
			q := obj(spec["query"])
			sel, label, err := scopedVariablePlan(c, variable)
			if errors.Is(err, errScopedVariableUnsupported) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			switch choice {
			case "tenant":
				if label != "tenant_id" || sel.op != teamsAvailability || slices.ContainsFunc(sel.matchers, usesVariable) {
					return false, nil
				}
			case "collector", "sites":
				if !slices.Equal(sel.matchers, []matcher{{"tenant_id", "=~", "$tenant"}}) {
					return false, nil
				}
				if choice == "collector" && (label != collectorLabel || sel.op != teamsAvailability) || choice == "sites" && (label != "site" || sel.op != teamsStreams) {
					return false, nil
				}
			}
			values, err = picker.scopedLabelValues(c, &queryContext{wrapper: variable, query: q, variables: ctx.variables}, tenant, variableTenantExact)
			if errors.Is(err, errScopedVariableUnsupported) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			options[k] = values
		}
		ctx.literals = map[string]string{"tenant": tenant}
		r.context = &ctx
		if r.signal.kind == "log" && (r.signal.family == "teams-calls" || strings.Contains(text(obj(ctx.query["spec"])["expr"]), "$pivot_")) {
			// Text inputs have no picker. Use an actual nonblank example from
			// this event under the selected tenant, then require exact equality.
			for _, row := range i.records[r.signal.name] {
				if row.metadata["tenant_id"] != tenant {
					continue
				}
				for field, name := range textFields {
					if value := row.metadata[field]; value != "" && ctx.variables[name]["kind"] == "TextVariable" && ctx.literals[name] == "" {
						ctx.literals[name] = value
					}
				}
				// Prefer an observed poor stream for the selected-user ratio.
				if row.metadata["stream_health"] == "poor" && row.metadata["caller_user_principal_name"] != "" && ctx.variables["user"]["kind"] == "TextVariable" {
					ctx.literals["user"] = row.metadata["caller_user_principal_name"]
					break
				}
			}
		}
		for _, value := range values {
			ctx.literals[choice] = value
			if yes, err := i.witness(r); yes || err != nil {
				return yes, err
			}
		}
		return false, nil
	}
}

var textFields = map[string]string{
	"device_id": "pivot_device", "app_id": "pivot_app", "user_principal_name": "pivot_account",
	"call_id": "call_id", "organizer_user_principal_name": "user", "caller_user_principal_name": "user",
}

// These exact templates compare percent-encoded inputs with the same
// encoding of the raw field. No other template is evaluated by this rule.
func (in inputMatchers) textGate(f labelFormat, labels map[string]string) bool {
	if in.context == nil || f.dest != "g2o_match" {
		return false
	}
	values := in.context.literals
	switch f.value {
	case `{{if eq "${call_id:percentencode}" ""}}{{else}}{{if (eq (.call_id | urlquery | replace "+" "%20") "${call_id:percentencode}")}}yes{{end}}{{end}}`:
		return values["call_id"] != "" && labels["call_id"] == values["call_id"]
	case `{{if eq "${user:percentencode}" ""}}{{else}}{{if (eq (.organizer_user_principal_name | urlquery | replace "+" "%20") "${user:percentencode}")}}yes{{end}}{{end}}`:
		return values["user"] != "" && labels["organizer_user_principal_name"] == values["user"]
	case `{{if eq "${user:percentencode}" ""}}{{else}}{{if or (eq (.caller_user_principal_name | urlquery | replace "+" "%20") "${user:percentencode}") (eq (.callee_user_principal_name | urlquery | replace "+" "%20") "${user:percentencode}")}}yes{{end}}{{end}}`:
		return values["user"] != "" && (labels["caller_user_principal_name"] == values["user"] || labels["callee_user_principal_name"] == values["user"])
	}
	return false
}

func checkBoundInputs(t *testing.T, c catalogue, reqs []requirement, health, voice, sites observation) {
	t.Helper()
	for _, tc := range []struct {
		id                    string
		target, picker, wrong observation
		tenant, other         string
	}{
		{"dashboard/main/panel-392/A/metric/teams.calls", voice, sites, health, voiceTenant, fixtureTenant},
		{"dashboard/teams/panel-67/A/log/teams.call_stream", voice, sites, health, voiceTenant, fixtureTenant},
		{"dashboard/teams/panel-4004/A/log/teams.call_stream", voice, sites, health, voiceTenant, fixtureTenant},
		{"dashboard/main/panel-558/A/log/m365.teams_app", health, health, sites, fixtureTenant, voiceTenant},
		{"dashboard/teams/panel-43/A/metric/teams.streams", voice, sites, health, voiceTenant, fixtureTenant},
		{"dashboard/main/panel-483/A/metric/graph2otel.collector.expected_interval", health, health, sites, fixtureTenant, voiceTenant},
	} {
		t.Run("literal/"+tc.id, func(t *testing.T) {
			n := slices.IndexFunc(reqs, func(r requirement) bool { return r.id == tc.id })
			if n < 0 {
				t.Fatal("missing pinned target")
			}
			r := reqs[n]
			for _, arm := range []struct {
				picker observation
				tenant string
				want   bool
			}{{tc.picker, tc.tenant, true}, {tc.wrong, tc.other, false}, {tc.wrong, tc.tenant, false}} {
				yes, err := tc.target.withBindings(c, arm.picker, arm.tenant, tc.target.witness)(r)
				if err != nil || yes != arm.want {
					t.Fatalf("selected input: got %t, %v, want %t", yes, err, arm.want)
				}
			}
		})
	}
}

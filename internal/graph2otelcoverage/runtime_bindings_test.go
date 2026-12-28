// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"errors"
	"maps"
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
		// Each main-dashboard pivot selects a specific field. An event can
		// carry several identifiers for one variable (e.g. both message IDs).
		// Bind the one used by the parsed filter, never a map iteration winner.
		for _, sel := range r.selectors {
			for _, stage := range sel.stages {
				if stage.op != "filter" || stage.filter.op != "" {
					continue
				}
				m := stage.filter.match
				name := textFields[m.key]
				if !strings.HasPrefix(name, "pivot_") || m.op != "=" || m.value != "$"+name || ctx.variables[name]["kind"] != "TextVariable" || ctx.literals[name] != "" {
					continue
				}
				for _, row := range i.records[r.signal.name] {
					if v := row.metadata[m.key]; row.metadata["tenant_id"] == tenant && v != "" && !strings.Contains(v, "`") {
						ctx.literals[name] = v
						break
					}
				}
			}
		}
		if r.signal.kind == "log" && r.signal.family == "teams-calls" {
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
			if graphActivityExponential(r.signal.name) {
				return i.nativeQuantile(r, tenant), nil
			}
			if yes, err := i.witness(r); yes || err != nil {
				return yes, err
			}
		}
		return false, nil
	}
}

var textFields = map[string]string{
	"device_id": "pivot_device", "device_name": "pivot_device",
	"app_id": "pivot_app", "application_id": "pivot_app", "service_principal_id": "pivot_app",
	"user_principal_name": "pivot_account", "upn": "pivot_account", "account_upn": "pivot_account",
	"network_message_id": "pivot_message", "internet_message_id": "pivot_message",
	"alert_id": "pivot_alert", "provider_alert_id": "pivot_alert", "incident_id": "pivot_incident",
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

// For each text picker and the native histogram selectors, keep the real
// target while removing just the picker, then do the converse. A tenant
// option from another registered office must not qualify either.
func checkMainBindings(t *testing.T, c catalogue, reqs []requirement, office, devices, directory, risk, network, audit capture) {
	t.Helper()
	for _, tc := range []struct {
		id            string
		in            capture
		tenant, pivot string
	}{
		{"556/A/log/defender.device_info", office, fixtureTenant, "pivot_device"},
		{"558/A/log/entra.deleted_item", directory, directoryTenant, "pivot_app"},
		{"560/A/log/entra.signin", office, fixtureTenant, "pivot_account"},
		{"562/A/log/m365.audit", audit, fixtureTenant, "pivot_message"},
		{"564/B/log/entra.security_alert", risk, riskTenant, "pivot_alert"},
		{"566/A/log/entra.security_alert", risk, riskTenant, "pivot_incident"},
		{"116/A/metric/entra.graph_activity.request.duration", office, fixtureTenant, ""},
		{"117/A/metric/entra.graph_activity.response.size", office, fixtureTenant, ""},
		{"123/A/log/entra.network_access_traffic", network, directoryTenant, ""},
		{"221/A/metric/intune.uxa.app_health.mean_time_to_failure_minutes", devices, deviceTenant, ""},
	} {
		t.Run("main_binding/"+tc.id, func(t *testing.T) {
			n := slices.IndexFunc(reqs, func(r requirement) bool { return r.id == "dashboard/main/panel-"+tc.id })
			if n < 0 {
				t.Fatal("missing pinned target")
			}
			r := reqs[n]
			check := func(target, picker capture, tenant string, want bool) {
				t.Helper()
				if ok, err := target.withBindings(c, picker.observation, tenant, target.witness)(r); ok != want || err != nil {
					t.Fatalf("got %v, %v, want %v", ok, err, want)
				}
			}
			check(tc.in, tc.in, tc.tenant, true)
			check(tc.in, tc.in.withoutInstrument(c, "graph2otel.collector.availability"), tc.tenant, false)
			other, id := office, fixtureTenant
			if tc.tenant == id {
				other, id = risk, riskTenant
			}
			check(tc.in, other, id, false)
			removed := tc.in.withoutInstrument(c, r.signal.name)
			if r.signal.kind == "log" {
				removed = tc.in.withoutEvents(r.signal.name)
			}
			check(removed, tc.in, tc.tenant, false)
			if tc.pivot != "" {
				ctx := *r.context
				ctx.variables = maps.Clone(ctx.variables)
				delete(ctx.variables, tc.pivot)
				r.context = &ctx
				check(tc.in, tc.in, tc.tenant, false)
			}
		})
	}
}

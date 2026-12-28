// SPDX-License-Identifier: AGPL-3.0-only

package entragovernance_test

import (
	"context"
	"fmt"
	"maps"
	"testing"
	"time"

	gov "github.com/rknightion/synthkit/internal/construct/graph2otel/entra-governance"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capture struct {
	metrics   map[string]otlp.Metric
	logs      []otlp.LogRecord
	intervals map[string]time.Duration
}

func (c *capture) Log(transport common.Transport, r otlp.LogRecord) {
	if transport != common.TransportGraph {
		panic("unexpected log transport")
	}
	c.logs = append(c.logs, r)
}
func (c *capture) Metric(m otlp.Metric) {
	if _, exists := c.metrics[m.Name]; exists {
		panic("instrument has two owners: " + m.Name)
	}
	c.metrics[m.Name] = m
}
func (c *capture) CollectorInterval(v common.Collector) { c.intervals[v.Name] = v.Interval }
func (*capture) StartupLog(otlp.LogRecord)              { panic("family emitted startup") }
func (*capture) ProcessMetric(otlp.Metric)              { panic("family emitted a process metric") }
func (*capture) SeriesTotal()                           { panic("family emitted series total") }

func estate() *common.World {
	w := &common.World{TenantID: "00000000-0000-8000-a000-000000000001", Seed: 17, Sites: make([]common.Site, 2)}
	for i := range 48 {
		w.Users = append(w.Users, common.User{ID: fmt.Sprintf("fictional-%02d", i), DisplayName: fmt.Sprintf("User %02d", i), UPN: fmt.Sprintf("user%02d@example.com", i)})
	}
	return w
}

func family(t *testing.T) common.Family {
	t.Helper()
	f, err := (gov.Config{Enabled: true}).Build()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func poll(t *testing.T, f common.Family, w *common.World, at time.Time) *capture {
	t.Helper()
	c := &capture{metrics: make(map[string]otlp.Metric), intervals: make(map[string]time.Duration)}
	if err := f.Emit(context.Background(), &common.Tick{World: w, Now: at, Emitter: c}); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestSnapshotCountsAndIdentityJoins(t *testing.T) {
	w := estate()
	at := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	got := poll(t, family(t), w, at)
	users := make(map[string]common.User)
	for _, u := range w.Users {
		users[u.ID] = u
	}
	type key [3]string
	tuple := func(a map[string]any, labels ...string) (k key) {
		for i, label := range labels {
			v, ok := a[label].(string)
			if !ok || v == "" {
				t.Fatalf("missing %s in %v", label, a)
			}
			k[i] = v
		}
		return k
	}
	logCounts := func(event string, selectRow func(otlp.LogRecord) bool, labels ...string) map[key]float64 {
		counts := make(map[key]float64)
		for _, r := range got.logs {
			if r.EventName == event && (selectRow == nil || selectRow(r)) {
				counts[tuple(r.Attrs, labels...)]++
			}
		}
		return counts
	}
	assertBuckets := func(metric string, want map[key]float64, labels ...string) {
		t.Helper()
		m, ok := got.metrics[metric]
		if !ok || len(want) == 0 || m.Kind != otlp.MetricGauge || m.Temporality != otlp.TemporalityCumulative {
			t.Fatalf("missing populated native gauge %s", metric)
		}
		counts := make(map[key]float64)
		for _, p := range m.Numbers {
			k := tuple(p.Attrs, labels...)
			if _, duplicate := counts[k]; duplicate || len(p.Attrs) != len(labels) || !p.Time.Equal(at) {
				t.Fatalf("%s has duplicate or unbounded keys or wrong time: %+v", metric, p)
			}
			counts[k] = p.Value
		}
		if !maps.Equal(counts, want) {
			t.Errorf("%s = %v, counted from log twins %v", metric, counts, want)
		}
	}
	assertBuckets("entra.roles.members.total", logCounts("entra.role_member", func(r otlp.LogRecord) bool { return r.Attrs["assignment_type"] == "standing" }, "role_name"), "role_name")
	assertBuckets("entra.pim.assignments.total", logCounts("entra.role_member", func(r otlp.LogRecord) bool { return r.Attrs["assignment_type"] != "standing" }, "role_name", "assignment_type"), "role_name", "assignment_type")
	assertBuckets("entra.pim.permanent_assignments.total", logCounts("entra.role_member", func(r otlp.LogRecord) bool {
		return r.Attrs["assignment_type"] == "active" && r.Attrs["permanent"] == "true"
	}, "role_name"), "role_name")
	assertBuckets("entra.access_reviews.total", logCounts("entra.access_review", nil, "status"), "status")
	assertBuckets("entra.access_reviews.instances", logCounts("entra.access_review_instance", nil, "status"), "status")
	assertBuckets("entra.access_reviews.decisions", logCounts("entra.access_review_decision", nil, "decision", "applied_result"), "decision", "applied_result")
	assertBuckets("entra.directory_recovery.snapshots", logCounts("entra.directory_recovery_snapshot", nil))
	assertBuckets("entra.directory_recovery.jobs", logCounts("entra.directory_recovery_job", nil))
	assertBuckets("entra.directory_recovery.jobs_by_status", logCounts("entra.directory_recovery_job", nil, "status"), "status")
	assertBuckets("entra.secure_score.control_profiles.by_category", logCounts("entra.secure_score_control_profile", nil, "category"), "category")
	retained := make(map[any]any)
	roleDefs := make(map[any]any)
	for _, r := range got.logs {
		if !r.Time.IsZero() || r.Body == "" {
			t.Fatalf("missing body or state log backdated: %+v", r)
		}
		switch r.EventName {
		case "entra.role_definition":
			roleDefs[r.Attrs["id"]] = r.Attrs["display_name"]
		case "entra.access_review_instance":
			retained[r.Attrs["id"]] = r.Attrs["definition_id"]
		}
	}
	for _, r := range got.logs {
		switch r.EventName {
		case "entra.role_member", "entra.access_review_decision":
			id, _ := r.Attrs["principal_id"].(string)
			u, ok := users[id]
			if !ok {
				t.Fatalf("principal %q does not join to a tenant user", id)
			}
			if r.EventName == "entra.role_member" {
				if r.Attrs["assignment_type"] == "standing" && r.Attrs["principal_user_principal_name"] != u.UPN {
					t.Fatal("standing member UPN did not join")
				}
				if r.Attrs["assignment_type"] != "standing" && r.Attrs["principal_user_principal_name"] != nil {
					t.Fatal("schedule invented principal metadata")
				}
				continue
			}
			if r.Attrs["user_principal_name"] != u.UPN || retained[r.Attrs["instance_id"]] != r.Attrs["definition_id"] || roleDefs[r.Attrs["resource_id"]] != r.Attrs["resource_display_name"] {
				t.Fatalf("decision did not join person, instance and role: %+v", r.Attrs)
			}
			if r.Attrs["decision"] == "NotReviewed" && (r.Attrs["reviewed_by_id"] != nil || r.Attrs["reviewed_date_time"] != nil) {
				t.Fatal("unreviewed decision invented a reviewer or date")
			}
		case "entra.pim_role_policy":
			if roleDefs[r.Attrs["role_definition_id"]] == nil {
				t.Fatal("policy did not join its role definition")
			}
		}
	}
}

func TestDirectoryRoleMemberReviewSubjects(t *testing.T) {
	const role = "Security Reader"
	got := poll(t, family(t), estate(), time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC))
	standing, active, eligible := map[string]int{}, map[string]int{}, map[string]int{}
	var roleID string
	for _, r := range got.logs {
		a := r.Attrs
		if r.EventName != "entra.role_member" || a["role_name"] != role {
			continue
		}
		id := a["principal_id"].(string)
		switch a["assignment_type"] {
		case "standing":
			standing[id] = 1
			roleID = a["role_id"].(string)
		case "active":
			active[id]++
		case "eligible":
			eligible[id]++
		}
	}
	var eligibleOnly, scheduleOnly string
	for id := range eligible {
		if standing[id] == 0 {
			if active[id] == 0 {
				eligibleOnly = id
			} else {
				scheduleOnly = id
			}
		}
	}
	if roleID == "" || eligibleOnly == "" || scheduleOnly == "" {
		t.Fatal("fixture must distinguish standing members from active and eligible-only schedules")
	}

	query := "/v1.0/directoryRoles/" + roleID + "/members"
	var definitionID string
	for _, r := range got.logs {
		if r.EventName == "entra.access_review" && r.Attrs["scope_query"] == query && r.Attrs["scope_odata_type"] == "accessReviewQueryScope" {
			definitionID = r.Attrs["id"].(string)
		}
	}
	if definitionID == "" {
		t.Fatalf("missing definition for member query %s", query)
	}
	instances := make(map[string]map[string]int)
	for _, r := range got.logs {
		if r.EventName == "entra.access_review_instance" && r.Attrs["definition_id"] == definitionID {
			if r.Attrs["scope_query"] != query || r.Attrs["scope_odata_type"] != "accessReviewQueryScope" {
				t.Fatalf("instance does not preserve its definition's member scope: %+v", r.Attrs)
			}
			instances[r.Attrs["id"].(string)] = make(map[string]int)
		}
	}
	if len(instances) != 2 {
		t.Fatalf("got %d scoped instances, want current and previous rounds", len(instances))
	}
	for _, r := range got.logs {
		if r.EventName != "entra.access_review_decision" || r.Attrs["definition_id"] != definitionID {
			continue
		}
		counts, ok := instances[r.Attrs["instance_id"].(string)]
		if !ok || r.Attrs["resource_display_name"] != role {
			t.Fatalf("decision does not join its scoped instance and role: %+v", r.Attrs)
		}
		counts[r.Attrs["principal_id"].(string)]++
	}
	for instance, counts := range instances {
		if counts[eligibleOnly] != 0 {
			t.Errorf("instance %s reviewed an eligible-only principal outside its member query", instance)
		}
		if counts[scheduleOnly] != 0 {
			t.Errorf("instance %s treated an active PIM schedule as a directory-role member fact", instance)
		}
		if !maps.Equal(counts, standing) {
			t.Errorf("instance %s decisions = %v, want one decision per standing user %v", instance, counts, standing)
		}
	}
}

func TestCollectorOwnershipAndCadence(t *testing.T) {
	w := estate()
	inventory, err := directoryfacts.NewApplicationInventory(w)
	if err != nil {
		t.Fatal(err)
	}
	f, err := (gov.Config{Enabled: true}).BuildWithInventory(&inventory)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]time.Duration{
		"entra.roles":           10 * time.Minute,
		"entra.recommendations": 30 * time.Minute, "entra.service_activity": 30 * time.Minute,
		"entra.access_reviews": time.Hour, "entra.directory_recovery": time.Hour,
		"entra.role_definitions": time.Hour, "entra.secure_score": time.Hour,
		"entra.pim_alerts": 6 * time.Hour, "entra.pim_role_policies": 6 * time.Hour,
	}
	registered := make(map[string]time.Duration)
	for _, c := range f.Collectors {
		if _, exists := registered[c.Name]; exists || c.Transport != common.TransportGraph {
			t.Fatalf("invalid collector: %+v", c)
		}
		registered[c.Name] = c.Interval
	}
	if !maps.Equal(registered, want) {
		t.Fatalf("collectors = %v, want %v", registered, want)
	}
	at := time.Date(2030, 1, 3, 12, 0, 0, 0, time.UTC)
	first := poll(t, f, w, at)
	if !maps.Equal(first.intervals, want) {
		t.Fatalf("reported intervals = %v", first.intervals)
	}
	assertGovernanceSnapshot(t, first, inventory.Applications[1].Principal)
	for _, tc := range []struct {
		elapsed       time.Duration
		metric, event string
		want          bool
	}{
		{time.Minute, "entra.secure_score.current", "entra.role_member", false},
		{10 * time.Minute, "entra.roles.members.total", "entra.role_member", true},
		{30 * time.Minute, "entra.recommendations.total", "entra.recommendation", true},
		{31 * time.Minute, "entra.secure_score.current", "entra.access_review_decision", false},
		{time.Hour, "entra.secure_score.current", "entra.access_review_decision", true},
		{2 * time.Hour, "entra.pim.alert.count", "entra.pim_alert", false},
		{6 * time.Hour, "entra.pim.alert.count", "entra.pim_alert", true},
	} {
		got := poll(t, f, w, at.Add(tc.elapsed))
		if tc.elapsed == 6*time.Hour {
			assertGovernanceSnapshot(t, got, inventory.Applications[1].Principal)
		}
		for name, initial := range first.metrics {
			points := got.metrics[name].Numbers
			if len(points) != len(initial.Numbers) {
				t.Fatalf("at %s: %s has %d points, want %d", tc.elapsed, name, len(points), len(initial.Numbers))
			}
			for _, p := range points {
				if !p.Time.Equal(at.Add(tc.elapsed)) {
					t.Fatalf("%s observed at %s after %s", name, p.Time, tc.elapsed)
				}
			}
		}
		if got.metrics[tc.metric].Numbers[0].Value != first.metrics[tc.metric].Numbers[0].Value {
			t.Errorf("at %s: unexpected change to %s", tc.elapsed, tc.metric)
		}
		if tc.elapsed == time.Minute && len(got.logs) != 0 {
			t.Fatal("reader repeated governance logs")
		}
		if duplicate := poll(t, f, w, at.Add(tc.elapsed)); len(duplicate.metrics)+len(duplicate.logs) != 0 {
			t.Fatal("duplicate governance observation")
		}

		event := false
		for _, r := range got.logs {
			if r.EventName == tc.event {
				event = true
			}
		}
		if event != tc.want {
			t.Errorf("at %s: %s present=%t, want %t", tc.elapsed, tc.event, event, tc.want)
		}
	}
}

// The pinned collectors' testdata/signals.json at graph2otel 752c2ae lists
// the family gauges and log events. Count rows for the 48-user estate.
func assertGovernanceSnapshot(t *testing.T, got *capture, sp directoryfacts.ServicePrincipal) {
	t.Helper()
	units := map[string]string{
		"entra.pim.assignments.total":                     "{assignment}",
		"entra.pim.permanent_assignments.total":           "{assignment}",
		"entra.roles.members.total":                       "{member}",
		"entra.recommendations.impacted_resources.total":  "{resource}",
		"entra.recommendations.total":                     "{recommendation}",
		"entra.service_activity.network_access_apps":      "{app}",
		"entra.service_activity.network_access_branches":  "{branch}",
		"entra.service_activity.network_access_users":     "{user}",
		"entra.service_activity.signins":                  "{signin}",
		"entra.access_reviews.decisions":                  "{decision}",
		"entra.access_reviews.instances":                  "{instance}",
		"entra.access_reviews.total":                      "{review}",
		"entra.directory_recovery.jobs":                   "{job}",
		"entra.directory_recovery.jobs_by_status":         "{job}",
		"entra.directory_recovery.newest_snapshot_age":    "s",
		"entra.directory_recovery.snapshots":              "{snapshot}",
		"entra.role_definitions.definitions":              "{definition}",
		"entra.secure_score.by_category":                  "{score}",
		"entra.secure_score.control_profiles.by_category": "{control}",
		"entra.secure_score.control_profiles.by_status":   "{control}",
		"entra.secure_score.current":                      "{score}",
		"entra.secure_score.max":                          "{score}",
		"entra.secure_score.max_by_category":              "{score}",
		"entra.secure_score.peer_average":                 "{score}",
		"entra.secure_score.percentage":                   "%",
		"entra.pim.alert.configurations":                  "{configuration}",
		"entra.pim.alert.count":                           "{alert}",
		"entra.pim.alert.incidents":                       "{incident}",
		"entra.pim.role_policy.requirement":               "{policy}",
	}
	if len(got.metrics) != len(units) {
		t.Errorf("got %d instruments, want %d", len(got.metrics), len(units))
	}
	for name, unit := range units {
		m := got.metrics[name]
		if m.Kind != otlp.MetricGauge || m.Unit != unit || m.Temporality != otlp.TemporalityCumulative || len(m.Numbers) == 0 {
			t.Errorf("want populated %s gauge in %s, got %+v", name, unit, m)
		}
	}
	want := map[string]int{
		"entra.role_member":                  17,
		"entra.recommendation":               2,
		"entra.access_review":                2,
		"entra.access_review_decision":       8,
		"entra.access_review_instance":       4,
		"entra.directory_recovery_job":       1,
		"entra.directory_recovery_snapshot":  7,
		"entra.role_definition":              5,
		"entra.secure_score_control":         3,
		"entra.secure_score_control_profile": 3,
		"entra.pim_alert":                    3,
		"entra.pim_role_policy":              4,
	}
	counts := make(map[string]int)
	principals := 0
	for _, r := range got.logs {
		counts[r.EventName]++
		a := r.Attrs
		if a["principal_type"] == "service_principal" {
			principals++
			if r.EventName != "entra.role_member" || a["assignment_type"] != "standing" || a["role_name"] != "Security Reader" ||
				a["principal_id"] != string(sp.ObjectID) || a["principal_app_id"] != string(sp.AppID) || a["principal_display_name"] != sp.DisplayName {
				t.Errorf("unexpected standing principal: %+v", r)
			}
		}
	}
	if principals != 1 || !maps.Equal(counts, want) {
		t.Errorf("got %d principal rows and %v, want one principal and %v", principals, counts, want)
	}
}

func TestGovernanceInventoryGate(t *testing.T) {
	empty := &directoryfacts.ApplicationInventory{}
	f, err := (gov.Config{}).BuildWithInventory(empty)
	if err != nil || f.Emit != nil || len(f.Collectors)+len(f.Signals) != 0 {
		t.Fatalf("disabled governance registered output: %+v, %v", f, err)
	}
	if _, err := (gov.Config{Enabled: true}).BuildWithInventory(empty); err == nil {
		t.Fatal("accepted a supplied census without an ordinary application")
	}
}

func TestRecoverySnapshotReplacement(t *testing.T) {
	f, w := family(t), estate()
	// The quarter changes at midnight. Recovery polls hourly, while roles
	// refresh every ten minutes and service activity every half hour.
	at := time.Date(2030, 3, 31, 23, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		minutes   int
		jobs, age float64
	}{
		{0, 1, 5400}, {30, 1, 5400}, {60, 0, 9000}, {61, 0, 9000},
	} {
		got := poll(t, f, w, at.Add(time.Duration(tc.minutes)*time.Minute))
		jobs := got.metrics["entra.directory_recovery.jobs"].Numbers
		age := got.metrics["entra.directory_recovery.newest_snapshot_age"].Numbers
		status := got.metrics["entra.directory_recovery.jobs_by_status"].Numbers
		if len(jobs) != 1 || jobs[0].Value != tc.jobs || len(status) != int(tc.jobs) || len(age) != 1 || age[0].Value != tc.age {
			t.Fatalf("minute %d: recovery jobs %v, status %v, age %v", tc.minutes, jobs, status, age)
		}
	}
}

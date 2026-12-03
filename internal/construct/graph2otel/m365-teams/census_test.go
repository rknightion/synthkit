// SPDX-License-Identifier: AGPL-3.0-only

package m365teams

import (
	"reflect"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type capture struct {
	logs    map[string][]otlp.LogRecord
	metrics map[string]otlp.Metric
}

func (c *capture) sink() projection {
	c.logs = make(map[string][]otlp.LogRecord)
	c.metrics = make(map[string]otlp.Metric)
	return projection{
		log:    func(record otlp.LogRecord) { c.logs[record.EventName] = append(c.logs[record.EventName], record) },
		metric: func(metric otlp.Metric) { c.metrics[metric.Name] = metric },
	}
}

func (c *capture) gauge(t *testing.T, name, unit string, points int) []otlp.NumberPoint {
	t.Helper()
	m, ok := c.metrics[name]
	if !ok || m.Kind != otlp.MetricGauge || m.Monotonic || m.Unit != unit || len(m.Numbers) != points {
		t.Fatalf("%s = %+v, want %d gauge points with unit %q", name, m, points, unit)
	}
	return m.Numbers
}

func TestCensusProjection(t *testing.T) {
	now := time.Date(2027, 1, 4, 12, 0, 0, 0, time.UTC)
	inv := census{appsKnown: true, channelsKnown: true, teams: []team{
		{id: "synthetic-team-a", name: "Planning", description: "Planning group", visibility: "private", members: 7, guests: 2,
			apps: []app{{id: "synthetic-app-a", name: "Notes", distribution: "store", scope: "team"},
				{id: "synthetic-app-b", externalID: "synthetic-external", name: "Board", distribution: "sideloaded", scope: "team", grants: []string{"ChannelMessage.Read.Group", "ChannelSettings.Read.Group"}}},
			channels: []channel{{id: "synthetic-channel-a", name: "General", membership: "standard"},
				{id: "synthetic-channel-b", name: "Shared", membership: "shared", archived: true, email: "channel@example.org", files: "https://files.example.org/shared"}}},
		{id: "synthetic-team-b", name: "Archive", visibility: "hiddenMembership", archived: true, members: 3},
		{id: "synthetic-team-c", name: "General", visibility: "public", owners: 2, members: 5},
	}}
	var c capture
	projectCensus(now, &inv, c.sink())
	for _, name := range []string{"m365.team", "m365.team_channel", "m365.teams_app"} {
		for _, l := range c.logs[name] {
			if !l.Time.IsZero() {
				t.Errorf("%s invented a source event time: %v", name, l.Time)
			}
		}
	}
	teams, apps, channels := c.logs["m365.team"], c.logs["m365.teams_app"], c.logs["m365.team_channel"]
	if len(teams) != 3 || len(apps) != 2 || len(channels) != 2 || len(c.logs) != 3 {
		t.Fatalf("unexpected census logs: %v", c.logs)
	}
	if want := (map[string]any{"id": "synthetic-team-a", "display_name": "Planning", "description": "Planning group", "visibility": "private", "owners_count": "0", "members_count": "7", "guests_count": "2", "is_archived": false}); !reflect.DeepEqual(teams[0].Attrs, want) || teams[0].Body != "OWNERLESS team Planning: owners=0 members=7 guests=2 visibility=private" || teams[0].Severity != otlp.SeverityWarn || teams[1].Severity != otlp.SeverityInfo {
		t.Errorf("team twins: %+v", teams)
	}
	if want := (map[string]any{"team_id": "synthetic-team-a", "team_display_name": "Planning", "app_id": "synthetic-app-b", "app_display_name": "Board", "external_id": "synthetic-external", "distribution_method": "sideloaded", "scope": "team", "has_rsc_permissions": "true", "rsc_permissions": "ChannelMessage.Read.Group,ChannelSettings.Read.Group"}); !reflect.DeepEqual(apps[1].Attrs, want) || apps[1].Body != "REVIEW app Board in team Planning: distribution=sideloaded rsc=[ChannelMessage.Read.Group ChannelSettings.Read.Group]" || apps[1].Severity != otlp.SeverityWarn || apps[0].Severity != otlp.SeverityInfo {
		t.Errorf("app twins: %+v", apps)
	}
	if _, ok := apps[0].Attrs["rsc_permissions"]; ok {
		t.Error("empty grants must be absent")
	}
	if want := (map[string]any{"team_id": "synthetic-team-a", "team_display_name": "Planning", "id": "synthetic-channel-b", "display_name": "Shared", "membership_type": "shared", "is_archived": "true", "email_address": "channel@example.org", "files_folder_web_url": "https://files.example.org/shared"}); !reflect.DeepEqual(channels[1].Attrs, want) || channels[1].Body != "channel Shared in team Planning: membership=shared archived=true" || channels[1].Severity != otlp.SeverityInfo {
		t.Errorf("channel twin: %+v", channels[1])
	}
	if _, ok := channels[0].Attrs["email_address"]; ok {
		t.Error("unknown email must be absent")
	}
	if len(c.metrics) != 6 {
		t.Fatalf("unexpected census gauges: %+v", c.metrics)
	}
	for _, name := range []string{"m365.teams.ownerless.total", "m365.teams.with_guests.total"} {
		p := c.gauge(t, name, "1", 1)[0]
		if p.Value != 1 || len(p.Attrs) != 0 || !p.Time.Equal(now) || !p.Start.IsZero() {
			t.Errorf("%s = %+v, want one unlabelled gauge observation", name, p)
		}
	}
	for _, check := range []struct {
		name, key, key2 string
		want            map[string]float64
	}{
		{"m365.teams.total", "visibility", "", map[string]float64{"private": 1, "public": 1, "hiddenMembership": 1}},
		{"m365.teams.membership.total", "role", "", map[string]float64{"owner": 2, "member": 15, "guest": 2}},
		{"m365.teams.installed_apps.total", "distribution_method", "has_rsc_permissions", map[string]float64{"store/false": 1, "store/true": 0, "organization/false": 0, "organization/true": 0, "sideloaded/false": 0, "sideloaded/true": 1}},
		{"m365.teams.channels.total", "membership_type", "is_archived", map[string]float64{"standard/false": 1, "standard/true": 0, "private/false": 0, "private/true": 0, "shared/false": 0, "shared/true": 1}},
	} {
		got := make(map[string]float64)
		for _, pt := range c.gauge(t, check.name, "1", len(check.want)) {
			key, _ := pt.Attrs[check.key].(string)
			wantKeys := 1
			if check.key2 != "" {
				value, _ := pt.Attrs[check.key2].(string)
				key += "/" + value
				wantKeys++
			}
			if len(pt.Attrs) != wantKeys {
				t.Errorf("unexpected labels: %v", pt.Attrs)
			}
			got[key] = pt.Value
		}
		if !reflect.DeepEqual(got, check.want) {
			t.Errorf("%s = %v, want %v", check.name, got, check.want)
		}
	}
	inv.appsKnown, inv.channelsKnown = false, false
	projectCensus(now, &inv, c.sink())
	if len(c.metrics) != 4 || len(c.logs["m365.teams_app"]) != 2 || len(c.logs["m365.team_channel"]) != 2 {
		t.Fatalf("a late scope denial must omit the partial gauges but retain prior twins: %+v", c)
	}
	projectCensus(now, nil, c.sink())
	if len(c.metrics)+len(c.logs) != 0 {
		t.Fatal("unavailable census must not emit zeroes or twins")
	}
}

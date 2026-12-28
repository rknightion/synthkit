// SPDX-License-Identifier: AGPL-3.0-only

package runner

import (
	"context"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestGraph2otelTeamsResumeHandoffWithoutPoll(t *testing.T) {
	const name = "teams-resume"
	const tenant = "aaaaaaaa-aaaa-8aaa-aaaa-aaaaaaaaaaaa"
	reg := Catalog()
	bp := loadGraph2otelCase(t, reg, name, "", `    tenant:
      id: `+tenant+`
      domain: tenant.example.com
      user_count: 2
      sites: [{name: office, country: GB, time_zone: UTC}]
    m365_teams: {enabled: true}
    selfobs_collectors: {enabled: true}
    selfobs_exporter: {enabled: true}
`)
	metrics, logs := otlp.NewMetrics("", "", "", true), otlp.NewLogs("", "", "", true)
	metrics.Capture, logs.Capture = true, true
	r := New(Sinks{OTLPMetrics: metrics, OTLPLogs: logs}, reg, Options{SendShards: 1, SendDrainDeadline: time.Second})
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		r.DrainQueues(ctx)
	})
	if err := r.AddBlueprint(bp); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	var read int
	var inventory map[string]bool
	// Both sources poll initially. A same-day resume re-offers the census
	// alone. Only the hourly boundary should advance Graph and source counts.
	for i, step := range []struct {
		minute        int
		enabled       bool
		offers, polls int
	}{{0, true, 1, 1}, {1, false, 1, 1}, {2, true, 2, 1}, {3, false, 2, 1}, {4, true, 3, 1}, {60, true, 4, 2}} {
		now := start.Add(time.Duration(step.minute) * time.Minute)
		if i > 0 && step.minute < 60 {
			if _, err := r.SetGraph2otelArea(t.Context(), name, "m365-teams", step.enabled); err != nil {
				t.Fatal(err)
			}
		}
		if err := r.RunOnce(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		frames := logs.Captured()
		offered := map[string]bool{}
		usage := 0
		for _, frame := range frames[read:] {
			for _, rec := range frame.Records {
				if !step.enabled || !rec.ObservedTime.Equal(now) || rec.Attrs["tenant_id"] != tenant {
					t.Fatalf("minute %d: unexpected offer %s at %v", step.minute, rec.EventName, rec.ObservedTime)
				}
				switch rec.EventName {
				case "graph2otel.startup":
					if i != 0 {
						t.Fatal("startup repeated")
					}
					continue
				case "m365.teams_device_usage", "m365.team_activity":
					usage++
					continue
				case "m365.team", "m365.team_channel", "m365.teams_app":
				default:
					t.Fatalf("unexpected event %q", rec.EventName)
				}
				id, _ := rec.Attrs["id"].(string)
				if rec.EventName == "m365.teams_app" {
					id, _ = rec.Attrs["app_id"].(string)
				}
				key := rec.EventName + "/" + id
				if id == "" || offered[key] || !rec.Time.IsZero() {
					t.Fatalf("invalid census twin %s", key)
				}
				offered[key] = true
			}
		}
		read = len(frames)
		if i == 0 {
			inventory = offered
			if len(inventory) < 3 || usage != 3 {
				t.Fatal("expected one team with apps and channels, two device rows and one team usage row")
			}
		} else if usage != 0 || step.enabled && !maps.Equal(inventory, offered) {
			t.Fatalf("minute %d: census or usage replay mismatch", step.minute)
		}
		resources := metrics.Captured()
		if len(resources) != i+1 {
			t.Fatalf("missing metric resource at minute %d", step.minute)
		}
		var requests uint64
		got := map[string]float64{}
		censusPoints := 0
		for _, m := range resources[i].Metrics {
			if m.Name == "graph2otel.http.client.request.duration" {
				for _, p := range m.Histograms {
					if !p.Time.Equal(now) || !p.Start.Equal(start) || p.Attrs["tenant_id"] != tenant || p.Attrs["http.request.method"] != "GET" {
						t.Fatalf("invalid Graph point: %+v", p)
					}
					requests += p.Count
				}
			}
			for _, p := range m.Numbers {
				if !p.Time.Equal(now) {
					t.Fatalf("stale %s point at minute %d", m.Name, step.minute)
				}
				if strings.HasPrefix(m.Name, "m365.teams.") {
					censusPoints++
				}
				source, _ := p.Attrs["io.m7kni.exporter.collector.name"].(string)
				if source == "" {
					continue
				}
				key := source + "/"
				switch m.Name {
				case "graph2otel.collection.outcomes":
					key += p.Attrs["result"].(string)
				case "graph2otel.collection.last_timestamp":
					key += "last"
				case "graph2otel.ingest.source_records":
					key += "rows"
				case "graph2otel.record.outcomes":
					key += p.Attrs["outcome"].(string)
				case "graph2otel.ingest.emitted_points":
					key += p.Attrs["signal"].(string)
				default:
					continue
				}
				if _, dup := got[key]; dup || p.Attrs["tenant_id"] != tenant {
					t.Fatalf("duplicate or foreign %s", key)
				}
				got[key] = p.Value
			}
		}
		if !step.enabled {
			if len(got) != 0 || requests != 0 || censusPoints != 0 {
				t.Fatalf("muted Teams data at minute %d", step.minute)
			}
			continue
		}
		// The pinned teams collector reads one list, one detail, apps and
		// channels for the one team. teamsusage reads three distinct reports.
		if want := uint64(4*step.polls + 3); requests != want {
			t.Errorf("minute %d: Graph request count = %d, want %d", step.minute, requests, want)
		}
		// A census has 20 points. Usage has seven platforms, 30 days by five
		// activities, two dates and a concealment flag. Only the census repeats.
		want := map[string]float64{
			"m365.teams/metric": float64(20 * step.offers), "m365.teams/log": float64(len(inventory) * step.offers),
			"m365.teams/success": float64(step.polls), "m365.teams/last": float64(start.Add(time.Duration(step.polls-1) * time.Hour).Unix()),
			"m365.teams_usage/metric": 160, "m365.teams_usage/log": 3, "m365.teams_usage/success": 1, "m365.teams_usage/last": float64(start.Unix()),
		}
		for _, kind := range []string{"rows", "fetched", "mapped", "emitted"} {
			// teams.go accounts for the installed apps and channel rows too.
			want["m365.teams/"+kind] = float64(step.polls * len(inventory))
			want["m365.teams_usage/"+kind] = 33 // two users, one team and thirty trend rows
		}
		if censusPoints != 20 || !maps.Equal(got, want) {
			t.Errorf("minute %d: census points %d; accounting %v, want %v", step.minute, censusPoints, got, want)
		}
	}
}

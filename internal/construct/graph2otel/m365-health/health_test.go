// SPDX-License-Identifier: AGPL-3.0-only

package m365health

import (
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestHealthPollLifecycle(t *testing.T) {
	const seed = 0
	start := latestSlot(seed, time.Date(2026, 10, 28, 0, 0, 0, 0, time.UTC), 28*day)
	now := start.Add(15 * time.Minute)
	var history healthHistory
	var issues, posts []otlp.LogRecord
	poll := func(at time.Time) []otlp.Metric {
		issues, posts = nil, nil
		return history.poll(seed, at, func(r otlp.LogRecord) { issues = append(issues, r) }, func(r otlp.LogRecord) { posts = append(posts, r) })
	}
	checkTeamStatus := func(metrics []otlp.Metric, at time.Time, want float64) {
		t.Helper()
		for _, m := range metrics {
			if m.Name != "m365.service_health.status" || m.Unit != "1" || m.Kind != otlp.MetricGauge {
				continue
			}
			for _, p := range m.Numbers {
				if p.Attrs["service"] == "Microsoft Teams" && p.Value == want && p.Time.Equal(at) {
					return
				}
			}
		}
		t.Fatalf("missing Teams status %g: %+v", want, metrics)
	}
	checkTeamStatus(poll(now), now, 4)
	if len(issues) != 1 || len(posts) != 0 {
		t.Fatalf("cold poll returned issues=%d, posts=%d", len(issues), len(posts))
	}
	id := issues[0].Attrs["id"]
	poll(now.Add(15 * time.Minute))
	if len(issues) != 1 || issues[0].Attrs["id"] != id || len(posts) != 1 || posts[0].Attrs["issue_id"] != id || !posts[0].Time.Equal(start.Add(20*time.Minute)) {
		t.Fatalf("unlinked open repeat or timeline: issues=%+v posts=%+v", issues, posts)
	}
	poll(now.Add(30 * time.Minute))
	if len(issues) != 1 || len(posts) != 0 {
		t.Fatalf("open repeat should not replay the timeline: issues=%+v posts=%+v", issues, posts)
	}
	restored := start.Add(7 * time.Hour)
	checkTeamStatus(poll(restored), restored, 0)
	if len(issues) != 1 || issues[0].Attrs["id"] != id || issues[0].Attrs["is_resolved"] != "true" || issues[0].Attrs["description"] != "<p>Calling has recovered.</p>" || !issues[0].Time.Equal(start.Add(6*time.Hour+7*time.Minute)) || len(posts) != 1 {
		t.Fatalf("unlinked or mistimed closure: issues=%+v posts=%+v", issues, posts)
	}
	poll(start.Add(8 * time.Hour))
	if len(issues) != 0 || len(posts) != 0 {
		t.Fatalf("warm poll replayed history: issues=%+v posts=%+v", issues, posts)
	}
	history = healthHistory{}
	poll(start.Add(9 * time.Hour))
	if len(issues) != 0 || len(posts) != 0 {
		t.Fatalf("cold poll replayed historical closures or updates: issues=%+v posts=%+v", issues, posts)
	}
}

func TestHealthResumesTimelineWithinEventHorizon(t *testing.T) {
	const seed = 241
	start := latestSlot(seed, time.Date(2026, 10, 12, 12, 0, 0, 0, time.UTC), issueEvery)
	quick := start.Add(20 * time.Minute)
	end := start.Add(6*time.Hour + 7*time.Minute)
	final := end.Add(2 * time.Minute)
	for _, tc := range []struct {
		name        string
		first, next time.Time
		posts       []time.Time
		closure     bool
	}{
		{"48 hour pause before either update", start.Add(5 * time.Minute), start.Add(48*time.Hour + 5*time.Minute), []time.Time{quick, final}, true},
		{"cold prime after first update", quick, start.Add(48 * time.Hour), []time.Time{final}, true},
		{"closure at horizon", start.Add(5 * time.Minute), end.Add(165 * time.Hour), []time.Time{final}, true},
		{"post at horizon after closure expires", start.Add(5 * time.Minute), final.Add(165 * time.Hour), []time.Time{final}, false},
		{"both posts expired", start.Add(5 * time.Minute), final.Add(165*time.Hour + time.Nanosecond), nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var history healthHistory
			poll := func(at time.Time) (issues, posts []otlp.LogRecord) {
				history.poll(seed, at, func(r otlp.LogRecord) { issues = append(issues, r) }, func(r otlp.LogRecord) { posts = append(posts, r) })
				return issues, posts
			}
			open, posts := poll(tc.first)
			if len(open) != 1 || open[0].Attrs["is_resolved"] != "false" || !open[0].Time.IsZero() || len(posts) != 0 {
				t.Fatalf("cold poll must observe the open issue and prime without posts: issues=%+v posts=%+v", open, posts)
			}
			id := open[0].Attrs["id"]
			issues, posts := poll(tc.next)
			if tc.closure {
				if len(issues) != 1 || issues[0].Attrs["id"] != id || issues[0].Attrs["is_resolved"] != "true" || !issues[0].Time.Equal(end) || issues[0].Attrs["created_date_time"] != final.Format(time.RFC3339Nano) {
					t.Errorf("want linked closure at %v with final update at %v, got %+v", end, final, issues)
				}
			} else if len(issues) != 0 {
				t.Errorf("expired closure projected: %+v", issues)
			}
			if len(posts) != len(tc.posts) {
				t.Errorf("resumed poll projected %d posts, want %d at %v", len(posts), len(tc.posts), tc.posts)
			} else {
				for i, p := range posts {
					kind := "regular"
					if tc.posts[i].Equal(quick) {
						kind = "quick"
					}
					if !p.Time.Equal(tc.posts[i]) || p.Attrs["issue_id"] != id || p.Attrs["post_type"] != kind {
						t.Errorf("post %d: want %s on %v at %v, got %+v", i, kind, id, tc.posts[i], p)
					}
				}
			}
			issues, posts = poll(tc.next.Add(15 * time.Minute))
			if len(issues) != 0 || len(posts) != 0 {
				t.Errorf("next poll replayed the timeline or closure: issues=%+v posts=%+v", issues, posts)
			}
		})
	}
}

func TestOversizedPostKeepsValidUTF8AndOriginalLength(t *testing.T) {
	body := strings.Repeat("a", 8191) + "é"
	r := postRecord("TM-SYNTH-fixture", timelinePost{created: time.Date(2026, 10, 28, 8, 0, 0, 0, time.UTC), kind: "regular", html: body})
	got := r.Attrs["description"].(string)
	if len(got) != 8191 || !utf8.ValidString(got) || r.Attrs["description_original_length"] != float64(8193) || r.Attrs["body_truncated"] != "true" {
		t.Fatalf("truncation: bytes=%d, valid UTF-8=%v, original=%v, truncated=%v", len(got), utf8.ValidString(got), r.Attrs["description_original_length"], r.Attrs["body_truncated"])
	}
}

func TestIssueAndTimelineProjection(t *testing.T) {
	start := time.Date(2026, 9, 2, 8, 0, 0, 0, time.UTC)
	end := start.Add(6 * time.Hour)
	update := timelinePost{created: end.Add(5 * time.Minute), kind: "regular", html: "<p>Calls recovered.</p>"}
	issue := healthIssue{id: "TM001", title: "Example calling issue", classification: "incident", status: "serviceDegradation", service: "Microsoft Teams", start: start, modified: start}
	open := issueRecord(issue, nil)
	if open.Body != "Example calling issue [incident/serviceDegradation]: Microsoft Teams" || open.Severity != otlp.SeverityError || open.EventName != "m365.service_health_issue" || !open.Time.IsZero() || !open.ObservedTime.IsZero() {
		t.Fatalf("invalid open snapshot: %+v", open)
	}
	if want := (map[string]any{"id": "TM001", "title": "Example calling issue", "classification": "incident", "status": "serviceDegradation", "service": "Microsoft Teams", "is_resolved": "false", "start_date_time": "2026-09-02T08:00:00Z", "last_modified_date_time": "2026-09-02T08:00:00Z"}); !reflect.DeepEqual(open.Attrs, want) {
		t.Fatalf("open attributes = %#v, want %#v", open.Attrs, want)
	}
	issue.end, issue.modified, issue.status = end, update.created, "serviceRestored"
	closed := issueRecord(issue, &update)
	if closed.Attrs["id"] != open.Attrs["id"] || closed.Attrs["is_resolved"] != "true" || closed.Attrs["created_date_time"] != "2026-09-02T14:05:00Z" || closed.Severity != otlp.SeverityInfo || closed.EventName != open.EventName || !closed.Time.Equal(end) || !closed.ObservedTime.IsZero() {
		t.Fatalf("invalid closure: %+v", closed)
	}
	post := postRecord(issue.id, update)
	if post.Body != "Service-health post on issue TM001 (regular)" || post.Severity != otlp.SeverityInfo || post.EventName != "m365.service_health_post" || !post.Time.Equal(update.created) || !post.ObservedTime.IsZero() || !reflect.DeepEqual(post.Attrs, map[string]any{"issue_id": "TM001", "post_type": "regular", "content_type": "html", "description": "<p>Calls recovered.</p>", "body_truncated": "false"}) {
		t.Fatalf("invalid timeline event: %+v", post)
	}
}

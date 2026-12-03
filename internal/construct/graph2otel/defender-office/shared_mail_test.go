// SPDX-License-Identifier: AGPL-3.0-only

package defenderoffice_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	office "github.com/rknightion/synthkit/internal/construct/graph2otel/defender-office"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/messagefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func sharedMailRows(t *testing.T, world *common.World, episode messagefacts.Episode, recipient messagefacts.Member, at time.Time) []office.MailObservation {
	t.Helper()
	source := at.Truncate(time.Minute).Add(-9 * time.Minute)
	member, ok := episode.Delivery(recipient)
	if !ok {
		t.Fatal("shared episode lost the Exchange recipient identity")
	}
	unkeyed, err := messagefacts.New(world, "00000000-0000-4000-8000-000000000007", nil, recipient)
	if err != nil {
		t.Fatal(err)
	}
	var rows []office.MailObservation
	for _, name := range []string{"defender.email", "defender.email_attachment", "defender.email_url", "defender.email_post_delivery", "defender.quarantine", "defender.quarantine"} {
		r := mailObservation(name, source, &episode)
		r.Record.ObservedTime = at
		switch name {
		case "defender.email_attachment":
			r.Record.Attrs["recipient_email_address"] = member.Recipient.Address
		case "defender.email":
			r.Record.Attrs["recipient_email_address"] = member.Recipient.Address
			r.Record.Attrs["attachment_count"] = 1.
			r.Record.Attrs["url_count"] = 1.
			r.Record.Attrs["delivery_action"] = "Blocked"
			r.Record.Attrs["delivery_location"] = "Quarantine"
		case "defender.email_post_delivery":
			r.Record.Time = source.Add(time.Minute)
			r.Record.Attrs["action_result"] = "Failed"
			r.Record.Attrs["delivery_location"] = "Quarantine"
		case "defender.quarantine":
			r.Record.Time = at
			r.Record.Attrs = map[string]any{
				"received_time": source.Format(time.RFC3339Nano), "recipient_address": member.Recipient.Address,
				"recipient_count": 1., "direction": "Inbound", "quarantine_type": "Spam", "entity_type": "Email",
			}
			if len(rows) == 4 {
				// The suffix belongs to the source object, not to the directory member.
				r.QuarantineIdentity = string(episode.NetworkID()) + `\00000000-0000-4000-8000-000000000004`
			} else {
				// Another held row with absent source identifiers still occupies quarantine.
				r.Episode = &unkeyed
				r.QuarantineIdentity = string(unkeyed.NetworkID()) // No separator: the mapper omits it.
				r.InternetIDPresent = false
				r.Record.Attrs["received_time"] = source.Add(-time.Minute).Format(time.RFC3339Nano)
			}
		}
		rows = append(rows, r)
	}
	// The Internet key can be present on a quarantine row whose source identity is absent.
	internetOnly := mailObservation("defender.quarantine", at, &episode)
	internetOnlyBlob := mailObservation("defender.email", source, &episode)
	internetOnlyBlob.NetworkIDPresent = false
	internetOnlyBlob.Record.Attrs["recipient_email_address"] = member.Recipient.Address
	return append(rows, internetOnly, internetOnlyBlob)
}

func TestOfficeSharedMailEpisode(t *testing.T) {
	world, episode, recipient := sharedEpisode(t)
	member, ok := episode.Delivery(recipient)
	if !ok {
		t.Fatal("fixture episode has no intended recipient")
	}
	at := time.Date(2026, 12, 3, 9, 7, 3, 0, time.UTC)
	rows := sharedMailRows(t, world, episode, recipient, at)
	out, err := projectOfficeMail(t, world, at, rows)
	if err != nil {
		t.Fatal(err)
	}

	if len(out.logs) != len(rows) || len(out.metrics) != 1 {
		t.Fatalf("prepared mail also emitted unrelated observations: %d logs, %d metrics", len(out.logs), len(out.metrics))
	}
	got := out.logs
	for i, r := range got {
		input := rows[i]
		if _, ok := r.Attrs["message_trace_id"]; ok {
			t.Errorf("%s leaked an Exchange trace key", r.EventName)
		}
		if r.EventName == "defender.email_post_delivery" && r.Severity != otlp.SeverityWarn {
			t.Errorf("a Failed post-delivery action must warn: %v", r.Severity)
		}
		wantSource := input.Record.Time
		if input.Record.EventName == "defender.quarantine" {
			wantSource = time.Time{}
		}
		if r.EventName != input.Record.EventName || !r.Time.Equal(wantSource) || !r.ObservedTime.Equal(input.Record.ObservedTime) {
			t.Errorf("row %d (%s): source time = %s, observation time = %s; want %s and %s", i, r.EventName, r.Time, r.ObservedTime, wantSource, input.Record.ObservedTime)
		}
		if r.EventName == "defender.quarantine" {
			if out.transports[r.EventName] != common.TransportExchangeOnline || r.Attrs["received_time"] != input.Record.Attrs["received_time"] || r.Attrs["recipient_count"] != input.Record.Attrs["recipient_count"] {
				t.Errorf("quarantine lost its transport, received_time or recipient count: %+v", r)
			}
		} else if out.transports[r.EventName] != common.TransportBlob {
			t.Errorf("wrong transport for %s", r.EventName)
		}
		if key, present := r.Attrs["network_message_id"]; i < 5 && (key != string(episode.NetworkID()) || key == string(member.TraceID)) || i >= 5 && present {
			t.Errorf("row %d network_message_id = %v (present %v)", i, key, present)
		}
		if key, present := r.Attrs["internet_message_id"]; input.InternetIDPresent && key != string(episode.InternetID()) || !input.InternetIDPresent && present {
			t.Errorf("row %d internet_message_id = %v (present %v)", i, key, present)
		}
		for _, key := range []string{"internet_message_id", "network_message_id", "released_by", "identity"} {
			if _, ok := input.Record.Attrs[key]; ok {
				t.Errorf("source row %d was changed: %s", i, key)
			}
		}
		if _, ok := r.Attrs["released_by"]; ok {
			t.Errorf("row %d filled an absent optional field", i)
		}
		if _, ok := r.Attrs["identity"]; ok {
			t.Errorf("row %d leaked compound quarantine identity", i)
		}
	}
	for _, key := range []string{"attachment_count", "url_count"} {
		if got[0].Attrs[key] != 1. {
			t.Errorf("parent lost %s", key)
		}
	}
	if got[4].Attrs["recipient_address"] != member.Recipient.Address {
		t.Errorf("quarantine recipients are not the pinned joined string: %#v", got[4].Attrs["recipient_address"])
	}
	for _, m := range out.metrics {
		if m.Name != "defender.quarantine.held_messages.total" {
			continue
		}
		if m.Kind != otlp.MetricGauge || m.Unit != "1" || len(m.Numbers) != 2 {
			t.Fatalf("unexpected quarantine gauge: %+v", m)
		}
		p := m.Numbers[0]
		if p.Value != 2 || !p.Time.Equal(at) || p.Attrs["quarantine_type"] != "Spam" || p.Attrs["direction"] != "Inbound" || p.Attrs["entity_type"] != "Email" || len(p.Attrs) != 3 {
			t.Errorf("quarantine stock lost count, poll time or native labels: %+v", p)
		}
		if omitted := m.Numbers[1]; omitted.Value != 1 || len(omitted.Attrs) != 0 {
			t.Errorf("held row without dimensions did not retain omitted labels: %+v", omitted)
		}
		return
	}
	t.Error("quarantine stock omitted supplied rows")
}

func TestOfficeSharedMailRejectsWrongTenantAndFieldScope(t *testing.T) {
	world, episode, _ := sharedEpisode(t)
	address := world.Users[0].UPN
	at := time.Date(2026, 12, 3, 9, 7, 3, 0, time.UTC)
	foreign := *world
	foreign.TenantID = "00000000-0000-4000-8000-000000000005"
	source := at.Truncate(time.Minute).Add(-time.Minute)
	parent := mailObservation("defender.email", source, &episode)
	child := mailObservation("defender.email_attachment", source, &episode)
	child.InternetIDPresent = true
	teams := mailObservation("defender.teams_message", source, &episode)
	trace := mailObservation("defender.email", source, &episode)
	trace.Record.Attrs["message_trace_id"] = "not-a-mail-field"
	quarantine := mailObservation("defender.quarantine", at, &episode)
	quarantine.QuarantineIdentity = `00000000-0000-4000-8000-000000000006\00000000-0000-4000-8000-000000000004`
	stale := mailObservation("defender.email", source.Add(-time.Hour), &episode)
	payload := mailObservation("defender.email", source, &episode)
	payload.Record.Attrs["subject"] = "unexpected content"
	link := mailObservation("defender.email_url", source, &episode)
	link.Record.Attrs["url"] = "unexpected link"
	body := mailObservation("defender.email", source, &episode)
	body.Record.Body = "unexpected content"
	list := mailObservation("defender.quarantine", at, nil)
	list.InternetIDPresent = false
	list.Record.Attrs["recipient_address"] = []string{address}
	for _, row := range []office.MailObservation{parent, child, trace, stale, payload, body} {
		row.Record.Attrs["recipient_email_address"] = address
	}
	for _, tc := range []struct {
		name  string
		world *common.World
		rows  []office.MailObservation
	}{
		{"foreign tenant with identical user and domain", &foreign, []office.MailObservation{parent}},
		{"Internet ID on attachment", world, []office.MailObservation{parent, child}},
		{"mail association on Teams", world, []office.MailObservation{parent, teams}},
		{"Exchange trace key on mail", world, []office.MailObservation{parent, trace}},
		{"conflicting quarantine Identity", world, []office.MailObservation{parent, quarantine}},
		{"old source observation", world, []office.MailObservation{parent, stale}},
		{"message subject", world, []office.MailObservation{parent, payload}},
		{"URL field", world, []office.MailObservation{parent, link}},
		{"message body", world, []office.MailObservation{parent, body}},
		{"unjoined recipient list", world, []office.MailObservation{parent, list}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := projectOfficeMail(t, tc.world, at, tc.rows)
			if err == nil || len(out.logs) != 0 || len(out.metrics) != 0 {
				t.Fatalf("invalid batch was not rejected before emitting: err=%v logs=%d metrics=%d", err, len(out.logs), len(out.metrics))
			}
		})
	}
}

func TestOfficeSharedMailRecipientScope(t *testing.T) {
	world, episode, recipient := sharedEpisode(t)
	other := common.User{ID: "00000000-0000-4000-8000-000000000008", UPN: "other@office.example.com"}
	world.Users = append(world.Users, other)
	member, ok := episode.Delivery(recipient)
	if !ok {
		t.Fatal("fixture episode has no intended recipient")
	}
	at := time.Date(2026, 12, 3, 9, 7, 3, 0, time.UTC)
	source := at.Truncate(time.Minute).Add(-time.Minute)
	urlRow := mailObservation("defender.email_url", source, &episode)
	for _, name := range []string{"defender.email", "defender.email_attachment"} {
		for _, tc := range []struct {
			name    string
			address string
			wantKey bool
		}{
			{"same tenant non-recipient", other.UPN, false},
			{"missing recipient", "", false},
			{"exact recipient", member.Recipient.Address, true},
		} {
			t.Run(name+"/"+tc.name, func(t *testing.T) {
				row := mailObservation(name, source, &episode)
				if tc.address != "" {
					row.Record.Attrs["recipient_email_address"] = tc.address
				}
				out, err := projectOfficeMail(t, world, at, []office.MailObservation{urlRow, row})
				if !tc.wantKey {
					if err == nil || len(out.logs) != 0 || len(out.metrics) != 0 {
						t.Fatalf("invalid recipient association did not fail closed: err=%v logs=%+v metrics=%+v", err, out.logs, out.metrics)
					}
					return
				}
				if err != nil || len(out.logs) != 2 || len(out.metrics) != 0 {
					t.Fatalf("expected both associated rows, got %d logs, %d metrics, err=%v", len(out.logs), len(out.metrics), err)
				}
				wantKey := string(episode.NetworkID())
				if got := out.logs[0]; !reflect.DeepEqual(got.Attrs, map[string]any{"network_message_id": wantKey}) || got.Body != "URL  in message "+wantKey || got.BodyMap != nil {
					t.Errorf("message-level URL row must carry only the network key: %+v", got)
				}
				if got := out.logs[1].Attrs; got["network_message_id"] != wantKey || got["recipient_email_address"] != tc.address {
					t.Errorf("exact recipient row lost its association: %v", got)
				}
			})
		}
	}
}

func TestOfficeSharedMailHeldRowWithoutNetworkIdentity(t *testing.T) {
	world, episode, _ := sharedEpisode(t)
	at := time.Date(2026, 12, 3, 9, 7, 3, 0, time.UTC)
	source := at.Truncate(time.Minute).Add(-time.Minute)
	for _, tc := range []struct {
		name, identity string
	}{
		{"absent", ""},
		{"opaque without separator", "opaque-held-identity"},
		{"empty prefix", `\opaque-held-identity`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			held := mailObservation("defender.quarantine", at, nil)
			held.QuarantineIdentity = tc.identity
			held.InternetIDPresent = false
			held.Record.Attrs = map[string]any{"received_time": source.Format(time.RFC3339Nano), "entity_type": "Email"}
			other := mailObservation("defender.email_url", source, &episode)
			out, err := projectOfficeMail(t, world, at, []office.MailObservation{held, other})
			if err != nil || len(out.logs) != 2 || len(out.metrics) != 1 {
				t.Fatalf("missing source key lost stock or rows: err=%v logs=%d metrics=%d", err, len(out.logs), len(out.metrics))
			}
			if got := out.logs[0]; got.EventName != "defender.quarantine" || !got.Time.IsZero() || !reflect.DeepEqual(got.Attrs, held.Record.Attrs) {
				t.Errorf("held row did not preserve unkeyed metadata: %+v", got)
			}
			if got := out.logs[1]; got.EventName != "defender.email_url" || got.Attrs["network_message_id"] != string(episode.NetworkID()) {
				t.Errorf("other valid row lost its network key: %+v", got)
			}
			m := out.metrics[0]
			if m.Name != "defender.quarantine.held_messages.total" || m.Kind != otlp.MetricGauge || len(m.Numbers) != 1 ||
				m.Numbers[0].Value != 1 || !m.Numbers[0].Time.Equal(at) || !reflect.DeepEqual(m.Numbers[0].Attrs, map[string]any{"entity_type": "Email"}) {
				t.Errorf("unexpected held stock: %+v", m)
			}
		})
	}
}

// Each pinned mapper always formats its body, with an empty slot for every
// column the passive projection does not admit.
func TestOfficeSharedMailEmptyBatchPublishesIntervals(t *testing.T) {
	world, _, _ := sharedEpisode(t)
	batch := common.NewPrepared(func(context.Context, *common.Tick) ([]office.MailObservation, error) { return nil, nil })
	family, err := (office.Config{Enabled: true}).BuildWithMail(batch)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 3, 9, 7, 3, 0, time.UTC)
	// A due poll, then a minute between polls.
	for _, offset := range []time.Duration{0, time.Minute} {
		out := &capture{t: t}
		tick := &common.Tick{Now: start.Add(offset), World: world, Emitter: out}
		if err := batch.Prepare(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(out.intervals, family.Collectors) || len(out.logs) != 0 || len(out.metrics) != 0 {
			t.Fatalf("at %s: intervals=%v logs=%d metrics=%d", offset, out.intervals, len(out.logs), len(out.metrics))
		}
	}
}

// Pinned emailpostdelivery.go warns unless ActionResult is Success or absent.
func TestOfficeSharedMailPostDeliverySeverity(t *testing.T) {
	world, _, _ := sharedEpisode(t)
	at := time.Date(2026, 12, 3, 9, 7, 3, 0, time.UTC)
	for _, tc := range []struct {
		result   string
		supplied otlp.Severity
		want     otlp.Severity
	}{
		{"Failed", otlp.SeverityInfo, otlp.SeverityWarn},
		{"Success", otlp.SeverityWarn, otlp.SeverityInfo},
		{"", otlp.SeverityError, otlp.SeverityInfo},
	} {
		row := mailObservation("defender.email_post_delivery", at.Truncate(time.Minute).Add(-time.Minute), nil)
		row.InternetIDPresent, row.NetworkIDPresent = false, false
		row.Record.Severity = tc.supplied
		if tc.result != "" {
			row.Record.Attrs["action_result"] = tc.result
		}
		out, err := projectOfficeMail(t, world, at, []office.MailObservation{row})
		if err != nil || len(out.logs) != 1 {
			t.Fatalf("%q: projection failed: err=%v logs=%d", tc.result, err, len(out.logs))
		}
		if got := out.logs[0].Severity; got != tc.want {
			t.Errorf("%q: severity = %v, want %v", tc.result, got, tc.want)
		}
	}
}

func TestOfficeSharedMailPinnedBodies(t *testing.T) {
	world, episode, _ := sharedEpisode(t)
	address := world.Users[0].UPN
	network := string(episode.NetworkID())
	at := time.Date(2026, 12, 3, 9, 7, 3, 0, time.UTC)
	source := at.Truncate(time.Minute).Add(-time.Minute)
	for _, tc := range []struct {
		name, event string
		attrs       map[string]any
		want        string
	}{
		{"email", "defender.email", map[string]any{"delivery_action": "Blocked", "sender_from_address": "sender@office.example.com", "recipient_email_address": address}, `Blocked from sender@office.example.com: ""`},
		{"attachment", "defender.email_attachment", map[string]any{"recipient_email_address": address}, "attachment  () in message " + network},
		{"post delivery", "defender.email_post_delivery", map[string]any{"action_result": "Failed"}, " () for : Failed"},
		{"URL", "defender.email_url", map[string]any{}, "URL  in message " + network},
		{"quarantine", "defender.quarantine", map[string]any{"quarantine_type": "Spam"}, `Spam held from : ""`},
		{"quarantine without type", "defender.quarantine", map[string]any{}, `message held from : ""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := mailObservation(tc.event, source, &episode)
			if tc.event == "defender.quarantine" {
				row.Record.Time = at
			}
			row.Record.Attrs = tc.attrs
			out, err := projectOfficeMail(t, world, at, []office.MailObservation{row})
			if err != nil || len(out.logs) != 1 {
				t.Fatalf("projection failed: err=%v logs=%d", err, len(out.logs))
			}
			if got := out.logs[0].Body; got != tc.want {
				t.Errorf("body = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestOfficeSharedMailProjectsOnlyLatestDueWindow(t *testing.T) {
	world, episode, _ := sharedEpisode(t)
	start := time.Date(2026, 12, 3, 9, 7, 3, 0, time.UTC)
	var rows []office.MailObservation
	batch := common.NewPrepared(func(context.Context, *common.Tick) ([]office.MailObservation, error) { return rows, nil })
	if disabled, err := (office.Config{}).BuildWithMail(batch); err != nil || !reflect.DeepEqual(disabled, common.Family{}) {
		t.Fatalf("disabled prepared projection is not silent: %+v, %v", disabled, err)
	}
	config := office.Config{Enabled: true}
	if _, err := config.BuildWithMail(nil); err == nil {
		t.Fatal("enabled prepared projection admitted an absent source")
	}
	family, err := config.BuildWithMail(batch)
	if err != nil {
		t.Fatal(err)
	}
	out := &capture{t: t}
	tick := &common.Tick{Now: start, World: world, Emitter: out}
	if err := family.Emit(t.Context(), tick); err == nil {
		t.Fatal("unprepared tick did not fail closed")
	}
	for _, tc := range []struct {
		offset time.Duration
		source time.Duration
		want   int
	}{
		{offset: 0, source: -time.Minute, want: 1},
		{offset: 8 * time.Minute, source: 7 * time.Minute},            // The wall-clock quarter hour is not a due poll.
		{offset: 15 * time.Minute, source: 0, want: 0},                // A later due tick with an empty batch has no fallback.
		{offset: 48 * time.Minute, source: 44 * time.Minute, want: 1}, // Only the latest window after missed ticks.
	} {
		tick := &common.Tick{Now: start.Add(tc.offset), World: world, Emitter: out}
		out.logs = nil
		rows = nil
		if tc.source != 0 {
			rows = []office.MailObservation{mailObservation("defender.email", start.Add(tc.source), &episode)}
			rows[0].Record.Attrs["recipient_email_address"] = world.Users[0].UPN
		}
		if err := batch.Prepare(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatalf("at %s: %v", tc.offset, err)
		}
		if len(out.logs) != tc.want || len(out.metrics) != 0 || (tc.want != 0 && !out.logs[0].Time.Equal(rows[0].Record.Time)) {
			t.Fatalf("at %s: %d logs, want %d from the current due window, and no metrics", tc.offset, len(out.logs), tc.want)
		}
		if err := family.Emit(t.Context(), tick); err != nil || len(out.logs) != tc.want {
			t.Fatalf("at %s: projecting the same tick again changed output: %v", tc.offset, err)
		}
	}
}

func sharedEpisode(t *testing.T) (*common.World, messagefacts.Episode, messagefacts.Member) {
	t.Helper()
	world := &common.World{TenantID: "00000000-0000-4000-8000-000000000001", Domain: "office.example.com", Seed: 31}
	user := common.User{ID: "00000000-0000-4000-8000-000000000002", UPN: "user@office.example.com"}
	world.Users = []common.User{user}
	member := messagefacts.Member{TenantID: world.TenantID, UserID: user.ID}
	episode, err := messagefacts.New(world, "00000000-0000-4000-8000-000000000003", nil, member)
	if err != nil {
		t.Fatal(err)
	}
	return world, episode, member
}

func mailObservation(name string, at time.Time, episode *messagefacts.Episode) office.MailObservation {
	return office.MailObservation{
		Record:  otlp.LogRecord{EventName: name, Time: at, Severity: otlp.SeverityInfo, Attrs: map[string]any{}},
		Episode: episode, InternetIDPresent: name == "defender.email" || name == "defender.email_post_delivery" || name == "defender.quarantine",
		NetworkIDPresent: name != "defender.quarantine",
	}
}

func projectOfficeMail(t *testing.T, world *common.World, at time.Time, rows []office.MailObservation) (*capture, error) {
	t.Helper()
	batch := common.NewPrepared(func(context.Context, *common.Tick) ([]office.MailObservation, error) { return rows, nil })
	family, err := (office.Config{Enabled: true}).BuildWithMail(batch)
	if err != nil {
		t.Fatal(err)
	}
	out := &capture{t: t}
	tick := &common.Tick{Now: at, World: world, Emitter: out}
	ctx := context.Background()
	if err := batch.Prepare(ctx, tick); err != nil {
		t.Fatal(err)
	}
	return out, family.Emit(ctx, tick)
}

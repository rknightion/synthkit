// SPDX-License-Identifier: AGPL-3.0-only

package teamsphone

import (
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/voicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestPhonePollReportsCompletedSnapshots(t *testing.T) {
	world, voice := phoneInventoryFixture(t)
	start := time.Unix(3600, 0)
	t.Run("enabled", func(t *testing.T) {
		checkPhonePolls(t, world, voice, 3, 3, 1)
	})
	t.Run("numbers and users only", func(t *testing.T) {
		voice, err := voicefacts.New(world, voicefacts.Spec{
			Queues: []voicefacts.QueueSpec{{Key: "unnumbered", Name: "Example Queue", SiteID: world.Sites[0].ID}},
		})
		if err != nil {
			t.Fatal(err)
		}
		checkPhonePolls(t, world, voice, 3, 2, 0)
	})
	t.Run("SIP only", func(t *testing.T) {
		zero := 0
		world, err := common.NewWorld("sip-fixture", common.TenantConfig{UserCount: &zero,
			Sites: []common.SiteConfig{{Name: "office", Country: "GB", TimeZone: "Europe/London"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		voice, err := voicefacts.New(world, voicefacts.Spec{
			SIPDevices: []voicefacts.SIPDeviceSpec{{Key: "desk", SiteID: world.Sites[0].ID}},
		})
		if err != nil {
			t.Fatal(err)
		}
		checkPhonePolls(t, world, voice, 0, 0, 1)
	})
	t.Run("disabled with same inventory", func(t *testing.T) {
		family, err := (Config{Enabled: false}).BuildWithInventory(world, voice)
		if err != nil || family.Emit != nil || len(family.Collectors) != 0 || len(family.Signals) != 0 {
			t.Fatalf("disabled phone family is not inert: %+v, err=%v", family, err)
		}
		// This is an enabled poll time on the same populated world. The disabled
		// family contributes no producer to schedule on that tick.
		got, batch := &phoneTestEmitter{}, &common.PollBatch{}
		emitPhoneTick(t, family, &common.Tick{World: world, Now: start, Emitter: got, Polls: batch})
		if len(got.logs)+len(got.metrics)+len(got.intervals)+len(batch.Completed()) != 0 {
			t.Fatal("disabled phone family contributed telemetry or a completed poll")
		}
	})
}

func TestPhonePollDurationFollowsSourceWork(t *testing.T) {
	world, _ := phoneInventoryFixture(t)
	now, site := time.Unix(3600, 0), world.Sites[0].ID
	for _, tc := range []struct {
		name    string
		devices []voicefacts.SIPDeviceSpec
	}{
		{name: "empty SIP still lists devices"},
		{name: "populated SIP also reads health", devices: []voicefacts.SIPDeviceSpec{{Key: "desk", SiteID: site}, {Key: "lobby", SiteID: site}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			voice, err := voicefacts.New(world, voicefacts.Spec{
				Queues:     []voicefacts.QueueSpec{{Key: "unnumbered", Name: "Example Queue", SiteID: site}},
				SIPDevices: tc.devices,
			})
			if err != nil {
				t.Fatal(err)
			}
			run := func() []common.CompletedPoll {
				family, err := (Config{Enabled: true}).BuildWithInventory(world, voice)
				if err != nil {
					t.Fatal(err)
				}
				tick := &common.Tick{World: world, Now: now, Polls: &common.PollBatch{}, Emitter: &phoneTestEmitter{}}
				emitPhoneTick(t, family, tick)
				return tick.Polls.Completed()
			}
			first := run()
			for range 3 {
				if again := run(); !slices.Equal(first, again) {
					t.Fatalf("same source inputs produced different completions:\nfirst: %+v\nagain: %+v", first, again)
				}
			}
			durations := map[string]time.Duration{}
			for _, poll := range first {
				durations[poll.Collector] = poll.Duration
			}
			list := durations["teams.phone_numbers"]
			if list <= 0 || durations["teams.user_configuration"] != list || durations["teams.sip_devices"] != time.Duration(1+len(tc.devices))*list {
				t.Fatalf("want one list per collector plus one health read per SIP device, got %v", durations)
			}
		})
	}
}

func TestPhoneResumeObservesCurrentInventoryWithoutMovingHourlyPhase(t *testing.T) {
	world, voice := phoneInventoryFixture(t)
	t.Run("populated", func(t *testing.T) {
		// The normal hour while muted still runs; resume ten seconds later
		// is an extra read, not the start of a new hourly phase.
		checkPhoneSteps(t, world, voice, 3, 3, 1, []phoneStep{
			{read: true},
			{after: 10 * time.Second, mode: common.AreaMuted},
			{after: 20 * time.Second, mode: common.AreaResumed, read: true},
			{after: time.Hour - 10*time.Second, mode: common.AreaMuted},
			{after: time.Hour, mode: common.AreaMuted, read: true},
			{after: time.Hour + 10*time.Second, mode: common.AreaResumed, read: true},
			{after: time.Hour + 10*time.Second, mode: common.AreaResumed, nonForward: true},
			{after: time.Hour, mode: common.AreaResumed, nonForward: true},
			{after: time.Hour + 20*time.Second},
			{after: 2 * time.Hour, read: true},
			{after: 3*time.Hour - 10*time.Second, mode: common.AreaMuted},
			{after: 3 * time.Hour, mode: common.AreaResumed, read: true},
		})
		// A separately built family on the very same immutable inputs has
		// its own clock even after the first family has advanced several hours.
		checkPhoneSteps(t, world, voice, 3, 3, 1, []phoneStep{
			{after: 10 * time.Second, read: true},
			{after: time.Hour},
			{after: time.Hour + 10*time.Second, read: true},
		})
	})
	t.Run("empty numbers and users", func(t *testing.T) {
		zero := 0
		world, err := common.NewWorld("empty-phone-fixture", common.TenantConfig{UserCount: &zero,
			Sites: []common.SiteConfig{{Name: "office", Country: "GB", TimeZone: "Europe/London"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		voice, err := voicefacts.New(world, voicefacts.Spec{
			SIPDevices: []voicefacts.SIPDeviceSpec{{Key: "desk", SiteID: world.Sites[0].ID}},
		})
		if err != nil {
			t.Fatal(err)
		}
		checkPhoneSteps(t, world, voice, 0, 0, 1, []phoneStep{
			{mode: common.AreaMuted, read: true},
			{after: time.Minute, mode: common.AreaResumed, read: true},
			{after: time.Hour, read: true},
		})
	})
}

type phoneStep struct {
	after      time.Duration
	mode       common.AreaMode
	read       bool
	nonForward bool
}

func checkPhonePolls(t *testing.T, world *common.World, voice *voicefacts.Inventory, numberCount, userCount, deviceCount int) {
	t.Helper()
	checkPhoneSteps(t, world, voice, numberCount, userCount, deviceCount, []phoneStep{
		{read: true}, {after: 59 * time.Minute}, {after: 3 * time.Hour, read: true},
		{after: 3*time.Hour + time.Minute}, {after: 4 * time.Hour, read: true},
	})
}

func checkPhoneSteps(t *testing.T, world *common.World, voice *voicefacts.Inventory, numberCount, userCount, deviceCount int, steps []phoneStep) {
	t.Helper()
	family, err := (Config{Enabled: true}).BuildWithInventory(world, voice)
	if err != nil {
		t.Fatal(err)
	}
	const numbers, users, sip = "teams.phone_numbers", "teams.user_configuration", "teams.sip_devices"
	counts := map[string]int{numbers: numberCount, users: userCount, sip: deviceCount}
	seenIDs := map[string]bool{}
	idShape := regexp.MustCompile(`^[0-9a-f]{32}$`)
	start := time.Unix(3600, 0)
	if !family.NativeLogSchedule.IsZero() {
		t.Fatalf("Phone inventory must not claim a native readiness schedule: %+v", family.NativeLogSchedule)
	}
	var baselineLogs []otlp.LogRecord
	var baselineGauges []otlp.Metric
	for _, step := range steps {
		// Capture source offers even when muted. The shared exporter discards
		// them at the real emitter boundary; the walk must still complete.
		got, batch := &phoneTestEmitter{}, &common.PollBatch{}
		now := start.Add(step.after)
		emitPhoneTick(t, family, &common.Tick{World: world, Now: now, Polls: batch, Emitter: got, AreaMode: step.mode})
		if len(got.witnesses) != 0 {
			t.Fatalf("at %s: Phone inventory offered scheduled witnesses: %v", step.after, got.witnesses)
		}
		if len(got.intervals) != len(counts) {
			t.Fatalf("at %s: expected interval for each collector, got %v", step.after, got.intervals)
		}
		for name := range counts {
			if got.intervals[name] != (common.Collector{Name: name, Transport: common.TransportGraph, Interval: time.Hour}) {
				t.Fatalf("at %s: wrong interval for %s: %v", step.after, name, got.intervals)
			}
		}
		completed := batch.Completed()
		if step.nonForward {
			if len(completed)+len(got.logs)+len(got.metrics) != 0 {
				t.Fatalf("at %s: non-forward tick emitted inventory or gauges", step.after)
			}
			continue
		}
		want := 2 // Unassigned scalar and fixed policy buckets include admitted zeros.
		if numberCount != 0 {
			want++
		}
		if userCount != 0 {
			want++
		}
		if len(got.metrics) != want {
			t.Fatalf("at %s: wanted %d populated standing gauges, got %d", step.after, want, len(got.metrics))
		}
		gauges := slices.Clone(got.metrics)
		for i := range gauges {
			gauges[i].Numbers = slices.Clone(gauges[i].Numbers)
			for j, p := range gauges[i].Numbers {
				if !p.Time.Equal(now) || !p.Start.IsZero() {
					t.Fatalf("at %s: invalid standing point clock: %+v", step.after, p)
				}
				gauges[i].Numbers[j].Time = time.Time{}
			}
		}
		if baselineGauges == nil {
			baselineGauges = gauges
		} else if !reflect.DeepEqual(gauges, baselineGauges) {
			t.Fatalf("at %s: standing inventory changed: got %+v, want %+v", step.after, gauges, baselineGauges)
		}
		if !step.read {
			if len(completed)+len(got.logs) != 0 {
				t.Fatalf("at %s: emitted an early or backfilled poll", step.after)
			}
			continue
		}
		if len(completed) != len(counts) {
			t.Fatalf("at %s: want one completed poll per collector, got %+v", step.after, completed)
		}
		seen := map[string]bool{}
		for _, poll := range completed {
			count, ok := counts[poll.Collector]
			result := common.PollEmpty
			if count > 0 {
				result = common.PollSuccess
			}
			if !ok || seen[poll.Collector] || poll.Result != result || !poll.Finished.Equal(now) || poll.Duration < 0 || poll.Watermark != nil || poll.Cause != "" || poll.Err != nil || poll.Panicked {
				t.Fatalf("at %s: unexpected completion: %+v", step.after, poll)
			}
			seen[poll.Collector] = true
		}
		ids := map[string]string{}
		sipCount := 0
		for _, row := range got.logs {
			if !row.Time.IsZero() || row.Severity != otlp.SeverityInfo {
				t.Fatalf("at %s: invalid source clock or severity: %+v", step.after, row)
			}
			switch row.EventName {
			case "m365.teams.phone_inventory_snapshot":
				name, _ := row.Attrs["collector"].(string)
				id, _ := row.Attrs["snapshot_id"].(string)
				if (name != numbers && name != users) || ids[name] != "" || !idShape.MatchString(id) || seenIDs[id] || row.Attrs["entity_count"] != strconv.Itoa(counts[name]) {
					t.Fatalf("at %s: invalid inventory marker: %+v", step.after, row)
				}
				ids[name], seenIDs[id] = id, true
			case "m365.teams.sip_device":
				sipCount++
				if row.Attrs["software_update_readout"] != "not_reported" || row.Attrs["snapshot_id"] != nil || row.Attrs["health_status"] != nil || row.Attrs["connection_status"] != nil {
					t.Fatalf("at %s: invented SIP source state or poll ID: %+v", step.after, row)
				}
			case "m365.teams.phone_number", "m365.teams.user_configuration":
			default:
				t.Fatalf("at %s: unexpected inventory event: %+v", step.after, row)
			}
		}
		if len(ids) != 2 || sipCount != deviceCount {
			t.Fatalf("at %s: want two inventory markers and %d devices, got %v and %d", step.after, deviceCount, ids, sipCount)
		}
		rows := map[string]int{}
		for _, row := range got.logs {
			var owner string
			switch row.EventName {
			case "m365.teams.phone_number":
				owner = numbers
			case "m365.teams.user_configuration":
				owner = users
			default:
				continue
			}
			rows[owner]++
			if row.Attrs["snapshot_id"] != ids[owner] {
				t.Fatalf("at %s: row did not join its collector's current run: %+v", step.after, row)
			}
		}
		if rows[numbers] != numberCount || rows[users] != userCount {
			t.Fatalf("at %s: wrong number and user snapshot row counts: %v", step.after, rows)
		}
		image := slices.Clone(got.logs)
		for i := range image {
			image[i].Attrs = maps.Clone(image[i].Attrs)
			delete(image[i].Attrs, "snapshot_id")
		}
		if baselineLogs == nil {
			baselineLogs = image
		} else if !reflect.DeepEqual(image, baselineLogs) {
			t.Fatalf("at %s: current source facts changed: got %+v, want %+v", step.after, image, baselineLogs)
		}
	}
}

func emitPhoneTick(t *testing.T, family common.Family, tick *common.Tick) {
	t.Helper()
	if family.Emit != nil {
		if err := family.Emit(t.Context(), tick); err != nil {
			t.Fatal(err)
		}
	}
}

type phoneTestEmitter struct {
	common.Emitter
	witnesses []string
	intervals map[string]common.Collector
	logs      []otlp.LogRecord
	metrics   []otlp.Metric
}

func (e *phoneTestEmitter) CollectorInterval(c common.Collector) {
	if e.intervals == nil {
		e.intervals = make(map[string]common.Collector)
	}
	e.intervals[c.Name] = c
}

func (e *phoneTestEmitter) ScheduledLog(key string, _ common.Transport, _ otlp.LogRecord) {
	e.witnesses = append(e.witnesses, key)
}

func (e *phoneTestEmitter) Log(_ common.Transport, row otlp.LogRecord) { e.logs = append(e.logs, row) }
func (e *phoneTestEmitter) Metric(metric otlp.Metric)                  { e.metrics = append(e.metrics, metric) }

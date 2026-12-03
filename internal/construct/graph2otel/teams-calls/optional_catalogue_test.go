// SPDX-License-Identifier: AGPL-3.0-only

package teamscalls

import (
	"net/netip"
	"strings"
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestOptionalCatalogueEvidenceFromPreparedCalls(t *testing.T) {
	for _, tc := range []struct {
		name, subnet string
		shared       bool
	}{
		{"documentation-prefix", "192.0.2.0/24", true},
		{"private-only", "10.32.0.0/24", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seats := 12
			world, err := common.NewWorld("optional-call-fields", common.TenantConfig{UserCount: &seats, Sites: []common.SiteConfig{{
				Name: "Campus", Country: "GB", TimeZone: "UTC", Subnets: []string{tc.subnet},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			// Bounded test demand to exercise repeated peer calls; not a shipped rate.
			prepare, err := NewPreparationForWorld(world, nil, &WorkloadProfile{EmployeeStartsPerSeatBusyHour: 6})
			if err != nil {
				t.Fatal(err)
			}
			family, project := NewProjection()
			prefix := netip.MustParsePrefix(tc.subnet)
			start := time.Date(2026, 2, 2, 10, 0, 0, 0, time.UTC)
			type versionKey struct {
				id     string
				number int64
			}
			var positives, negatives, roster, audio int
			for now := start; !now.After(start.Add(2 * time.Hour)); now = now.Add(time.Minute) {
				out := &captureLogs{t: t}
				tick := &common.Tick{World: world, Now: now, Emitter: out, Collectors: family.Collectors, Polls: &common.PollBatch{}}
				batch, err := prepare(t.Context(), tick)
				if err != nil {
					t.Fatal(err)
				}
				if err := project(t.Context(), tick, batch); err != nil {
					t.Fatal(err)
				}
				calls := make(map[versionKey]otlp.LogRecord)
				endpoints := make(map[versionKey]map[netip.Addr]map[string]bool)
				for _, log := range out.records {
					a := log.Attrs
					id, _ := a["call_id"].(string)
					version, _ := a["version"].(int64)
					if id == "" || version <= 0 {
						t.Fatalf("%s missing call or version identity", log.EventName)
					}
					key := versionKey{id, version}
					// The generated roster fits the text limit and the media model
					// does not observe a degradation score. Neither gets a default.
					for field := range a {
						for _, optional := range []string{"shared_reflexive_ip", "text_fields_truncated", "average_audio_degradation"} {
							if strings.HasSuffix(field, optional) && !(field == optional && optional == "shared_reflexive_ip" && log.EventName == "teams.call") {
								t.Fatalf("%s emitted unsupported field %q", log.EventName, field)
							}
						}
					}
					switch log.EventName {
					case "teams.call":
						calls[key] = log
					case "teams.call_participant":
						if name, _ := a["display_name"].(string); name != "" && a["participant_id"] != nil {
							roster++ // ordinary roster text was actually emitted
						}
					case "teams.call_stream":
						if _, ok := a["average_ratio_of_concealed_samples"].(float64); ok && a["media"] == "audio" {
							audio++ // an actual measure, not an audio degradation score
						}
						for _, side := range []string{"caller_", "callee_"} {
							raw, present := a[side+"reflexive_ip_address"]
							if !present {
								continue
							}
							text, _ := raw.(string)
							ip, err := netip.ParseAddr(text)
							if !tc.shared || err != nil || !prefix.Contains(ip) {
								t.Fatalf("%s reflexive observation %v has no declared documentation prefix", side, raw)
							}
							id, _ := a[side+"id"].(string)
							if id == "" {
								continue
							}
							if endpoints[key] == nil {
								endpoints[key] = make(map[netip.Addr]map[string]bool)
							}
							if endpoints[key][ip] == nil {
								endpoints[key][ip] = make(map[string]bool)
							}
							endpoints[key][ip][id] = true
						}
					}
				}
				for key, call := range calls {
					shared := false
					for _, ids := range endpoints[key] {
						shared = shared || len(ids) >= 2
					}
					flag, present := call.Attrs["shared_reflexive_ip"]
					if shared && flag != true || !shared && present {
						t.Fatalf("shared_reflexive_ip = %v (%T), present=%t; distinct endpoints with same reported address=%t", flag, flag, present, shared)
					}
					if shared {
						positives++
					} else {
						negatives++
					}
				}
			}
			t.Logf("call versions with/without shared reflexive evidence: %d/%d; roster rows with names: %d; audio streams with concealment: %d", positives, negatives, roster, audio)
			if (positives > 0) != tc.shared || negatives == 0 || roster == 0 || audio == 0 {
				t.Fatal("fixture did not exercise the requested evidence and absence controls")
			}
		})
	}
}

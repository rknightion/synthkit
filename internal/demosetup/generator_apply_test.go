// SPDX-License-Identifier: AGPL-3.0-only

package demosetup

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	generatorFlags      = `{"flags":[{"key":"tempo.crd.primary","value":true},{"key":"tempo.crd.doubleWrite","value":false}]}`
	generatorPermission = `{"grafana-asserts-app.activation:write":[""]}`
	generatorBefore     = `{"processors":["host-info","span-metrics"],"disable_collection":true,"generate_native_histograms":"both","processor":{"span_metrics":{"dimensions":["team"],"enable_target_info":false}},"future_field":9007199254740993}`
	generatorAfter      = `{"processors":["host-info","span-metrics","service-graphs-request"],"disable_collection":false,"generate_native_histograms":"both","processor":{"span_metrics":{"dimensions":["team"],"enable_target_info":false}},"future_field":9007199254740993}`
)

func TestGeneratorConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name                string
		flags               string
		evaluations, writes int32
	}{
		{"confirmed", generatorFlags, 1, 1},
		{"no permission", "", 0, 0},
		{"stale preview", "", 0, 0},
		{"same version different settings", "", 0, 0},
		{"missing flags", `{"flags":[]}`, 1, 0},
		{"legacy", strings.Replace(generatorFlags, "true", "false", 1), 1, 0},
		{"dual writes", strings.Replace(generatorFlags, "false", "true", 1), 1, 0},
		{"legacy override", strings.Replace(generatorFlags, "]", `,{"key":"tempoCRDDoubleWrite","value":true}]`, 1), 1, 0},
		{"ambiguous", strings.Replace(generatorFlags, "]", `,{"key":"tempo.crd.primary","value":true}]`, 1), 1, 0},
		{"bad flag", strings.Replace(generatorFlags, `"value":false`, `"value":false,"errorCode":"INVALID"`, 1), 1, 0},
		{"concurrent update", generatorFlags, 1, 1},
		{"not stored", generatorFlags, 1, 1},
		{"lost setting", generatorFlags, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads, writes, evaluations atomic.Int32
			a := testGenerator(t, "demo", func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.RequestURI() {
				case "GET " + generatorTestPath:
					n := reads.Add(1)
					doc := fmt.Sprintf(generatorTestDoc, generatorBefore)
					if n >= 2 && tc.name == "stale preview" {
						doc = strings.Replace(doc, `"7"`, `"8"`, 1)
					}
					if n >= 2 && tc.name == "same version different settings" {
						doc = strings.Replace(doc, `"both"`, `"classic"`, 1)
					}
					if writes.Load() > 0 && tc.name != "not stored" {
						doc = strings.Replace(fmt.Sprintf(generatorTestDoc, generatorAfter), `"7"`, `"8"`, 1)
						if tc.name == "lost setting" {
							doc = strings.Replace(doc, `"both"`, `"classic"`, 1)
						}
					}
					fmt.Fprint(w, doc)
				case "GET /api/access-control/user/permissions?reloadcache=true":
					if tc.name == "no permission" {
						fmt.Fprint(w, "{}")
						return
					}
					fmt.Fprint(w, generatorPermission)
				case "POST /ofrep/v1/evaluate/flags":
					evaluations.Add(1)
					body, err := io.ReadAll(r.Body)
					if err != nil || string(body) != `{"context":{"namespace":"demo"}}` {
						t.Error("wrong flag scope")
					}
					fmt.Fprint(w, tc.flags)
				case "PUT " + generatorTestPath:
					if evaluations.Load() != 1 || writes.Add(1) != 1 {
						t.Error("unexpected or repeated write")
					}
					var got, want generatorResource
					if json.NewDecoder(r.Body).Decode(&got) != nil || json.Unmarshal([]byte(fmt.Sprintf(generatorTestDoc, generatorAfter)), &want) != nil || !reflect.DeepEqual(got, want) {
						t.Error("confirmed change lost resource version, existing processors or unrelated settings")
					}
					if tc.name == "concurrent update" {
						http.Error(w, "private", http.StatusConflict)
						return
					}
					fmt.Fprint(w, "{}")
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL)
					http.Error(w, "private", http.StatusBadRequest)
				}
			})
			preview, err := a.CheckGenerator(t.Context())
			if err != nil || preview.State != "missing" || !preview.EnableCollection || len(preview.Revision) != 64 || len(preview.Add) != 1 || preview.Add[0] != "service-graphs-request" || writes.Load() != 0 || evaluations.Load() != 0 {
				t.Fatalf("unexpected preview %+v, err %v", preview, err)
			}
			got, err := a.ApplyGenerator(t.Context(), preview.Revision)
			if tc.name == "confirmed" {
				if err != nil || got.State != "ready" || got.Revision != "" || reads.Load() != 3 {
					t.Fatalf("did not confirm stored result %+v: %v", got, err)
				}
			} else if err == nil || strings.Contains(err.Error(), "private") || got.State == "ready" {
				t.Fatalf("unsafe confirmation %+v: %v", got, err)
			}
			if writes.Load() != tc.writes || evaluations.Load() != tc.evaluations {
				t.Fatalf("writes %d, flag evaluations %d", writes.Load(), evaluations.Load())
			}
		})
	}
}

func TestGeneratorRejectsOtherStackPreview(t *testing.T) {
	resource := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != generatorTestPath {
			t.Error("cross-stack evaluation or write")
		}
		fmt.Fprintf(w, generatorTestDoc, generatorBefore)
	}
	first, second := testGenerator(t, "demo", resource), testGenerator(t, "demo", resource)
	preview, err := first.CheckGenerator(t.Context())
	if err != nil || preview.Revision == "" {
		t.Fatal("missing preview")
	}
	if _, err := second.ApplyGenerator(t.Context(), preview.Revision); err == nil {
		t.Fatal("accepted another origin's preview")
	}
}

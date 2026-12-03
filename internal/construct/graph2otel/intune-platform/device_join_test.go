// SPDX-License-Identifier: AGPL-3.0-only

package intuneplatform

import (
	"testing"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
)

func TestPlatformManagedEndpointReferences(t *testing.T) {
	w := platformWorld()
	w.TenantID = "10000000-0000-8000-8000-000000000001"
	roster, err := devicefacts.NewRoster(w, 1)
	if err != nil {
		t.Fatal(err)
	}
	device := roster[0]
	f, err := (Config{Enabled: true}).BuildWithRoster(w, roster)
	if err != nil {
		t.Fatal(err)
	}
	// The family must not mutate the input or retain a mutable alias to it.
	if roster[0] != device {
		t.Fatal("building the family mutated the roster")
	}
	roster[0] = devicefacts.Device{}
	obs := platformTick(t, f, w, time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC))
	wantID, wantName := string(device.IntuneID), device.Name
	wantUPN := w.Users[0].UPN
	var report, leaf, managed, outsideReport, outsideLeaf, outsideEPM, unmanaged, denied bool
	var graphCertID, leafCertID any
	unmanagedIDs := map[any]bool{}
	assertManaged := func(event string, attrs map[string]any) {
		t.Helper()
		if attrs["device_id"] != wantID || attrs["device_name"] != wantName {
			t.Errorf("%s: selected endpoint did not emit the Intune namespace ID and name", event)
		}
	}
	assertUnmanaged := func(event string, attrs map[string]any) {
		t.Helper()
		if id, ok := attrs["device_id"].(string); !ok || id == "" || id == wantID || attrs["device_name"] == wantName {
			t.Errorf("%s: unmanaged activity did not keep an independent endpoint reference", event)
		}
		unmanagedIDs[attrs["device_id"]] = true
	}
	var localIDs []any
	for _, r := range obs.logs["intune.device_certificate"] {
		a := r.Attrs
		switch a["source"] {
		case "managed_device", "user_pfx":
			if _, present := a["device_id"]; present || a["id"] == nil || a["id"] == wantID {
				t.Error("Graph certificate must keep its own record ID and no managed-device ID")
			}
			if a["device_display_name"] == wantName {
				graphCertID = a["id"]
			}
		default:
			if a["upn"] == wantUPN {
				report = true
				assertManaged(r.EventName, a)
			} else {
				outsideReport = true
				localIDs = append(localIDs, a["device_id"])
			}
		}
	}
	for _, r := range obs.logs["intune.cloud_pki_leaf_certificate"] {
		a := r.Attrs
		if a["user_principal_name"] == wantUPN {
			leaf = true
			assertManaged(r.EventName, a)
			leafCertID = a["leaf_certificate_id"]
		} else {
			outsideLeaf = true
			if _, present := a["device_id"]; present {
				t.Error("PKI leaf without a roster match should omit the optional device ID")
			}
		}
	}
	if graphCertID == nil || leafCertID == nil || leafCertID == wantID || graphCertID == leafCertID {
		t.Error("Graph certificate state and PKI leaf need separate record IDs")
	}
	for _, r := range obs.logs["intune.epm_elevation_events"] {
		a := r.Attrs
		if a["elevation_id"] == nil || a["elevation_id"] == a["device_id"] || a["elevation_id"] == leafCertID {
			t.Error("elevation ID is not an independent event ID")
		}
		switch {
		case a["elevation_type"] == "UnmanagedElevation":
			unmanaged = unmanaged || a["upn"] == wantUPN
			assertUnmanaged(r.EventName, a)
		case a["upn"] == wantUPN:
			managed = true
			assertManaged(r.EventName, a)
		default:
			outsideEPM = true
			localIDs = append(localIDs, a["device_id"])
		}
	}
	for _, r := range obs.logs["intune.epm_denied"] {
		denied = denied || r.Attrs["user_name"] == wantUPN
		assertUnmanaged(r.EventName, r.Attrs)
	}
	for _, id := range localIDs {
		if id == nil || id == "" || id == wantID || unmanagedIDs[id] {
			t.Error("unselected managed endpoint lost its distinct family-local reference")
			break
		}
	}
	if !report || !leaf || !managed || !outsideReport || !outsideLeaf || !outsideEPM || !unmanaged || !denied {
		t.Errorf("missing fixture witnesses: report=%t leaf=%t managed=%t outside report/leaf/epm=%t/%t/%t same-user unmanaged/denied=%t/%t", report, leaf, managed, outsideReport, outsideLeaf, outsideEPM, unmanaged, denied)
	}
}

func TestPlatformRejectsForeignRoster(t *testing.T) {
	w := platformWorld()
	w.TenantID = "10000000-0000-8000-8000-000000000001"
	foreign := *w
	foreign.TenantID = "10000000-0000-8000-8000-000000000002"
	rows, err := devicefacts.NewRoster(&foreign, 1)
	if err != nil {
		t.Fatal(err)
	}
	cfg := Config{Enabled: true}
	if _, err := cfg.BuildWithRoster(w, rows); err == nil {
		t.Fatal("accepted another tenant's roster when user and site references matched")
	}
	local, err := devicefacts.NewRoster(w, 1)
	if err != nil {
		t.Fatal(err)
	}
	f, err := cfg.BuildWithRoster(w, local)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Emit(t.Context(), &common.Tick{World: &foreign, Now: time.Date(2026, 1, 5, 12, 0, 0, 0, time.UTC), Emitter: &observation{}}); err == nil {
		t.Fatal("bound family accepted another tenant's tick")
	}
}

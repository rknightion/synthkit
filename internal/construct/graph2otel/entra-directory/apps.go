// SPDX-License-Identifier: AGPL-3.0-only

package entradirectory

import (
	"encoding/base64"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/ledger"
)

type appActivity struct {
	appID, principalRowID, appObjectID string
	credentialRowID, keyID, keyType    string
	last                               time.Time
	requestID                          string
	created, expires                   time.Time
	active                             bool
}

func (d *directory) setAppActivity(inventory *directoryfacts.ApplicationInventory) {
	// Business and automation activity grows more slowly than headcount.
	// With shared inventory, sample only ordinary pairs. The resource and
	// agent blueprint belong to the census, not this activity model.
	size := len(d.world.Sites) + d.members/40
	if inventory != nil {
		size = min(size, len(inventory.Applications))
	}
	d.apps = make([]appActivity, size)
	for i := range d.apps {
		a := &d.apps[i]
		if inventory != nil {
			app := inventory.Applications[i].App
			a.appID, a.appObjectID = string(app.AppID), string(app.ObjectID)
		} else {
			a.appID, a.appObjectID = d.id("app-id", i), d.id("app-object", i)
		}
		a.principalRowID = d.activityRowID("principal", a.appID)
		a.active = i%13 < 10
		switch {
		case a.active:
			a.last = d.first.Add(-time.Duration(10+i%40) * time.Minute)
		case i%13 == 10:
			a.last = d.first.AddDate(0, 0, -45)
		case i%13 == 11:
			a.last = d.first.AddDate(0, 0, -110)
		}
		if !a.last.IsZero() {
			a.requestID = ledger.NewEventGUID()
		}
		// Sample the workflow app and one in four additional integrations
		// for the shared report. This leaves federation-only build workloads
		// outside the key cohort. Keep the standalone report's broader sample.
		hasKey := i%4 == 0
		if inventory == nil {
			hasKey = i%4 != 3
		}
		if d.credentialReport && hasKey {
			a.keyID = d.id("key", i)
			a.credentialRowID = d.activityRowID("credential", a.appID, a.keyID)
			a.keyType = "certificate"
			if i%3 == 2 {
				a.keyType = "password"
			}
			a.created = d.first.AddDate(0, -6, -i%30)
			a.expires = a.created.AddDate(1, 0, 0)
		}
	}
}

// The pin passes opaque encoded IDs through from both reports. Seed the
// synthetic tokens separately from entity IDs and from each other.
func (d *directory) activityRowID(kind, appID string, keys ...string) string {
	parts := append([]string{"entra-directory-activity", kind, appID}, keys...)
	return base64.RawStdEncoding.EncodeToString([]byte(fixture.HexID(d.world.TenantID, 36, parts...)))
}

func (s snapshot) signinActivity() {
	var principals, credentials [2]int
	var active int
	for i := range s.apps {
		a := &s.apps[i]
		if a.active && (a.expires.IsZero() || s.now.Before(a.expires)) {
			active++
			// Model a few ordinary automation refreshes per app per day, plus
			// interactive traffic in the aggregate summary. One observation keeps
			// its request ID across polls until a new sign-in is seen.
			last := s.now.Add(-time.Duration(i%6) * time.Hour).Truncate(6 * time.Hour).Add(time.Duration(i%6) * time.Hour)
			if last.After(a.last) {
				a.last, a.requestID = last, ledger.NewEventGUID()
			}
		}
		age := s.now.Sub(a.last)
		last := "never"
		if !a.last.IsZero() {
			last = stamp(a.last)
		}
		for j, days := range [...]int{30, 90} {
			if a.last.IsZero() || age > time.Duration(days)*24*time.Hour {
				principals[j]++
				if a.credentialRowID != "" {
					credentials[j]++
				}
			}
		}
		warn := a.last.IsZero() || age > 90*24*time.Hour
		labels := attrs{"id": a.principalRowID, "app_id": a.appID}
		if !a.last.IsZero() {
			labels["last_sign_in_date_time"], labels["last_sign_in_request_id"] = last, a.requestID
		}
		s.log("entra.app_signin_activity", fmt.Sprintf("service principal %s: last_sign_in=%s", a.appID, last), warn, labels)
		if a.credentialRowID != "" {
			labels := attrs{"id": a.credentialRowID, "app_id": a.appID, "app_object_id": a.appObjectID,
				"resource_id": s.resourceID, "key_id": a.keyID, "key_type": a.keyType, "key_usage": "verify",
				"credential_origin": "application", "created_date_time": stamp(a.created), "expiration_date_time": stamp(a.expires)}
			if !a.last.IsZero() {
				labels["last_sign_in_date_time"], labels["last_sign_in_request_id"] = last, a.requestID
			}
			s.log("entra.app_signin_activity", fmt.Sprintf("app credential %s (app %s): last_sign_in=%s", a.keyID, a.appID, last), warn, labels)
		}
	}
	s.gauge("entra.serviceprincipal.signin.stale.total", "{service_principal}", "Service principals with no sign-in within the threshold.",
		point(principals[0], attrs{"threshold_days": 30}), point(principals[1], attrs{"threshold_days": 90}))
	if s.credentialReport {
		s.gauge("entra.app.credential.signin.stale.total", "{credential}", "App credentials with no sign-in within the threshold.",
			point(credentials[0], attrs{"threshold_days": 30}), point(credentials[1], attrs{"threshold_days": 90}))
	}
	// The D7 summary covers seven days, not just the last hourly poll:
	// four machine auths per day and roughly two interactive app sessions
	// per worker per business day, with occasional failed attempts.
	attempts := active * 4 * 7
	if active != 0 {
		attempts += s.members * 2 * 5
	}
	failures := attempts / 100
	s.gauge("entra.app.signin.summary.total", "{signin}", "App sign-ins over the last 7 days by result.",
		point(attempts-failures, attrs{"result": "success"}), point(failures, attrs{"result": "failure"}))
}

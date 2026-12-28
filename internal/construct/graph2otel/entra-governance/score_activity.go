// SPDX-License-Identifier: AGPL-3.0-only

package entragovernance

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func mfaRegistered(users int) int { return max(0, users-max(1, users/20)) }

func mfaScore(users int) float64 {
	if users == 0 {
		return 0
	}
	return 10 * float64(mfaRegistered(users)) / float64(users)
}

func (s snapshot) secureScore() {
	users := len(s.World.Users)
	// A representative set of controls rather than a fabricated full product
	// catalogue. MFA scores roughly 95% once the initial onboarding cohort is large.
	rows := []struct {
		name, category, status string
		score, max             float64
	}{
		{"MFARegistrationV2", "identity", "default", mfaScore(users), 10},
		{"BlockLegacyAuthentication", "identity", "reviewed", 5, 5},
		{"SharePointSharing", "data", "third_party", 3, 5},
	}
	countByCategory, countByStatus, scoreByCategory, maxByCategory := make(buckets), make(buckets), make(buckets), make(buckets)
	var current, maxScore float64
	for i, r := range rows {
		current += r.score
		maxScore += r.max
		scoreByCategory.add(r.score, r.category)
		maxByCategory.add(r.max, r.category)
		countByCategory.add(1, r.category)
		countByStatus.add(1, r.status)
		sev := otlp.SeverityInfo
		a := attrs{"control_name": r.name, "category": r.category, "score": r.score,
			"implementation_status": "Synthetic control assessment",
			"last_synced":           timestamp(s.Now.UTC().Truncate(24 * time.Hour)),
		}
		if i != 2 && (i != 0 || users > 0) {
			pct := 100 * r.score / r.max
			a["score_in_percentage"] = pct
			if pct < 100 {
				sev = otlp.SeverityWarn
			}
		}
		if i == 0 && users > 0 {
			a["control_count"], a["control_total"] = strconv.Itoa(mfaRegistered(users)), strconv.Itoa(users)
		}
		s.log("secure_score_control", fmt.Sprintf("secure score control %s: category=%s score=%g", r.name, r.category, r.score), sev, a)

		profile := attrs{"id": r.name, "category": r.category, "max_score": r.max, "rank": int64(i + 1),
			"tier": "Core", "threats": []string{"Account breach", "Data Exfiltration"}, "action_type": "Config",
			"action_url": "https://security.example.com/controls/" + r.name, "deprecated": "false",
			"implementation_cost": "Unknown", "user_impact": "Unknown",
		}
		if r.category == "identity" {
			profile["service"] = "AzureAD"
		}
		s.log("secure_score_control_profile", fmt.Sprintf("secure score control profile %s: category=%s max_score=%g", r.name, r.category, r.max), otlp.SeverityInfo, profile)
	}
	s.gauge("secure_score.current", "{score}", "Latest Microsoft Secure Score for the tenant.", point(current, nil))
	s.gauge("secure_score.max", "{score}", "Maximum attainable Microsoft Secure Score for the tenant.", point(maxScore, nil))
	s.gauge("secure_score.percentage", "%", "Latest Secure Score expressed as a percentage of the maximum attainable score.", point(100*current/maxScore, nil))
	s.gauge("secure_score.by_category", "{score}", "Current Secure Score achieved, summed by control category.", scoreByCategory.points("category")...)
	s.gauge("secure_score.max_by_category", "{score}", "Maximum attainable Secure Score, summed by control category.", maxByCategory.points("category")...)
	s.gauge("secure_score.control_profiles.by_category", "{control}", "Secure Score control profiles, by control category.", countByCategory.points("category")...)
	s.gauge("secure_score.control_profiles.by_status", "{control}", "Secure Score control profiles, by tenant implementation status.", countByStatus.points("status")...)
	// Synthetic comparison cohorts use the same score ceiling as the tenant.
	s.gauge("secure_score.peer_average", "{score}", "Peer average Secure Score, by comparison basis.",
		point(maxScore*0.65, attrs{"basis": "AllTenants"}), point(maxScore*0.72, attrs{"basis": "TotalSeats"}))
}

type activity struct {
	label string
	value float64
}

func (s snapshot) serviceActivity() {
	// In half an hour most staff are already signed in, not starting a new
	// session. Approximate a few sessions per seat per workday, with far less
	// overnight/weekend activity. Outcome categories can overlap (as upstream).
	at := s.Now.UTC().Truncate(30 * time.Minute).Add(-30 * time.Minute)
	bySite := make(map[string]int, len(s.World.Sites))
	for _, u := range s.World.Users {
		bySite[u.SiteID]++
	}
	workFraction := func(t time.Time) float64 {
		if t.Weekday() == time.Saturday || t.Weekday() == time.Sunday {
			return 0.015
		}
		if t.Hour() >= 8 && t.Hour() < 18 {
			return 0.11
		}
		return 0.025
	}
	signins := 0.0
	for _, site := range s.World.Sites {
		local := at
		if site.Location != nil {
			local = at.In(site.Location)
		}
		signins += float64(bySite[site.ID]) * workFraction(local)
		delete(bySite, site.ID)
	}
	for _, n := range bySite {
		signins += float64(n) * workFraction(at)
	}
	emit := func(name, unit, description string, activities ...activity) {
		// The pinned serviceActivity collector processes one complete bucket
		// per function, including measured zeros.
		s.Rows(len(activities))
		points := make([]otlp.NumberPoint, 0, len(activities))
		for _, a := range activities {
			points = append(points, point(math.Round(a.value), attrs{"activity": a.label, "aggregation_interval_minutes": int64(30)}))
		}
		s.gauge("service_activity."+name, unit, description, points...)
	}
	emit("signins", "{signin}", "Count of tenant sign-ins in the latest complete 30-minute bucket, by activity (MFA success/failure, SAML, Conditional Access outcome). Beta M365 monitoring serviceActivity surface (#368) — measured sign-in experience, distinct from m365.service_health's declared incidents. See the package doc.",
		activity{"mfa_signin_success", signins * 0.84}, activity{"mfa_signin_failure", signins * 0.025}, activity{"saml_signin_success", signins * 0.24},
		activity{"ca_blocked_signin", signins * 0.015}, activity{"ca_compliant_devices_signin_success", signins * 0.68}, activity{"ca_managed_devices_signin_success", signins * 0.74})
	emit("network_access_apps", "{app}", "Count of Global Secure Access app-policy evaluations in the latest complete 30-minute bucket, by activity (internet/private app policy, allowed/blocked).",
		activity{"internet_app_policy_allowed_apps", signins * 0.56}, activity{"internet_app_policy_blocked_apps", signins * 0.008},
		activity{"private_apps_allowed_by_connector", signins * 0.21}, activity{"private_apps_blocked_by_connector", signins * 0.004})
	emit("network_access_users", "{user}", "Count of Global Secure Access user-policy evaluations in the latest complete 30-minute bucket, by activity (internet/private app policy, allowed/blocked).",
		activity{"internet_app_policy_allowed_users", signins * 0.48}, activity{"internet_app_policy_blocked_users", signins * 0.008},
		activity{"private_app_users_allowed_by_connector", signins * 0.18}, activity{"private_app_users_blocked_by_connector", signins * 0.004})
	// One modelled remote branch per office. No fault is simulated, so the
	// disconnected buckets are measured zeros, not missing values.
	branches := float64(len(s.World.Sites))
	emit("network_access_branches", "{branch}", "Count of Global Secure Access remote-network branches in the latest complete 30-minute bucket, by connectivity activity (alive, BGP/tunnel connected or disconnected).",
		activity{"remote_network_branches_alive", branches}, activity{"remote_network_branches_bgp_connected", branches},
		activity{"remote_network_branches_bgp_disconnected", 0}, activity{"remote_network_branches_tunnel_connected", branches}, activity{"remote_network_branches_tunnel_disconnected", 0})
}

// SPDX-License-Identifier: AGPL-3.0-only

package entrapolicy

import (
	"fmt"
	"strconv"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func crossTenantAccess(s snapshot) {
	const name = "Cross-tenant access policy"
	root := s.id("cross-tenant-policy", 0)
	s.log("entra.cross_tenant_access_policy", "cross-tenant access policy "+root, attrs{"id": root, "display_name": name})

	id := s.id("cross-tenant-default", 0)
	a := attrs{"id": id, "is_service_default": "false"}
	var trust, consent, access []otlp.NumberPoint
	for _, setting := range []string{"mfa_accepted", "compliant_device_accepted", "hybrid_azure_ad_joined_device_accepted"} {
		a["inbound_trust_"+setting] = "false"
		trust = append(trust, point(0, attrs{"setting": setting}))
	}
	for _, direction := range []string{"inbound", "outbound"} {
		a["automatic_consent_"+direction+"_allowed"] = "false"
		consent = append(consent, point(0, attrs{"direction": direction}))
	}
	add := func(service, direction, kind, prefix, accessType string, ids []string) {
		a[prefix+"_access_type"] = accessType
		targets(a, prefix, ids)
		access = append(access, point(1, attrs{"service": service, "direction": direction, "target_kind": kind, "access_type": accessType}))
	}
	for _, block := range []struct{ service, direction, prefix, access string }{
		{"b2b_collaboration", "inbound", "b2b_collab_inbound", "allowed"},
		{"b2b_collaboration", "outbound", "b2b_collab_outbound", "allowed"},
		{"b2b_direct_connect", "inbound", "b2b_direct_inbound", "blocked"},
		{"b2b_direct_connect", "outbound", "b2b_direct_outbound", "blocked"},
		{"tenant_restrictions", "inbound", "tenant_restrictions", "blocked"},
	} {
		add(block.service, block.direction, "users_and_groups", block.prefix+"_users", block.access, []string{"AllUsers"})
		add(block.service, block.direction, "applications", block.prefix+"_apps", block.access, []string{"AllApplications"})
	}
	// The pinned test models this optional block as a restriction with no
	// target list. A single-office estate leaves the block unconfigured.
	if len(s.World.Sites) > 1 {
		add("tenant_restrictions", "inbound", "devices", "tenant_restrictions_devices", "blocked", nil)
	}
	s.log("entra.cross_tenant_access_default", "cross-tenant access default configuration "+id, a)
	s.gauge("entra.cross_tenant_access.inbound_trust", "1", trust...)
	s.gauge("entra.cross_tenant_access.automatic_user_consent", "1", consent...)
	s.gauge("entra.cross_tenant_access.access", "1", access...)
	s.gauge("entra.cross_tenant_access.partners.total", "{partner}", point(float64(s.partnerCount()), nil))
}

func (s snapshot) partnerCount() int {
	// An estate coordinating with an office outside its first site models one
	// additional configured partner; hundreds of employees need not imply
	// hundreds of supplier relationships.
	return min(2, max(1, len(s.World.Sites)))
}

type relationshipMeasurement struct {
	prefix, kind, metric, unit string
	users, apps                *[2]int
}

func relatedTenants(s snapshot) {
	const prefix = "entra.related_tenants."
	s.gauge(prefix+"discovery_enabled", "{setting}", point(1, nil))
	s.gauge(prefix+"can_receive_invitations", "{setting}", point(0, nil))

	// A measured partner cohort is a small fraction of local employees, with
	// fewer monthly active users than recorded registrations. Another partner
	// may be discovered before Graph has supplied any activity aggregates.
	n := len(s.World.Users)
	registeredOut := min(n, n/20+1)
	activeOut := min(registeredOut, n/40+1)
	day := s.Now.UTC().Truncate(24 * time.Hour)
	updated := day.Format(time.RFC3339)
	watermark := day.AddDate(0, 0, -1).Format(time.RFC3339)
	measurements := []relationshipMeasurement{
		{"b2b_registration", "b2b_registration", "b2b_registered_users", "{user}", &[2]int{3, registeredOut}, nil},
		{"b2b_signin", "b2b_signin", "b2b_signin_users", "{user}", &[2]int{2, activeOut}, &[2]int{1, 1}},
		{"app_b2b_signin", "app_b2b_signin", "", "", &[2]int{1, activeOut / 2}, &[2]int{1, 1}},
		{"multi_tenant_app", "multi_tenant_application", "multi_tenant_applications", "{application}", nil, &[2]int{1, 1}},
	}
	covered := map[string]int{}
	totals := map[string][2]int{}
	for i := range s.partnerCount() {
		id := s.id("partner-tenant", i)
		a := attrs{"related_tenant_id": id, "created_date_time": inventoryCreated, "is_microsoft_infrastructure": false, "has_billing_metrics": false}
		if i == 0 {
			a["metrics_first_observed_date_time"] = inventoryModified
			for _, m := range measurements {
				covered[m.kind]++
				a[m.prefix+"_updated_date_time"] = updated
				a[m.prefix+"_watermark_date_time"] = watermark
				for i, d := range []string{"inbound", "outbound"} {
					if m.users != nil {
						a[m.prefix+"_"+d+"_users"] = float64(m.users[i])
					}
					if m.apps != nil {
						a[m.prefix+"_"+d+"_applications"] = float64(m.apps[i])
					}
				}
				if m.metric != "" {
					values := m.users
					if values == nil {
						values = m.apps
					}
					old := totals[m.metric]
					totals[m.metric] = [2]int{old[0] + values[0], old[1] + values[1]}
				}
			}
		}
		s.log("entra.related_tenant", fmt.Sprintf("related tenant %s (external)", id), a)
	}
	s.gauge(prefix+"total", "{tenant}", point(float64(s.partnerCount()), attrs{"is_microsoft_infrastructure": false}), point(0, attrs{"is_microsoft_infrastructure": true}))
	var coverage []otlp.NumberPoint
	for _, m := range measurements {
		coverage = append(coverage, point(float64(covered[m.kind]), attrs{"kind": m.kind}))
		if v, ok := totals[m.metric]; ok {
			s.gauge(prefix+m.metric, m.unit, point(float64(v[0]), attrs{"direction": "inbound"}), point(float64(v[1]), attrs{"direction": "outbound"}))
		}
	}
	s.gauge(prefix+"with_metrics", "{tenant}", append(coverage, point(0, attrs{"kind": "billing"}))...)
}

func boolAttr(v bool) string { return strconv.FormatBool(v) }

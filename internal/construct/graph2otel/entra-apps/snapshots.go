// SPDX-License-Identifier: AGPL-3.0-only

package entraapps

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Snapshot groups have at most four bounded dimensions. Keep their emission
// order stable and do not emit zeroes for unobserved combinations.
type counts map[[4]string]int

func (c counts) points(keys ...string) []otlp.NumberPoint {
	points := make([]otlp.NumberPoint, 0, len(c))
	for _, group := range slices.SortedFunc(maps.Keys(c), func(a, b [4]string) int { return slices.Compare(a[:], b[:]) }) {
		attrs := make(map[string]any, len(keys))
		for i, key := range keys {
			attrs[key] = group[i]
		}
		points = append(points, point(c[group], attrs))
	}
	return points
}

// The passive projections below follow graph2otel 752c2ae's appownership,
// credentialexpiry and agentgovernance mappers.
func (s *Snapshot) projectOwnership(now time.Time, inv *inventory) {
	apps, principals, byIssuer := counts{}, counts{}, counts{}
	for _, a := range inv.apps {
		attrs := map[string]any{
			"app_id": a.appID, "display_name": a.name, "sign_in_audience": a.audience,
			"created_date_time": a.created.Format(time.RFC3339),
		}
		n := ownerFields(attrs, a.entity)
		apps[[4]string{strconv.FormatBool(n > 0), a.audience}]++
		s.logTwin("entra.application", fmt.Sprintf("application %s: owners=%d audience=%s", a.name, n, a.audience), attrs, n == 0)
	}
	for _, p := range inv.principals {
		attrs := map[string]any{
			"service_principal_object_id": p.id, "app_id": p.appID, "display_name": p.name, "service_principal_type": p.kind,
		}
		n := ownerFields(attrs, p.entity)
		principals[[4]string{strconv.FormatBool(n > 0), p.kind}]++
		s.logTwin("entra.service_principal", fmt.Sprintf("service principal %s: owners=%d type=%s", p.name, n, p.kind), attrs, n == 0)
	}
	for _, trust := range inv.trusts {
		issuer := "https://" + trust.issuerHost
		byIssuer[[4]string{trust.issuerHost}]++
		attrs := map[string]any{
			"app_id": trust.app.appID, "display_name": trust.app.name, "credential_name": trust.name,
			"issuer": issuer, "subject": trust.subject, "audiences": trust.audience,
		}
		s.logTwin("entra.federated_identity_credential",
			fmt.Sprintf("federated identity credential %s on %s: issuer=%s subject=%s", trust.name, trust.app.name, issuer, trust.subject), attrs, true)
	}
	s.gauge(now, "entra.application.ownership", "{application}", "Applications by whether they have an owner and by sign-in audience.", apps.points("has_owner", "sign_in_audience"))
	s.gauge(now, "entra.service_principal.ownership", "{service_principal}", "Service principals by whether they have an owner and by type.", principals.points("has_owner", "service_principal_type"))
	s.gauge(now, "entra.application.federated_credentials", "{credential}", "Application federated identity credentials, by issuer host.", byIssuer.points("issuer_host"))
}

func ownerFields(attrs map[string]any, e entity) int {
	if e.owner == nil {
		attrs["owner_count"] = int64(0)
		return 0
	}
	attrs["owner_count"] = int64(1)
	if e.owner.UPN != "" {
		attrs["owner_principal_names"] = e.owner.UPN
	}
	return 1
}

func (s *Snapshot) projectExpiry(now time.Time, inv *inventory) {
	groups := counts{}
	for _, owner := range []string{applicationOwner, principalOwner} {
		for _, kind := range []string{certificate, secret} {
			for _, bucket := range []string{"expired", "lt_7d", "lt_30d", "lt_90d", "gt_90d"} {
				groups[[4]string{owner, kind, bucket}] = 0
			}
		}
	}
	for _, c := range inv.credentials {
		if c.end.IsZero() {
			continue
		}
		bucket := expiryBucket(c.end.Sub(now))
		groups[[4]string{c.ownerType, c.kind, bucket}]++
		end := c.end.UTC().Format(time.RFC3339Nano)
		attrs := map[string]any{
			"owner_type": c.ownerType, "credential_type": c.kind, "end_date_time": end, "expiry_bucket": bucket,
		}
		putString(attrs, "app_id", c.owner.appID)
		putString(attrs, "app_object_id", c.owner.id)
		putString(attrs, "display_name", c.owner.name)
		putString(attrs, "key_id", c.id)
		putString(attrs, "credential_display_name", c.name)
		if !c.start.IsZero() {
			attrs["start_date_time"] = c.start.UTC().Format(time.RFC3339Nano)
		}
		if c.kind == certificate {
			putString(attrs, "custom_key_identifier", c.customKeyID)
			putString(attrs, "key_type", c.keyType)
			putString(attrs, "key_usage", c.usage)
		}
		s.logTwin("entra.app_credential",
			fmt.Sprintf("%s credential %s for %s %s: expiry_bucket=%s end_date_time=%s",
				c.kind, cmp.Or(c.name, c.id, "unknown"), c.ownerType, cmp.Or(c.owner.name, c.owner.appID, c.owner.id, "unknown"), bucket, end),
			attrs, bucket == "expired" || bucket == "lt_7d")
	}
	s.gauge(now, "entra.credentials.expiring.total", "{credential}", "Count of application and service-principal credentials (secrets and certificates) by expiry window.", groups.points("owner_type", "credential_type", "expiry_bucket"))
}

func putString(attrs map[string]any, key, value string) {
	if value != "" {
		attrs[key] = value
	}
}

func expiryBucket(remaining time.Duration) string {
	switch {
	case remaining <= 0:
		return "expired"
	case remaining <= 7*day:
		return "lt_7d"
	case remaining <= 30*day:
		return "lt_30d"
	case remaining <= 90*day:
		return "lt_90d"
	default:
		return "gt_90d"
	}
}

func (s *Snapshot) projectAgents(now time.Time, tenantID string, inv *inventory) {
	principalCounts, agentCounts := counts{}, counts{}
	withoutOwner, withoutSponsor := 0, 0
	for _, b := range inv.blueprints {
		a, p := b.app, b.principal
		blueprint := map[string]any{
			"id": a.id, "app_id": a.appID, "display_name": a.name, "created_date_time": a.created.Format(time.RFC3339),
			"publisher_domain": b.publisher, "sign_in_audience": a.audience,
		}
		putString(blueprint, "created_by_app_id", inv.makerAppID)
		s.logTwin("entra.agent_blueprint", fmt.Sprintf("agent identity blueprint %s (%s)", a.name, a.appID), blueprint, false)
		attrs := map[string]any{
			"id": p.id, "app_id": p.appID, "app_display_name": a.name, "display_name": p.name,
			"app_owner_organization_id": tenantID, "sign_in_audience": a.audience, "service_principal_type": p.kind,
		}
		if len(b.tags) > 0 {
			// The source's OTLP emitter converts string lists to comma-separated strings.
			attrs["tags"] = strings.Join(b.tags, ",")
		}
		enabled := boolAttr(attrs, "account_enabled", b.enabled)
		principalCounts[[4]string{enabled, a.audience}]++
		s.logTwin("entra.agent_blueprint_principal", fmt.Sprintf("agent identity blueprint principal %s (%s)", p.name, p.appID), attrs, false)
	}
	for _, a := range inv.agents {
		attrs := map[string]any{
			"id": string(a.ID), "display_name": a.DisplayName, "blueprint_id": string(a.BlueprintObjectID),
			"created_date_time": a.created.Format(time.RFC3339), "service_principal_type": "ServiceIdentity",
		}
		putString(attrs, "created_by_app_id", inv.makerAppID)
		enabled := boolAttr(attrs, "account_enabled", a.enabled)
		roleRequired := boolAttr(attrs, "app_role_assignment_required", a.roleRequired)
		owners := principalFields(attrs, "owner", string(a.OwnerUserID))
		sponsors := principalFields(attrs, "sponsor", string(a.SponsorUserID))
		if owners == 0 {
			withoutOwner++
		}
		if sponsors == 0 {
			withoutSponsor++
		}
		agentCounts[[4]string{enabled, strconv.FormatBool(owners > 0), strconv.FormatBool(sponsors > 0), roleRequired}]++
		s.logTwin("entra.agent_identity", fmt.Sprintf("agent identity %s: sponsors=%d owners=%d", a.DisplayName, sponsors, owners), attrs, owners == 0 || sponsors == 0)
	}
	s.gauge(now, "entra.agent_governance.blueprints.total", "{blueprint}", "Count of Entra Agent ID blueprint applications.", []otlp.NumberPoint{point(len(inv.blueprints), nil)})
	s.gauge(now, "entra.agent_governance.blueprint_principals", "{principal}", "Agent ID blueprint principals, by account-enabled state and sign-in audience.", principalCounts.points("account_enabled", "sign_in_audience"))
	s.gauge(now, "entra.agent_governance.agents", "{agent}", "Agent identities, by account-enabled state, sponsor/owner presence, and app-role-assignment requirement.", agentCounts.points("account_enabled", "has_owner", "has_sponsor", "app_role_assignment_required"))
	s.gauge(now, "entra.agent_governance.agents.without_sponsor", "{agent}", "Count of agent identities with zero sponsors.", []otlp.NumberPoint{point(withoutSponsor, nil)})
	s.gauge(now, "entra.agent_governance.agents.without_owner", "{agent}", "Count of agent identities with zero owners.", []otlp.NumberPoint{point(withoutOwner, nil)})
}

func boolAttr(attrs map[string]any, key string, value *bool) string {
	if value == nil {
		return "unknown"
	}
	label := strconv.FormatBool(*value)
	attrs[key] = label
	return label
}

func principalFields(attrs map[string]any, prefix, id string) int {
	// This model assigns at most one user for each relationship. Empty but
	// known relationships have an explicit count and no identifier.
	n := 0
	if id != "" {
		attrs[prefix+"_ids"] = id
		n = 1
	}
	attrs[prefix+"_count"] = float64(n)
	attrs[prefix+"s_truncated"] = "false"
	return n
}

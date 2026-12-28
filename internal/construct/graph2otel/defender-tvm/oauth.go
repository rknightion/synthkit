// SPDX-License-Identifier: AGPL-3.0-only

package defendertvm

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/directoryfacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

type app struct {
	id, principal, name, principalName, owner string
	oauthID, oauthPrincipal                   string
	privilege, status, origin                 string
	admin                                     bool
	consents                                  int
	risk                                      float64
	permissions                               []string
}

func (e *estate) addApps(inventory *directoryfacts.ApplicationInventory) {
	n := len(e.world.Users)
	if n == 0 || inventory == nil {
		return
	}
	// Bound the fictional consent inventory independently of the directory census.
	for i, p := range inventory.Applications[:min(len(inventory.Applications), 16, 1+(n-1)/12)] {
		if p.App.AppID == "" || p.Principal.AppID != p.App.AppID || p.Principal.ObjectID == "" || p.App.DisplayName == "" || p.Principal.DisplayName == "" {
			continue
		}
		a := app{
			id: string(p.App.AppID), principal: string(p.Principal.ObjectID), name: p.App.DisplayName, principalName: p.Principal.DisplayName,
			owner: e.world.TenantID, privilege: "Low", status: "Enabled", origin: "Internal",
			consents: max(1, n/(2+i)), risk: 16,
			permissions: []string{"User.Read"},
		}
		// OAuth inventory keys are not aliases for Entra logical or object IDs.
		a.oauthID = e.keyedID("oauth-inventory-app", a.id)
		a.oauthPrincipal = e.keyedID("oauth-inventory-principal", a.id)
		switch i % 4 {
		case 1:
			a.privilege, a.risk = "Medium", 42
			a.permissions = []string{"User.Read", "Files.Read"}
		case 2:
			a.privilege, a.risk, a.admin = "High", 72, true
			a.permissions = []string{"User.Read", "Files.Read.All"}
		}
		e.apps = append(e.apps, a)
	}
}

func (e *estate) oauth(t *common.Tick) {
	type bucket struct {
		privilege, status, origin string
		admin                     bool
	}
	type summary struct {
		users int
		risk  float64
	}
	counts := map[bucket]int{}
	var order []bucket
	byPrivilege := map[string]summary{}
	for _, a := range e.apps {
		key := bucket{a.privilege, a.status, a.origin, a.admin}
		if counts[key] == 0 {
			order = append(order, key)
		}
		counts[key]++
		p := byPrivilege[a.privilege]
		p.users += a.consents
		p.risk = max(p.risk, a.risk)
		byPrivilege[a.privilege] = p
		fields := attrs{
			"oauth_app_id": a.oauthID, "service_principal_id": a.oauthPrincipal, "app_name": a.name,
			"app_status": a.status, "privilege_level": a.privilege, "app_origin": a.origin, "app_owner_tenant_id": a.owner,
			"added_on_time": e.daysAgo(180), "last_used_time": e.daysAgo(1), "risk_score": a.risk,
			"admin_consented": strconv.FormatBool(a.admin), "consented_users_count": float64(a.consents), "is_verified_publisher": "false",
			"permission_values": strings.Join(a.permissions, ","), "permissions_count": float64(len(a.permissions)),
		}
		severity := otlp.SeverityInfo
		if a.privilege == "High" {
			severity = otlp.SeverityWarn
		}
		logTwin(t, "defender.oauth_app", fmt.Sprintf("oauth app %q (privilege=%s, publisher=%q)", a.name, a.privilege, ""), fields, severity)
	}
	var apps, users, risk []otlp.NumberPoint
	t.Rows(len(order))
	for _, k := range order {
		apps = append(apps, point(attrs{"privilege_level": k.privilege, "app_status": k.status, "app_origin": k.origin, "admin_consented": strconv.FormatBool(k.admin)}, float64(counts[k])))
	}
	for _, p := range slices.Sorted(maps.Keys(byPrivilege)) {
		t.HuntQuery("oauth_twin_" + p)
		a := attrs{"privilege_level": p}
		users = append(users, point(a, float64(byPrivilege[p].users)))
		risk = append(risk, point(a, byPrivilege[p].risk))
	}
	gauge(t, "defender.oauth_app.apps", "{app}", "Consented OAuth applications, by privilege level, status, origin and admin-consent.", apps)
	gauge(t, "defender.oauth_app.consented_users", "{user}", "Summed user consents for OAuth apps, by privilege level.", users)
	gauge(t, "defender.oauth_app.max_risk_score", "{score}", "Highest Defender OAuth-app risk score, by privilege level.", risk)
}

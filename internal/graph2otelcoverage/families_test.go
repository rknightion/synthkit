// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"fmt"
	"strings"
)

var familyPackages = map[string]string{
	"teams-calls":              "teams/callrecords",
	"teams-call-metrics":       "", // same package as the log family; the signal kind distinguishes these.
	"teams-pstn":               "teams/directroutingcalls teams/pstncalls",
	"teams-voiceapps":          "teams/autoattendants teams/callqueues teams/voiceapps",
	"teams-network":            "teams/networktopology teams/pstngateways teams/sipdevicepolicy",
	"teams-phone":              "m365/teamsphone/numbers m365/teamsphone/users teams/sipdevices",
	"m365-teams":               "m365/teams m365/teamsusage",
	"m365-health":              "m365/servicehealth m365/servicemessage m365/collaborationactivity",
	"selfobs-collectors":       "internal/availability internal/startupevent",
	"entra-signin":             "entra/directoryaudits entra/graphactivity entra/graphnotifications entra/networkaccesstraffic entra/provisioning entra/signins",
	"entra-risk":               "entra/agentriskdetections entra/risk entra/riskdetections entra/riskyagents entra/securityalerts entra/securityincidents entra/spriskdetections",
	"entra-directory":          "entra/deleteditems entra/devices entra/directorycounts entra/domains entra/groups entra/licensing entra/mfaregistration entra/organization entra/privilegedgroups entra/signinactivity entra/syncerrors entra/users",
	"entra-apps":               "entra/agentgovernance entra/appownership entra/consent entra/credentialexpiry",
	"entra-policy":             "entra/agreements entra/authmethodspolicy entra/authstrength entra/conditionalaccess entra/crosstenantaccess entra/gsa entra/relatedtenants entra/tenantpolicy",
	"entra-governance":         "entra/accessreviews entra/directoryrecovery entra/pimalerts entra/pimrolepolicies entra/recommendations entra/roledefinitions entra/roles entra/securescore entra/serviceactivity",
	"intune-devices":           "intune/bootsecurity intune/compliance intune/compliancealerts intune/defenderreport intune/detectedapps intune/deviceattestation intune/deviceencryption intune/deviceswithoutcompliancepolicy intune/enrollment intune/enrollmentevents intune/firewallstatus intune/hardwareinventory intune/malware intune/manageddevices intune/noncompliantsettings",
	"intune-config":            "intune/appinstallreport intune/appprotection intune/configassignments intune/configprofiledevicestatus intune/configprofiles intune/configsettingstatus intune/gpoanalytics intune/mobileapps intune/remediationrunstates intune/scripts intune/settingscatalog",
	"intune-updates":           "intune/autopilot intune/autopilotdeployment intune/autopilotdeploymentapps intune/autopilotdeploymentscripts intune/autopilotevents intune/driverupdatesummary intune/featureupdatedevices intune/featureupdatesummary intune/qualityupdatesummary intune/updates intune/windowsupdates",
	"intune-analytics":         "intune/endpointanalytics",
	"intune-platform":          "intune/appletokens intune/auditevents intune/certificates intune/certinventoryreport intune/cloudpcaudit intune/cloudpki intune/connectors intune/epmdenied intune/epmelevationevents intune/epmelevations intune/epmelevationsbypublisher intune/epmelevationsbyuser intune/rbac",
	"m365-audit":               "m365/activity m365/unifiedaudit",
	"exchange-config":          "m365/exchangeaccepteddomains m365/exchangeauditbypass m365/exchangeauditconfig m365/exchangeconnectionfilter m365/exchangeconnectors m365/exchangedkim m365/exchangemailboxes m365/exchangeorgconfig m365/exchangeoutboundspam m365/exchangeremotedomains m365/exchangetransportrules m365/inboxrules m365/mailboxdelegation m365/mailboxusage",
	"exchange-trace":           "m365/messagetrace",
	"m365-sharepoint":          "m365/sharepointsettings m365/storage",
	"purview":                  "purview/dlppolicies purview/ediscoverycases purview/ediscoveryhealth purview/retentionlabels purview/sensitivitylabels",
	"defender-device-activity": "defender/deviceprocess defender/devicefile defender/devicefilecert defender/deviceimageload defender/deviceregistry",
	"defender-device-state":    "defender/devicenetwork defender/devicenetworkinfo defender/devicelogon defender/deviceevent defender/deviceinfo",
	"defender-alerts":          "defender/alertevidence defender/alertinfo defender/behaviorentities defender/behaviorinfo defender/cloudapp defender/identityinfo defender/identitylogon defender/urlclickevents",
	"defender-office":          "defender/allowblocklist defender/email defender/emailattachment defender/emailpostdelivery defender/emailurlinfo defender/mdopolicies defender/mdorules defender/messageevents defender/messageurlinfo defender/quarantine",
	"defender-tvm":             "defender/exposuregraph defender/oauthapps defender/secureconfig defender/softwareinventory defender/vulnerabilities",
	"mdca":                     "mdca/clouddiscovery mdca/discoveryparse",
	"selfobs-exporter":         "selfobs/blobcategories internal/annotations internal/blobpipeline internal/collector internal/eventhubpipeline internal/exoclient internal/exportjob internal/graphclient internal/huntclient internal/license internal/logpipeline internal/mdcaclient internal/o365activityclient internal/teamsadminclient internal/telemetry internal/wirecheck",
}

func packageOwners() (map[string]string, error) {
	out := map[string]string{}
	for family, packages := range familyPackages {
		for _, path := range strings.Fields(packages) {
			if !strings.HasPrefix(path, "internal/") {
				path = "internal/collectors/" + path
			}
			if prior := out[path]; prior != "" {
				return nil, fmt.Errorf("%s: owners %s and %s", path, prior, family)
			}
			out[path] = family
		}
	}
	return out, nil
}

func owner(s signalSpec, packages map[string]string) (string, error) {
	var assigned string
	for _, path := range s.packages {
		family := packages[path]
		if family == "" {
			return "", fmt.Errorf("unknown emitting package %s", path)
		}
		switch {
		case s.name == "entra.graph_activity" && path == "internal/blobpipeline":
			// Infrastructure emits the same event as the Graph activity collector.
			family = "entra-signin"
		case s.domain == "graph2otel" && strings.HasPrefix(path, "internal/collectors/"):
			// Collector call sites can also emit the cross-cutting exporter instruments.
			family = "selfobs-exporter"
		case path == "internal/collector" && (strings.HasPrefix(s.name, "graph2otel.collection.") || strings.HasPrefix(s.name, "graph2otel.collector.") || strings.HasPrefix(s.name, "io.m7kni.exporter.collector.") || s.name == "graph2otel.build_info"):
			family = "selfobs-collectors"
		case path == "internal/collectors/teams/callrecords" && s.kind != "log":
			family = "teams-call-metrics"
		}
		if assigned != "" && family != assigned {
			return "", fmt.Errorf("emitting packages disagree: %s and %s", assigned, family)
		}
		assigned = family
	}
	return assigned, nil
}

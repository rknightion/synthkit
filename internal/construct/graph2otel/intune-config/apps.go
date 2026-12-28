// SPDX-License-Identifier: AGPL-3.0-only

package intuneconfig

import (
	"strconv"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
)

const publisher = "Fictional Office Tools"

const (
	installed = iota
	failed
	notApplicable
	notInstalled
	pending
	installStates
)

type app struct {
	name, platform, code, subtype, publishingState string
	installs                                       [installStates]int
}

func (a app) id(tenant string) string {
	if a.subtype == "officeSuiteApp" {
		// The Autopilot preparation report calls the same catalogue object's
		// GUID application_id, while the install aggregate calls it app_id.
		return entityID("intune-updates-app", tenant, "office-suite")
	}
	return entityID("intune-mobile-app", tenant, a.platform+"\x00"+a.name)
}

func appCatalogue(e *estate) []app {
	// Desktop machines carry a standard browser and the office suite used at
	// preparation. One newer companion is in a staged rollout. A small
	// mobile group carries the enrolled iOS app.
	browser := app{"Work Browser", "windows", "5", "win32LobApp", "published", [installStates]int{installed: len(e.windows)}}
	office := app{"Workstation office suite", "windows", "5", "officeSuiteApp", "published", [installStates]int{installed: len(e.windows)}}
	rollout := app{name: "Work Companion", platform: "windows", code: "5", subtype: "win32LobApp", publishingState: "published"}
	for _, d := range e.windows {
		switch d.cohort {
		case 0, 1:
			rollout.installs[pending]++
		case 2:
			rollout.installs[failed]++
		case 3:
			rollout.installs[notApplicable]++
		case 5, 6:
			rollout.installs[notInstalled]++
		default:
			rollout.installs[installed]++
		}
	}
	mobile := app{name: "Work Companion Mobile", platform: "ios", code: "2", subtype: "iosVppApp", publishingState: "published"}
	for i := range e.users {
		if i%10 != 0 {
			continue
		}
		if i%100 == 10 {
			mobile.installs[pending]++
		} else {
			mobile.installs[installed]++
		}
	}
	return []app{browser, office, rollout, mobile}
}

func appInstallStatus(t *common.Tick, e *estate, transport common.Transport) {
	var counts bucketCounts[[2]string]
	for _, a := range e.apps {
		id := a.id(e.tenant)
		t.ReportRow([]string{"DisplayName", "ApplicationId", "Platform", "Publisher", "InstalledDeviceCount", "FailedDeviceCount", "NotApplicableDeviceCount", "NotInstalledDeviceCount", "PendingInstallDeviceCount"},
			a.name, id, a.code, publisher, strconv.Itoa(a.installs[installed]), strconv.Itoa(a.installs[failed]), strconv.Itoa(a.installs[notApplicable]), strconv.Itoa(a.installs[notInstalled]), strconv.Itoa(a.installs[pending]))
		twin(t, transport, "app_install_status", "Intune app install status", a.installs[failed] > 0, attrs{
			"app_id": id, "app_name": a.name, "publisher": publisher,
			"platform": a.platform, "platform_code": a.code, "installed_device_count": strconv.Itoa(a.installs[installed]),
			"failed_device_count": strconv.Itoa(a.installs[failed]), "not_applicable_device_count": strconv.Itoa(a.installs[notApplicable]),
			"not_installed_device_count": strconv.Itoa(a.installs[notInstalled]), "pending_install_device_count": strconv.Itoa(a.installs[pending]),
		})
		for i, state := range []string{"installed", "failed", "not_applicable", "not_installed", "pending"} {
			counts.add([2]string{state, a.platform}, a.installs[i])
		}
	}
	gauge(t, "app_install_status.installations", "{installation}", counts.points(func(k [2]string) attrs {
		return attrs{"install_state": k[0], "platform": k[1]}
	})...)
}

func mobileApps(t *common.Tick, e *estate, _ common.Transport) {
	t.Rows(len(e.apps))
	var counts bucketCounts[[2]string]
	var status [5]int
	for _, a := range e.apps {
		counts.add([2]string{a.subtype, a.publishingState}, 1)
		if a.platform == "ios" {
			// The same mobile assignment delivers the app and its configuration.
			status[0] += a.installs[pending]
			status[2] += a.installs[installed]
		}
	}
	gauge(t, "mobile_apps.count", "{app}", counts.points(func(k [2]string) attrs {
		return attrs{"app_type": k[0], "publishing_state": k[1]}
	})...)
	gauge(t, "mobile_app_config.status", "{device}", statePoints("status", []string{"pending", "not_applicable", "success", "error", "failed"}, status[:], attrs{"policy_name": "Work Companion mobile preferences"})...)
}

func appProtection(t *common.Tick, e *estate, transport common.Transport) {
	t.Rows(3)
	// One assigned protection policy plus a shared mobile configuration; an
	// old unassigned WIP object is inventory only, not an active deployment.
	gauge(t, "app_protection.policy.count", "{policy}", point(1, attrs{"platform": "ios", "assigned": true}), point(1, attrs{"platform": "cross_platform", "assigned": true}))
	gauge(t, "wip.policy.count", "{policy}", point(1, attrs{"assigned": false}))
	var reasons bucketCounts[string]
	for i, user := range e.users {
		if i%5 != 0 {
			continue
		} // subset uses a registered work app on a phone
		t.Rows(1)
		reason := "none"
		if i%400 == 120 { // a rare existing flagged registration, not an enforcement action
			reason = "rooted_device"
			a := attrs{"platform": "ios", "flagged_reasons": reason, "app_identifier": "com.example.workcompanion",
				"device_tag": entityID("intune-mobile-registration-tag", e.tenant, user.ID)}
			if user.ID != "" {
				a["user_id"] = user.ID
			}
			twin(t, transport, "app_registration", "flagged managed app registration (ios): rooted_device", true, a)
		}
		reasons.add(reason, 1)
	}
	gauge(t, "app_protection.flagged_registrations", "{registration}", reasons.points(func(reason string) attrs {
		return attrs{"flagged_reason": reason, "platform": "ios"}
	})...)
}

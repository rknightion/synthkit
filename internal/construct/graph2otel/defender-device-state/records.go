// SPDX-License-Identifier: AGPL-3.0-only

package defenderdevicestate

import (
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/rknightion/synthkit/internal/fixture"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func record(name, body string, at time.Time, attrs map[string]any) otlp.LogRecord {
	return otlp.LogRecord{EventName: name, Time: at.UTC(), Body: body, Severity: otlp.SeverityInfo, Attrs: attrs}
}

func (d device) identity() map[string]any {
	return map[string]any{"device_id": d.id, "device_name": d.name, "machine_group": d.group}
}

func (d device) info(at time.Time) otlp.LogRecord {
	const platform, version, health = "Windows11", "10.0.26100", "Active"
	a := d.identity()
	if d.aadID != "" {
		a["aad_device_id"] = string(d.aadID)
	}
	a["hardware_uuid"] = d.hardwareID
	a["public_ip"] = d.publicIP
	a["logged_on_users"] = fmt.Sprintf(`[{"UserName":%q}]`, d.account)
	a["connectivity_type"] = "Streamlined"
	a["device_category"] = "Endpoint"
	a["device_subtype"] = "Workstation"
	a["device_type"] = "Workstation"
	a["os_architecture"] = "64-bit"
	// DeviceInfo maps OSDistribution separately; the pinned sample does not establish a Windows value.
	a["os_platform"] = platform
	a["os_version"] = version
	a["vendor"] = "Example Hardware"
	a["model"] = "Example Workstation"
	a["sensor_health_state"] = health
	// The same Windows cohort is Onboarded in the Defender exposure graph.
	// This sensor state says nothing about the workstation's Entra join.
	a["onboarding_status"] = "Onboarded"
	a["exposure_level"] = "Medium"
	// Registration is only a reference; this model has no enrolment or join facts.
	// Pinned telemetry.SetBool writes known flags as strings.
	a["is_excluded"] = "false"
	a["is_transient"] = "false"
	return record(deviceInfo, fmt.Sprintf("%s: %s %s, health=%s", d.name, platform, version, health), at, a)
}

func (d device) networkInfo(at time.Time) otlp.LogRecord {
	a := d.identity()
	a["mac_address"] = d.mac
	// The pinned tunnel sample does not establish a Windows adapter name or type.
	a["network_adapter_status"] = "Up"
	a["tunnel_type"] = "None"
	if d.addresses != "" {
		a["ip_addresses"] = d.addresses
	}
	// The mapper retains parentheses when the adapter name is absent.
	return record(deviceNetworkInfo, fmt.Sprintf("%s network info: %s ()", d.name, d.mac), at, a)
}

func (d device) network(at time.Time, report float64) otlp.LogRecord {
	const action = "ConnectionRequest"
	a := d.stream(action, report, at, updater, d.account, d.domain, d.sid)
	a["initiating_process_account_upn"] = d.upn
	a["initiating_process_token_elevation"] = "None"
	a["initiating_process_version_info_company_name"] = "Example Software"
	a["local_ip"] = d.localIP
	a["local_ip_type"] = "Private"
	a["local_port"] = float64(49152 + int(at.Unix()&8191))
	a["remote_ip"] = d.remoteIP
	a["remote_ip_type"] = "Public"
	a["remote_port"] = float64(443)
	a["protocol"] = "Tcp"
	// The pinned mapper prints RemoteUrl after the colon, not RemotePort.
	return record(deviceNetwork, fmt.Sprintf("%s %s -> %s: on %s", action, d.localIP, d.remoteIP, d.name), at, a)
}

func (d device) logon(at time.Time, report float64) otlp.LogRecord {
	const action, kind = "LogonSuccess", "Local"
	a := d.stream(action, report, at, logonObserver, "local-service", d.name, d.sensorSID)
	a["initiating_process_token_elevation"] = "None"
	a["account_name"], a["account_domain"], a["account_sid"] = d.account, d.domain, d.sid
	a["logon_type"] = kind
	return record(deviceLogon, fmt.Sprintf("%s %s on %s as %s", action, kind, d.name, d.account), at, a)
}

const scriptComment = "# Fictional workstation inventory observation."

var scriptHash = fmt.Sprintf("%x", sha256.Sum256([]byte(scriptComment)))

func (d device) event(at time.Time, report float64) otlp.LogRecord {
	const action = "ScriptContent"
	a := d.stream(action, report, at, inventoryObserver, d.account, d.domain, d.sid)
	a["initiating_process_logon_id"] = float64(1 + at.Unix()/86400%10000)
	a["initiating_process_version_info_company_name"] = "Example Software"
	a["is_process_remote_session"] = "false"
	a["sha256"] = scriptHash
	a["additional_fields"] = fmt.Sprintf(`{"ScriptContent":%q}`, scriptComment)
	// The comment is payload data, not a command or an executable script.
	return record(deviceEvent, fmt.Sprintf("%s on %s", action, d.name), at, a)
}

type image struct {
	name, md5, sha1, sha256 string
	size, pid               float64
}

func newImage(name string, size, pid float64) image {
	// The digests identify fictional images; these are no authentication
	// primitives, executable bytes, or hashes copied from a capture.
	in := []byte("fictional image " + name)
	return image{name, fmt.Sprintf("%x", md5.Sum(in)), fmt.Sprintf("%x", sha1.Sum(in)), fmt.Sprintf("%x", sha256.Sum256(in)), size, pid}
}

var (
	updater           = newImage("update-observer.exe", 98304, 410)
	logonObserver     = newImage("session-observer.exe", 65536, 250)
	inventoryObserver = newImage("inventory-observer.exe", 131072, 550)
)

func (d device) stream(action string, report float64, at time.Time, process image, account, domain, sid string) map[string]any {
	a := d.identity()
	a["action_type"], a["report_id"] = action, report
	a["initiating_process_account_name"], a["initiating_process_account_domain"], a["initiating_process_account_sid"] = account, domain, sid
	started := at.UTC().Add(-time.Minute)
	a["initiating_process_command_line"] = process.name
	a["initiating_process_creation_time"] = started.Format(time.RFC3339Nano)
	a["initiating_process_file_name"] = process.name
	a["initiating_process_file_size"] = process.size
	a["initiating_process_folder_path"] = `C:\Program Files\Example`
	a["initiating_process_id"] = process.pid
	a["initiating_process_md5"], a["initiating_process_sha1"], a["initiating_process_sha256"] = process.md5, process.sha1, process.sha256
	a["initiating_process_parent_creation_time"] = started.Add(-time.Minute).Format(time.RFC3339Nano)
	a["initiating_process_parent_file_name"] = "services.exe"
	a["initiating_process_parent_id"] = float64(1)
	a["initiating_process_unique_id"] = fixture.HexID(d.id, 32, "process", process.name, started.Format(time.RFC3339Nano))
	a["is_initiating_process_remote_session"] = "false"
	return a
}

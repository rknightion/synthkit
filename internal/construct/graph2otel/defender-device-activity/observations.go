// SPDX-License-Identifier: AGPL-3.0-only

package defenderdeviceactivity

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/fixture/graph2otel/devicefacts"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

const (
	fictionalVendor  = "Fictional Workspace Example"
	fictionalProduct = "Example Workspace"
	// One background workspace refresh per workstation per four hours is a
	// model assumption for routine managed desktop maintenance, not total EDR volume.
	refreshPolls = 16
)

type artifact struct {
	name, path, version, md5, sha1, sha256 string
	size                                   float64
}

func newArtifact(name, version string, size float64) artifact {
	// Hash descriptions, never actual executable bytes or captured hashes.
	data := []byte("fictional workspace artifact\x00" + name + "\x00" + version)
	return artifact{
		name: name, path: `X:\Fictional Workspace Example\` + version + `\` + name, version: version, size: size,
		md5: fmt.Sprintf("%x", md5.Sum(data)), sha1: fmt.Sprintf("%x", sha1.Sum(data)), sha256: fmt.Sprintf("%x", sha256.Sum256(data)),
	}
}

type endpoint struct {
	id, name, domain, group, accountName, sid string
	user                                      common.User
	ordinal                                   int
}

func bindEndpoints(world *common.World, roster []devicefacts.Device) ([]endpoint, error) {
	if len(roster) == 0 {
		return nil, nil
	}
	if world == nil || len(roster) > len(world.Users) || len(roster) > devicefacts.MaxDevices {
		return nil, fmt.Errorf("defender device activity: invalid tenant world or roster size")
	}
	// Validate against the shared recipe, then project only the injected rows.
	// User and site IDs alone cannot prove scope: worlds can share a census seed.
	canonical, err := devicefacts.NewRoster(world, min(devicefacts.MaxDevices, len(world.Users)))
	if err != nil {
		return nil, err
	}
	ordinals := make(map[string]int, len(canonical))
	for i, row := range canonical {
		ordinals[row.UserID] = i
	}
	sites := make(map[string]string, len(world.Sites))
	for _, site := range world.Sites {
		sites[site.ID] = site.Name
	}
	tenantSID := sha256.Sum256([]byte(world.TenantID))
	sidBase := fmt.Sprintf("S-1-5-21-%d-%d-%d-", binary.BigEndian.Uint32(tenantSID[0:4]), binary.BigEndian.Uint32(tenantSID[4:8]), binary.BigEndian.Uint32(tenantSID[8:12]))
	devices := make([]endpoint, 0, len(roster))
	used := make(map[int]bool, len(roster))
	for j, row := range roster {
		i, ok := ordinals[row.UserID]
		if !ok || row.DefenderID != canonical[i].DefenderID || row.Name != canonical[i].Name || row.SiteID != canonical[i].SiteID {
			return nil, fmt.Errorf("defender device activity: roster row %d is not a device from the bound tenant", j)
		}
		if used[i] {
			return nil, fmt.Errorf("defender device activity: duplicate roster row at index %d", j)
		}
		used[i] = true
		if !windowsEndpoint(world.Seed, i) {
			continue
		}
		user := world.Users[i]
		accountName, _, _ := strings.Cut(user.UPN, "@")
		devices = append(devices, endpoint{
			id: string(row.DefenderID), name: row.Name, domain: world.Domain, group: sites[row.SiteID],
			user: user, accountName: accountName, sid: sidBase + strconv.Itoa(1000+2*i), ordinal: i,
		})
	}
	return devices, nil
}

func observe(ctx context.Context, tick *common.Tick, devices []endpoint, end time.Time, slot int64) error {
	// Use a single release throughout the source window, including at New Year.
	issued := time.Date(end.Add(-pollInterval).UTC().Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
	version := strconv.Itoa(issued.Year()) + ".1"
	// Fictional on-disk sizes: small helper images and a smaller plugin.
	manager := newArtifact("fictional-manager.exe", version, 256*1024)
	launcher := newArtifact("fictional-launcher.exe", version, 128*1024)
	reporter := newArtifact("fictional-reporter.exe", version, 192*1024)
	plugin := newArtifact("fictional-view.dll", version, 64*1024)
	signerHash := sha1.Sum([]byte("fictional signer\x00" + version))
	issuerHash := sha1.Sum([]byte("fictional issuer"))
	for _, device := range devices {
		if err := ctx.Err(); err != nil {
			return err
		}
		i := device.ordinal
		// Stagger observations across the source window. On refresh polls, observe
		// the certificate after the activity group; otherwise observe the same
		// signed image already installed on the fictional workstation.
		at := end.Add(-time.Duration(1+i%800) * time.Second)
		if slot%refreshPolls == int64(i%refreshPolls) {
			device.refresh(tick, at, slot, manager, launcher, reporter, plugin)
		}
		attrs := device.identity(at)
		attrs["sha1"] = plugin.sha1
		attrs["signer"], attrs["issuer"] = fictionalVendor+" Signing", fictionalVendor+" Root"
		attrs["signer_hash"], attrs["issuer_hash"] = fmt.Sprintf("%x", signerHash), fmt.Sprintf("%x", issuerHash)
		attrs["signature_type"], attrs["certificate_serial_number"] = "Embedded", fmt.Sprintf("%x", signerHash[:8])
		attrs["certificate_creation_time"], attrs["certificate_expiration_time"] = sourceTime(issued), sourceTime(issued.AddDate(2, 0, 0))
		attrs["crl_distribution_point_urls"] = "[]"
		attrs["is_signed"], attrs["is_trusted"], attrs["is_root_signer_microsoft"] = "true", "true", "false"
		log(tick, certificateEvent, at, attrs, fmt.Sprintf("cert %s on %s (signer=%s)", plugin.sha1, device.name, attrs["signer"]))
	}
	return nil
}

func (d endpoint) identity(at time.Time) map[string]any {
	// Source ReportId is a repeating per-device counter, not a UUID. The
	// device + timestamp + counter tuple distinguishes these observations.
	a := map[string]any{"device_id": d.id, "device_name": d.name, "report_id": float64(at.Unix()%86400 + 1)}
	if d.group != "" {
		a["machine_group"] = d.group
	}
	return a
}

type process struct {
	image   artifact
	created time.Time
	pid     float64
	logonID float64
	parent  *process
}

func (p process) uniqueID() string { return strconv.FormatInt(p.created.Unix(), 10) }

func (d endpoint) refresh(tick *common.Tick, at time.Time, slot int64, manager, launcher, reporter, plugin artifact) {
	// Vary short-lived PIDs independently of the stable process-instance key.
	// The manager was already running when this observed group begins.
	base := float64(4096 + 4*(slot%512))
	session := float64(at.Unix())
	root := process{image: manager, created: at.Add(-10 * time.Second), pid: 1024, logonID: session}
	parent := process{image: launcher, created: at.Add(-5 * time.Second), pid: base, logonID: session, parent: &root}
	child := process{image: reporter, created: at.Add(-4 * time.Second), pid: base + 4, logonID: session, parent: &parent}
	for _, started := range []process{parent, child} {
		a := d.activity(started.created, "ProcessCreated", *started.parent)
		d.account(a, "account_")
		started.image.stamp(a, "")
		started.stamp(a, "process_")
		a["created_process_session_id"], a["logon_id"], a["is_process_remote_session"] = float64(1), session, "false"
		a["initiating_process_signature_status"] = "Valid"
		a["initiating_process_signer_type"] = "OsVendor"
		log(tick, processEvent, started.created, a, fmt.Sprintf("%s created %s on %s", started.parent.image.name, started.image.name, d.name))
	}
	fileTime, imageTime, registryTime := at.Add(-3*time.Second), at.Add(-2*time.Second), at.Add(-time.Second)
	file := d.activity(fileTime, "FileCreated", child)
	plugin.stamp(file, "")
	file["request_account_domain"], file["request_account_name"], file["request_account_sid"] = d.domain, d.accountName, d.sid
	file["request_protocol"], file["additional_fields"] = "Local", `{"FileType":"Unknown"}`
	log(tick, fileEvent, fileTime, file, fmt.Sprintf("FileCreated %s on %s", plugin.name, d.name))

	image := d.activity(imageTime, "ImageLoaded", child)
	plugin.stamp(image, "")
	log(tick, imageEvent, imageTime, image, fmt.Sprintf("%s loaded %s on %s", child.image.name, plugin.name, d.name))

	registry := d.activity(registryTime, "RegistryValueSet", child)
	const key = `HKEY_LOCAL_MACHINE\Software\Fictional Workspace Example\Status`
	registry["registry_key"] = key
	registry["registry_value_name"], registry["previous_registry_value_name"] = "RefreshState", "RefreshState"
	registry["registry_value_type"], registry["registry_value_data"], registry["previous_registry_value_data"] = "String", "Current", "Pending"
	log(tick, registryEvent, registryTime, registry, fmt.Sprintf("RegistryValueSet on %s: %s", d.name, key))
}

func (d endpoint) activity(at time.Time, action string, actor process) map[string]any {
	a := d.identity(at)
	a["action_type"] = action
	d.account(a, "initiating_process_account_")
	actor.image.stamp(a, "initiating_process_")
	actor.stamp(a, "initiating_process_")
	a["initiating_process_logon_id"], a["initiating_process_session_id"] = actor.logonID, float64(1)
	a["is_initiating_process_remote_session"] = "false"
	if actor.parent != nil {
		a["initiating_process_parent_id"] = actor.parent.pid
		a["initiating_process_parent_file_name"] = actor.parent.image.name
		a["initiating_process_parent_creation_time"] = sourceTime(actor.parent.created)
	}
	return a
}

func (d endpoint) account(a map[string]any, prefix string) {
	a[prefix+"name"], a[prefix+"domain"], a[prefix+"sid"] = d.accountName, d.domain, d.sid
	a[prefix+"upn"], a[prefix+"object_id"] = d.user.UPN, d.user.ID
}

func (f artifact) stamp(a map[string]any, prefix string) {
	a[prefix+"file_name"], a[prefix+"folder_path"], a[prefix+"file_size"] = f.name, f.path, f.size
	a[prefix+"md5"], a[prefix+"sha1"], a[prefix+"sha256"] = f.md5, f.sha1, f.sha256
}

func (p process) stamp(a map[string]any, prefix string) {
	a[prefix+"id"], a[prefix+"unique_id"], a[prefix+"creation_time"] = p.pid, p.uniqueID(), sourceTime(p.created)
	// An image name alone is inert metadata. Never include arguments or operators.
	a[prefix+"command_line"], a[prefix+"token_elevation"] = p.image.name, "None"
	a[prefix+"integrity_level"] = "Medium"
	a[prefix+"version_info_company_name"], a[prefix+"version_info_product_name"] = fictionalVendor, fictionalProduct
	a[prefix+"version_info_product_version"] = p.image.version
	a[prefix+"version_info_internal_file_name"], a[prefix+"version_info_original_file_name"] = p.image.name, p.image.name
	a[prefix+"version_info_file_description"] = "Fictional workspace helper"
}

func sourceTime(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }

func log(tick *common.Tick, event string, at time.Time, a map[string]any, body string) {
	tick.Emitter.Log(common.TransportBlob, otlp.LogRecord{EventName: event, Time: at, Severity: otlp.SeverityInfo, Body: body, Attrs: a})
}

// windowsEndpoint is the platform rule of the Intune families: devicefacts
// declares no operating system, so one census-ordinal cohort in five is macOS.
// This Defender projection models the Windows endpoints only.
func windowsEndpoint(seed uint64, ordinal int) bool {
	return (37*ordinal+int(seed%100))%100%5 != 4
}

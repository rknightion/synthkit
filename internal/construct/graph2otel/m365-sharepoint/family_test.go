// SPDX-License-Identifier: AGPL-3.0-only

package m365sharepoint_test

import (
	"maps"
	"testing"
	"time"

	m365sharepoint "github.com/rknightion/synthkit/internal/construct/graph2otel/m365-sharepoint"
	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

func TestStorageReportProjection(t *testing.T) {
	now := time.Date(2026, 12, 9, 3, 17, 0, 0, time.UTC)
	out := newCapture(t)
	m365sharepoint.ProjectStorage(now, out, m365sharepoint.StorageSnapshot{
		SharePointUsed: new(317.0), // Independent tenant report, not the sum of detail rows.
		SharePoint: []m365sharepoint.DriveRow{
			{SiteID: "site-a", SiteURL: "https://storage.example.org/sites/a", RootWebTemplate: "Group", LastActivityDate: "2026-12-07", UsedBytes: 75, AllocatedBytes: 100, FileCount: 4, ActiveFileCount: new(0.0)},
			{SiteID: "site-b", UsedBytes: 180, AllocatedBytes: 200},
		},
		OneDrive: []m365sharepoint.DriveRow{
			{UsedBytes: 4, IsDeleted: true},
			{OwnerDisplayName: "Example Reader", OwnerPrincipalName: "reader@example.org", UsedBytes: 120, AllocatedBytes: 100, RootWebTemplate: "ignored"},
			{UsedBytes: 74, AllocatedBytes: 100},
		},
		NamesConcealed: true,
	})
	if len(out.metrics) != 3 || len(out.logs) != 5 {
		t.Fatalf("expected 3 storage gauges and 5 detail twins, got %d gauges and %d twins", len(out.metrics), len(out.logs))
	}
	out.gauge(t, now, "m365.storage.used_bytes", "By", map[string]float64{"sharepoint": 317})
	out.gauge(t, now, "m365.storage.total_bytes", "By", map[string]float64{"sharepoint": 200, "onedrive": 200})
	out.gauge(t, now, "m365.storage.drives.total", "{drive}", map[string]float64{
		"sharepoint/normal": 0, "sharepoint/nearing": 1, "sharepoint/critical": 1, "sharepoint/exceeded": 0, "sharepoint/unknown": 0,
		"onedrive/normal": 1, "onedrive/nearing": 0, "onedrive/critical": 0, "onedrive/exceeded": 1, "onedrive/unknown": 1,
	})
	for i, r := range out.logs {
		if r.EventName != "m365.drive_storage" || !r.Time.IsZero() || r.Attrs["names_concealed"] != "true" {
			t.Fatalf("not a collection-only drive row: %+v", r)
		}
		want := [...]otlp.Severity{otlp.SeverityInfo, otlp.SeverityWarn, otlp.SeverityInfo, otlp.SeverityError, otlp.SeverityInfo}[i]
		if r.Severity != want {
			t.Errorf("row %d severity = %v, want %v", i, r.Severity, want)
		}
	}
	if got := out.logs[0].Attrs; got["last_activity_date"] != "2026-12-07" || got["active_file_count"] != 0.0 || got["storage_remaining_bytes"] != 25.0 || got["root_web_template"] != "Group" {
		t.Errorf("lost source detail: %v", got)
	}
	if got := out.logs[2].Attrs; !maps.Equal(got, map[string]any{
		"drive_type": "onedrive", "quota_state": "unknown", "storage_used_bytes": 4.0, "storage_allocated_bytes": 0.0,
		"file_count": 0.0, "names_concealed": "true", "is_deleted": "true",
	}) {
		t.Errorf("missing owner/unknown allocation was filled in, or numeric zero lost: %v", got)
	}
	if got := out.logs[3].Attrs; got["owner_principal_name"] != "reader@example.org" || got["owner_display_name"] != "Example Reader" || got["storage_remaining_bytes"] != 0.0 || got["root_web_template"] != nil {
		t.Errorf("incorrect OneDrive detail: %v", got)
	}
}

func TestUnknownAllocationAndMeasuredZero(t *testing.T) {
	out := newCapture(t)
	now := time.Unix(6000, 0)
	m365sharepoint.ProjectStorage(now, out, m365sharepoint.StorageSnapshot{
		OneDriveUsed: new(0.0), OneDrive: []m365sharepoint.DriveRow{{UsedBytes: 2}},
	})
	out.gauge(t, now, "m365.storage.used_bytes", "By", map[string]float64{"onedrive": 0})
	if _, ok := out.metrics["m365.storage.total_bytes"]; ok || len(out.logs) != 1 || out.logs[0].Attrs["storage_remaining_bytes"] != nil {
		t.Fatalf("unknown allocation produced a quota or remaining bytes: %+v", out)
	}
}

func TestSharingSettingsProjection(t *testing.T) {
	now := time.Unix(9000, 0)
	for _, snapshot := range []m365sharepoint.SettingsSnapshot{
		{SharingCapability: "externalUserSharingOnly", DomainRestrictionMode: "allowList", AllowedDomains: []string{"a.example.net", "b.example.net"}, RestrictSync: true, IdleSignout: true, PersonalStorageMB: 1024, SiteStorageMB: 2048, RetentionDays: 90},
		{SharingCapability: "externalUserSharingOnly", DomainRestrictionMode: "blockList", BlockedDomains: []string{"retired.example.net"}, LegacyAuth: true, ExternalResharing: true},
	} {
		out := newCapture(t)
		m365sharepoint.ProjectSettings(now, out, snapshot)
		if len(out.metrics) != 10 || len(out.logs) != 1 {
			t.Fatalf("settings output = %d gauges and %d twin logs", len(out.metrics), len(out.logs))
		}
		row := out.logs[0]
		if row.EventName != "m365.sharepoint_settings" || !row.Time.IsZero() || row.Attrs["sharing_domain_restriction_mode"] != snapshot.DomainRestrictionMode {
			t.Fatalf("not a collection-only settings snapshot: %+v", row)
		}
		if snapshot.LegacyAuth {
			if row.Severity != otlp.SeverityWarn || row.Attrs["legacy_auth_enabled"] != "true" || row.Attrs["sharing_blocked_domains"] != "retired.example.net" || row.Attrs["sharing_allowed_domains"] != nil {
				t.Errorf("blocked posture: %+v", row)
			}
		} else if row.Severity != otlp.SeverityInfo || row.Attrs["legacy_auth_enabled"] != "false" || row.Attrs["sharing_allowed_domains"] != "a.example.net,b.example.net" || row.Attrs["sharing_blocked_domains"] != nil {
			t.Errorf("allowed posture: %+v", row)
		}
		out.gauge(t, now, "m365.sharepoint.sharing_allowed_domains", "{domain}", map[string]float64{"": float64(len(snapshot.AllowedDomains))})
		out.gauge(t, now, "m365.sharepoint.sharing_blocked_domains", "{domain}", map[string]float64{"": float64(len(snapshot.BlockedDomains))})
		out.gauge(t, now, "m365.sharepoint.personal_site_storage_limit_mb", "MB", map[string]float64{"": snapshot.PersonalStorageMB})
		out.gauge(t, now, "m365.sharepoint.site_storage_limit_mb", "MB", map[string]float64{"": snapshot.SiteStorageMB})
		out.gauge(t, now, "m365.sharepoint.deleted_user_retention_days", "d", map[string]float64{"": snapshot.RetentionDays})
	}
}

type capture struct {
	t       *testing.T
	logs    []otlp.LogRecord
	metrics map[string]otlp.Metric
}

func newCapture(t *testing.T) *capture { return &capture{t: t, metrics: make(map[string]otlp.Metric)} }

func (c *capture) Log(transport common.Transport, r otlp.LogRecord) {
	if transport != common.TransportGraph {
		c.t.Fatalf("wrong transport %q for %q", transport, r.EventName)
	}
	c.logs = append(c.logs, r)
}
func (c *capture) Metric(m otlp.Metric) {
	if _, duplicate := c.metrics[m.Name]; duplicate {
		c.t.Fatalf("duplicate gauge frame %s", m.Name)
	}
	c.metrics[m.Name] = m
}
func (c *capture) CollectorInterval(common.Collector) { c.t.Fatal("unexpected interval") }
func (c *capture) StartupLog(otlp.LogRecord)          { c.t.Fatal("unexpected startup record") }
func (c *capture) ProcessMetric(otlp.Metric)          { c.t.Fatal("unexpected process metric") }
func (c *capture) SeriesTotal()                       { c.t.Fatal("unexpected process series total") }

func (c *capture) gauge(t *testing.T, now time.Time, name, unit string, want map[string]float64) {
	t.Helper()
	m := c.metrics[name]
	if m.Name != name || m.Unit != unit || m.Kind != otlp.MetricGauge || m.Monotonic || len(m.Numbers) != len(want) {
		t.Fatalf("wrong gauge %s: %+v", name, m)
	}
	for _, p := range m.Numbers {
		var key string
		var dims int
		if drive, ok := p.Attrs["drive_type"].(string); ok {
			key, dims = drive, 1
		}
		if state, ok := p.Attrs["quota_state"].(string); ok {
			key, dims = key+"/"+state, dims+1
		}
		if value, ok := want[key]; !ok || p.Value != value || len(p.Attrs) != dims || p.Time != now || !p.Start.IsZero() {
			t.Errorf("unexpected %s point %+v, want %v", name, p, want)
		}
		delete(want, key)
	}
}

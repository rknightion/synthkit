// SPDX-License-Identifier: AGPL-3.0-only

package intuneanalytics

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	common "github.com/rknightion/synthkit/internal/fixture/graph2otel"
	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// Native descriptors and projections follow graph2otel at 752c2ae:
// internal/collectors/intune/endpointanalytics/endpointanalytics.go.
const metricPrefix = "intune.uxa."

const (
	deviceScore   = "device_score"
	bootTime      = "boot_time_ms"
	loginTime     = "login_time_ms"
	batteryScore  = "battery_health_score"
	resourceScore = "resource_performance_score"
)

var scoreBounds = []float64{10, 20, 30, 40, 50, 60, 70, 80, 90, 100}
var timeBounds = []float64{5000, 10000, 15000, 20000, 30000, 45000, 60000, 90000, 120000, 180000, 300000}

var scoreCategories = [...]struct{ name, attr string }{
	{"endpoint_analytics", "endpoint_analytics_score"},
	{"startup_performance", "startup_performance_score"},
	{"app_reliability", "app_reliability_score"},
	{"work_from_anywhere", "work_from_anywhere_score"},
	{"battery_health", "battery_health_score"},
	{"mean_resource_spike_time", "mean_resource_spike_time_score"},
}

type health int

const (
	insufficient health = iota
	attention
	meeting
)

func assessedHealth(score int) health {
	if score < 75 {
		return attention
	}
	return meeting
}

func (h health) bucket() string {
	return [...]string{"insufficient_data", "needs_attention", "meeting_goals"}[h]
}

func (h health) raw() string {
	return [...]string{"insufficientData", "needsAttention", "meetingGoals"}[h]
}

type healthCounts [3]int

func (c healthCounts) points() []otlp.NumberPoint {
	var points []otlp.NumberPoint
	for i, n := range c {
		if n > 0 {
			points = append(points, gaugePoint(n, attrs{"health_state": health(i).bucket()}))
		}
	}
	return points
}

type attrs = map[string]any

func gaugePoint(n int, a attrs) otlp.NumberPoint {
	return otlp.NumberPoint{Value: float64(n), Attrs: a}
}

func gauge(t *common.Tick, name, unit string, points ...otlp.NumberPoint) {
	if len(points) == 0 {
		return
	}
	for i := range points {
		points[i].Time = t.Now
	}
	t.Emitter.Metric(otlp.Metric{Name: metricPrefix + name, Unit: unit, Kind: otlp.MetricGauge, Numbers: points})
}

func log(t *common.Tick, name, body string, a attrs, sourceTime time.Time, warn bool) {
	severity := otlp.SeverityInfo
	if warn {
		severity = otlp.SeverityWarn
	}
	t.Rows(1)
	t.Emitter.Log(common.TransportGraph, otlp.LogRecord{EventName: "intune." + name, Body: body, Attrs: a, Severity: severity, Time: sourceTime})
}

func (d deviceReport) identity(key string, h health) attrs {
	return attrs{key: d.id, "device_name": d.name, "model": model, "manufacturer": manufacturer, "health_state": h.bucket()}
}

func render(t *common.Tick, r *reportSnapshot, hist *histogramSeries) {
	var overall, battery, resources, appHealth, readiness healthCounts
	var modelScores [len(scoreCategories)]int
	var tenantApps [len(apps)]usage
	var osUsage usage
	var assessed, informational, low, medium, high int
	for _, d := range r.devices {
		var deviceUsage usage
		var crashedApps int
		for i, u := range d.apps {
			tenantApps[i].add(u)
			deviceUsage.add(u)
			if u.crashes > 0 {
				crashedApps++
			}
		}
		if d.assessed {
			deviceUsage.active = 1 // a distinct device, not the sum of app/device pairs
			osUsage.add(deviceUsage)
			appHealth[d.renderAppHealth(t, deviceUsage, crashedApps)]++
		}
		hResource, resource := d.renderResource(t, hist)
		hBattery, bat := d.renderBattery(t, hist)
		hWFA, wfa := d.renderReadiness(t)
		resources[hResource]++
		battery[hBattery]++
		readiness[hWFA]++

		h := insufficient
		a := d.identity("id", h)
		if d.assessed {
			assessed++
			totalBootMS := 0
			failed := false
			for _, boot := range d.boots {
				boot.render(t, hist, d.id)
				totalBootMS += boot.bootMS()
				failed = failed || boot.fault != ""
			}
			startupScore := max(0, 100-totalBootMS/len(d.boots)/1000)
			scores := [...]int{(startupScore + deviceUsage.score() + wfa + bat + resource) / 5,
				startupScore, deviceUsage.score(), wfa, bat, resource}
			h = assessedHealth(scores[0])
			a["health_state"] = h.bucket()
			for i, category := range scoreCategories {
				value := scores[i]
				a[category.attr] = strconv.Itoa(value)
				modelScores[i] += value
				hist.observe(t.Now, deviceScore, category.name, value)
			}
			// One synthetic anomaly per affected device, assigned to its most
			// actionable cause. Routine devices need not create anomalies.
			switch {
			case failed:
				high++
			case hResource == attention || deviceUsage.failures() > 1:
				medium++
			case hBattery == attention:
				low++
			case deviceUsage.failures() == 1:
				informational++
			}
			const process = "FictionalWorkspaceAgent"
			log(t, "device_startup_process", fmt.Sprintf("startup process %s: impact=%dms", process, d.processImpact),
				attrs{"device_id": d.id, "process_name": process, "product_name": "Fictional Workspace Agent", "publisher": publisher,
					"startup_impact_ms": strconv.Itoa(d.processImpact)}, time.Time{}, false)
		}
		overall[h]++
		log(t, "device_endpoint_analytics", fmt.Sprintf("endpoint analytics for %s: health=%s", d.name, h.raw()), a, time.Time{}, false)
	}

	gauge(t, "device_count", "{device}", overall.points()...)
	gauge(t, "battery_health.device_count", "{device}", battery.points()...)
	gauge(t, "resource_performance.device_count", "{device}", resources.points()...)
	gauge(t, "app_health.device_count", "{device}", appHealth.points()...)
	var readinessPoints []otlp.NumberPoint
	for _, p := range readiness.points() {
		eligibility := "upgraded"
		if p.Attrs["health_state"] == insufficient.bucket() {
			eligibility = "unknown"
		}
		p.Attrs["upgrade_eligibility"] = eligibility
		readinessPoints = append(readinessPoints, p)
	}
	gauge(t, "work_from_anywhere.device_count", "{device}", readinessPoints...)
	if n := len(r.devices); n > 0 {
		t.Rows(1) // Model rollup.
		state := insufficient
		if assessed > 0 {
			state = assessedHealth(modelScores[0] / assessed)
			var points []otlp.NumberPoint
			for i, category := range scoreCategories {
				points = append(points, otlp.NumberPoint{Value: float64(modelScores[i]) / float64(assessed),
					Attrs: attrs{"model": model, "manufacturer": manufacturer, "health_state": state.bucket(), "category": category.name}})
			}
			gauge(t, "model_score", "{score}", points...)
		}
		gauge(t, "model_device_count", "{device}", gaugePoint(n, attrs{"model": model, "manufacturer": manufacturer, "health_state": state.bucket()}))
	}
	if osUsage.active > 0 {
		t.Rows(1) // OS rollup.
		osAttrs := attrs{"os_version": osVersion}
		gauge(t, "app_health.active_device_count", "{device}", gaugePoint(osUsage.active, osAttrs))
		gauge(t, "app_health.os_version_score", "{score}", gaugePoint(osUsage.score(), attrs{"os_version": osVersion, "health_state": "other"})) // Upstream maps app status TBD to other.
		if n := osUsage.failures(); n > 0 {
			gauge(t, "app_health.mean_time_to_failure_minutes", "min", gaugePoint(osUsage.minutes/n, osAttrs))
		}
	}
	var crashPoints []otlp.NumberPoint
	for i, app := range apps {
		u := tenantApps[i]
		if u.active == 0 {
			continue
		}
		a := attrs{"app_name": app.exe, "app_display_name": app.display, "publisher": publisher,
			"health_state": "other", "active_device_count": strconv.Itoa(u.active), "app_usage_duration": strconv.Itoa(u.minutes), "app_health_score": strconv.Itoa(u.score())}
		u.reliabilityAttrs(a)
		log(t, "app_health", fmt.Sprintf("app health for %s: crashes=%d hangs=%d devices=%d", app.exe, u.crashes, u.hangs, u.active), a, time.Time{}, u.failures() > 0)
		crashPoints = append(crashPoints, gaugePoint(u.crashes, attrs{"app_name": strings.ToLower(app.exe)}))
	}
	gauge(t, "app_crash_count", "{crash}", crashPoints...)
	// The configured baseline and four anomaly buckets exist even with no enrolled devices.
	t.Rows(2) // One baseline and one anomaly severity overview.
	gauge(t, "baseline_score", "{score}", gaugePoint(76, attrs{"baseline_name": "Commercial median", "is_built_in": "true"}))
	gauge(t, "anomaly_count", "{anomaly}", gaugePoint(low, attrs{"anomaly_severity": "low"}),
		gaugePoint(medium, attrs{"anomaly_severity": "medium"}), gaugePoint(high, attrs{"anomaly_severity": "high"}),
		gaugePoint(informational, attrs{"anomaly_severity": "informational"}))
	hist.emit(t)
}

func (u usage) reliabilityAttrs(a attrs) {
	a["app_crash_count"] = strconv.Itoa(u.crashes)
	a["app_hang_count"] = strconv.Itoa(u.hangs)
	if n := u.failures(); n > 0 {
		a["mean_time_to_failure_minutes"] = strconv.Itoa(u.minutes / n)
	}
}

func (d deviceReport) renderAppHealth(t *common.Tick, u usage, crashedApps int) health {
	h := assessedHealth(u.score())
	a := d.identity("device_id", h)
	u.reliabilityAttrs(a)
	a["crashed_app_count"] = strconv.Itoa(crashedApps)
	a["device_app_health_score"] = strconv.Itoa(u.score())
	log(t, "device_app_health", fmt.Sprintf("app health for %s: crashes=%d hangs=%d", d.name, u.crashes, u.hangs), a, time.Time{}, u.failures() > 0)
	return h
}

func (d deviceReport) renderResource(t *common.Tick, hist *histogramSeries) (health, int) {
	const cpuThreshold, ramThreshold = 15, 30 // illustrative tenant thresholds; percent, not fractions
	cpuScore, ramScore := 100-d.cpu*2, 100-d.ram
	score := (cpuScore + ramScore) / 2
	h := insufficient
	if d.assessed {
		h = meeting
		if d.cpu > cpuThreshold || d.ram > ramThreshold {
			h = attention
		}
		hist.observe(t.Now, resourceScore, h.bucket(), score)
	}
	a := d.identity("device_id", h)
	a["machine_type"], a["disk_type"] = "unknown", "unknown"
	a["cpu_spike_time_percentage_threshold"] = strconv.Itoa(cpuThreshold)
	a["ram_spike_time_percentage_threshold"] = strconv.Itoa(ramThreshold)
	if d.assessed {
		a["cpu_spike_time_percentage"], a["ram_spike_time_percentage"] = strconv.Itoa(d.cpu), strconv.Itoa(d.ram)
		a["cpu_spike_time_score"], a["ram_spike_time_score"] = strconv.Itoa(cpuScore), strconv.Itoa(ramScore)
		a["average_spike_time_score"], a["resource_performance_score"] = strconv.Itoa(score), strconv.Itoa(score)
		a["cpu_display_name"], a["cpu_clock_speed_mhz"], a["total_ram_mb"], a["processor_core_count"] = "Fictional Laptop CPU", "2600", "16384", "8"
	}
	log(t, "device_resource_performance", fmt.Sprintf("resource performance for %s: health=%s", d.name, h.raw()), a, time.Time{}, h != meeting)
	return h, score
}

func (d deviceReport) renderBattery(t *common.Tick, hist *histogramSeries) (health, int) {
	score := d.capacity
	h := insufficient
	if d.assessed {
		h = assessedHealth(score)
		hist.observe(t.Now, batteryScore, h.bucket(), score)
	}
	a := d.identity("device_id", h)
	if d.assessed {
		a["battery_count"], a["battery_ids"] = "1", d.serial+"-PACK"
		a["battery_health_score"], a["max_capacity_percentage"] = strconv.Itoa(score), strconv.Itoa(d.capacity)
		a["estimated_runtime_minutes"] = strconv.Itoa(d.capacity * 5)
		a["battery_age_days"], a["full_battery_drain_count"] = strconv.Itoa(d.batteryAge), strconv.Itoa(d.drains)
	}
	log(t, "device_battery_health", fmt.Sprintf("battery health for %s: health=%s", d.name, h.raw()), a, time.Time{}, h != meeting)
	return h, score
}

func (d deviceReport) renderReadiness(t *common.Tick) (health, int) {
	const score = 97 // managed Windows 11 laptop: upgraded, with no failed checks
	h, eligibility := insufficient, "unknown"
	if d.assessed {
		h, eligibility = meeting, "upgraded"
	}
	a := d.identity("id", h)
	a["serial_number"], a["ownership"], a["os"], a["os_version"] = d.serial, "Corporate", "Windows", osVersion
	a["upgrade_eligibility"] = eligibility
	if d.assessed {
		a["work_from_anywhere_score"], a["windows_score"] = strconv.Itoa(score), "100"
		a["cloud_management_score"], a["cloud_identity_score"], a["cloud_provisioning_score"] = "100", "100", "88"
	}
	log(t, "device_work_from_anywhere", fmt.Sprintf("windows 11 upgrade readiness for %s: %s", d.name, eligibility), a, time.Time{}, false)
	return h, score
}

func (s startup) render(t *common.Tick, hist *histogramSeries, id string) {
	boot := s.bootMS()
	hist.observe(t.Now, bootTime, s.category, boot)
	a := attrs{"device_id": id, "os_version": osVersion, "restart_category": s.category, "restart_stop_code": s.stopCode,
		"is_first_login": "false", "is_feature_update": strconv.FormatBool(s.updateBoot > 0),
		"core_boot_time_ms": strconv.Itoa(s.coreBoot), "group_policy_boot_time_ms": strconv.Itoa(s.policyBoot),
		"feature_update_boot_time_ms": strconv.Itoa(s.updateBoot), "total_boot_time_ms": strconv.Itoa(boot)}
	if s.fault != "" {
		a["restart_fault_bucket"] = s.fault
	}
	if s.loginMeasured {
		login := s.loginMS()
		hist.observe(t.Now, loginTime, s.category, login)
		a["core_login_time_ms"], a["group_policy_login_time_ms"] = strconv.Itoa(s.coreLogin), strconv.Itoa(s.policyLogin)
		a["responsive_desktop_time_ms"], a["total_login_time_ms"] = strconv.Itoa(s.desktop), strconv.Itoa(login)
	}
	log(t, "device_startup", fmt.Sprintf("device startup: category=%s total_boot=%dms", s.raw, boot), a, s.at, s.fault != "")
}

type histogramKey struct{ name, label string }
type histogramSeries map[histogramKey]*otlp.HistogramPoint

func (k histogramKey) contract() (unit, key string, bounds []float64) {
	switch k.name {
	case bootTime, loginTime:
		return "ms", "restart_category", timeBounds
	case deviceScore:
		return "{score}", "category", scoreBounds
	default:
		return "{score}", "health_state", scoreBounds
	}
}

func (h *histogramSeries) observe(now time.Time, name, label string, value int) {
	if *h == nil {
		*h = make(histogramSeries)
	}
	k := histogramKey{name, label}
	p := (*h)[k]
	v := float64(value)
	if p == nil {
		_, attr, bounds := k.contract()
		p = &otlp.HistogramPoint{Attrs: attrs{attr: label}, Start: now, Bounds: bounds,
			BucketCounts: make([]uint64, len(bounds)+1), Min: v, Max: v, HasMinMax: true}
		(*h)[k] = p
	}
	i, _ := slices.BinarySearch(p.Bounds, v)
	p.Time = now // Last actual observation. The reader retimes its own copy.
	p.BucketCounts[i]++
	p.Count++
	p.Sum += v
	p.Min, p.Max = min(p.Min, v), max(p.Max, v)
}

func (h histogramSeries) emit(t *common.Tick) {
	for _, name := range []string{deviceScore, bootTime, loginTime, batteryScore, resourceScore} {
		unit, _, _ := (histogramKey{name: name}).contract()
		m := otlp.Metric{Name: metricPrefix + name, Unit: unit, Kind: otlp.MetricHistogram, Temporality: otlp.TemporalityCumulative}
		var observed []bool
		keys := slices.SortedFunc(maps.Keys(h), func(a, b histogramKey) int { return strings.Compare(a.label, b.label) })
		for _, k := range keys {
			if k.name == name {
				p := *h[k]
				observed = append(observed, p.Time.Equal(t.Now))
				p.Time = t.Now
				p.BucketCounts = slices.Clone(p.BucketCounts)
				m.Histograms = append(m.Histograms, p)
			}
		}
		if len(m.Histograms) > 0 {
			t.EmitCumulative(m, observed)
		}
	}
}

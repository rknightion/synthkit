// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

type signalSpec struct {
	name, domain, unit, kind, family string
	keys, packages                   []string
}

type catalogue struct{ metrics, logs, prom map[string]signalSpec }

type signalFields struct {
	Domain   string   `json:"domain"`
	AttrKeys []string `json:"attr_keys"`
	Packages []string `json:"packages"`
}

type metricJSON struct {
	signalFields
	Name           string `json:"name"`
	PrometheusName string `json:"prometheus_name"`
	Unit           string `json:"unit"`
	Kind           string `json:"kind"`
	Description    string `json:"description"`
	Additive       bool   `json:"additive"`
}

type eventJSON struct {
	signalFields
	EventName string `json:"event_name"`
}

var promName = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*$`)

func readCatalogue(data []byte) (catalogue, error) {
	var raw struct {
		PackageCount int          `json:"package_count"`
		Domains      []string     `json:"domains"`
		Metrics      []metricJSON `json:"metrics"`
		Logs         []eventJSON  `json:"logs"`
	}
	if _, err := strictJSON(data); err != nil {
		return catalogue{}, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&raw); err != nil {
		return catalogue{}, err
	}
	if raw.PackageCount <= 0 || len(raw.Metrics) == 0 || len(raw.Logs) == 0 || !distinct(raw.Domains) || len(raw.Domains) == 0 {
		return catalogue{}, fmt.Errorf("catalogue is missing packages, metrics, events or valid domains")
	}
	domains := map[string]bool{}
	for _, domain := range raw.Domains {
		domains[domain] = true
	}
	owners, err := packageOwners()
	if err != nil {
		return catalogue{}, err
	}
	usedPackages := map[string]bool{}
	read := func(name, kind, unit string, f signalFields, into map[string]signalSpec) (signalSpec, error) {
		var s signalSpec
		prefix, rest, ok := strings.Cut(name, ".")
		domainPrefix := prefix
		if strings.HasPrefix(name, "io.m7kni.exporter.") {
			domainPrefix = "graph2otel"
		}
		if !ok || rest == "" || domainPrefix != f.Domain || !domains[domainPrefix] || into[name].name != "" ||
			f.AttrKeys == nil || !distinct(f.AttrKeys) || len(f.Packages) == 0 || !distinct(f.Packages) {
			return s, fmt.Errorf("catalogue %s %q: invalid name, domain, attribute keys or emitting packages", kind, name)
		}
		s = signalSpec{name: name, domain: f.Domain, unit: unit, kind: kind, keys: f.AttrKeys, packages: f.Packages}
		s.family, err = owner(s, owners)
		if err != nil {
			return s, fmt.Errorf("catalogue %s %s: %w", kind, name, err)
		}
		into[name] = s
		for _, p := range f.Packages {
			usedPackages[p] = true
		}
		return s, nil
	}
	out := catalogue{metrics: map[string]signalSpec{}, logs: map[string]signalSpec{}, prom: map[string]signalSpec{}}
	for _, m := range raw.Metrics {
		if !promName.MatchString(m.PrometheusName) || m.Unit == "" || (m.Kind != "gauge" && m.Kind != "sum" && m.Kind != "histogram") {
			return catalogue{}, fmt.Errorf("catalogue metric %s: invalid translated name, unit or kind", m.Name)
		}
		s, err := read(m.Name, m.Kind, m.Unit, m.signalFields, out.metrics)
		if err != nil {
			return catalogue{}, err
		}
		suffixes := []string{""}
		if m.Kind == "histogram" {
			if graphActivityExponential(m.Name) {
				suffixes = []string{"", "_bucket", "_count", "_sum"}
			} else {
				suffixes = []string{"_bucket", "_count", "_sum"}
			}
		}
		for _, suffix := range suffixes {
			name := m.PrometheusName + suffix
			if prior := out.prom[name].name; prior != "" {
				return catalogue{}, fmt.Errorf("catalogue metrics %s and %s both translate to %s", prior, m.Name, name)
			}
			out.prom[name] = s
		}
	}
	for _, l := range raw.Logs {
		if _, err := read(l.EventName, "log", "", l.signalFields, out.logs); err != nil {
			return catalogue{}, err
		}
	}
	if len(usedPackages) != raw.PackageCount || len(owners) != raw.PackageCount {
		return catalogue{}, fmt.Errorf("catalogue counts %d packages, read %d with %d assigned", raw.PackageCount, len(usedPackages), len(owners))
	}
	return out, nil
}

func distinct(items []string) bool {
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if item == "" || seen[item] {
			return false
		}
		seen[item] = true
	}
	return true
}

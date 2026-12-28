// SPDX-License-Identifier: AGPL-3.0-only

package graph2otelcoverage

import (
	"fmt"
	"io/fs"
	"maps"
	"slices"
)

func catalogueRequirements(c catalogue) []requirement {
	out := make([]requirement, 0, len(c.metrics)+len(c.logs))
	for _, name := range slices.Sorted(maps.Keys(c.metrics)) {
		out = append(out, requirement{id: "catalogue/metric/" + name, signal: c.metrics[name]})
	}
	for _, name := range slices.Sorted(maps.Keys(c.logs)) {
		out = append(out, requirement{id: "catalogue/log/" + name, signal: c.logs[name]})
	}
	return out
}

func checkPending(pending fs.FS, reqs []requirement, witness func(requirement) (bool, error)) []error {
	known := make(map[string]requirement, len(reqs))
	for _, r := range reqs {
		if _, ok := known[r.id]; ok {
			return []error{fmt.Errorf("duplicate requirement %s", r.id)}
		}
		if _, ok := familyPackages[r.signal.family]; !ok {
			return []error{fmt.Errorf("%s has no known owning family", r.id)}
		}
		known[r.id] = r
	}
	files, err := fs.ReadDir(pending, ".")
	if err != nil {
		return []error{err}
	}
	validFiles := map[string]bool{}
	for f := range familyPackages {
		validFiles[f+".json"] = true
	}
	for _, file := range files {
		if !validFiles[file.Name()] || !file.Type().IsRegular() {
			return []error{fmt.Errorf("unexpected family pending file %s", file.Name())}
		}
	}
	listed := map[string]bool{}
	for _, family := range slices.Sorted(maps.Keys(familyPackages)) {
		name := family + ".json"
		ids, err := decodePending(pending, name)
		if err != nil {
			return []error{fmt.Errorf("%s: %w", name, err)}
		}
		if ids == nil || !distinct(ids) || !slices.IsSorted(ids) {
			return []error{fmt.Errorf("%s: expected a sorted JSON array of distinct requirement IDs", name)}
		}
		for _, id := range ids {
			r, ok := known[id]
			if !ok {
				return []error{fmt.Errorf("%s: unknown requirement %s", name, id)}
			}
			if r.signal.family != family {
				return []error{fmt.Errorf("%s: %s belongs to %s", name, id, r.signal.family)}
			}
			listed[id] = true
		}
	}
	if witness == nil {
		return []error{fmt.Errorf("cannot apply pending ratchet without a witness")}
	}
	var problems []error
	for _, r := range reqs {
		covered, err := witness(r)
		label := r.id
		if r.title != "" {
			label += " (" + r.title + ")"
		}
		switch {
		case err != nil:
			problems = append(problems, fmt.Errorf("%s: %w", label, err))
		case r.explained && listed[r.id]:
			problems = append(problems, fmt.Errorf("%s: pending and explained", label))
		case r.explained && covered:
			problems = append(problems, fmt.Errorf("%s: covered but still explained", label))
		case covered && listed[r.id]:
			problems = append(problems, fmt.Errorf("%s: covered but still listed in %s.json", label, r.signal.family))
		case !covered && !listed[r.id] && !r.explained:
			problems = append(problems, fmt.Errorf("%s: uncovered and not pending in %s.json", label, r.signal.family))
		}
	}
	return problems
}

type metricSample struct {
	unit, kind string
	keys       []string
}
type logSample struct {
	domain string
	keys   []string
}
type inventory struct {
	metrics map[string][]metricSample
	logs    map[string][]logSample
}

func (i inventory) catalogueWitness(r requirement) (bool, error) {
	if r.expr != nil {
		return false, fmt.Errorf("catalogue inventory cannot evaluate a dashboard query")
	}
	s := r.signal
	keys := map[string]bool{}
	if s.kind == "log" {
		rows := i.logs[s.name]
		if len(rows) == 0 {
			return false, nil
		}
		for _, row := range rows {
			if row.domain != s.domain {
				return false, fmt.Errorf("wrong resource domain: got %q, want %q", row.domain, s.domain)
			}
			for _, k := range row.keys {
				keys[k] = true
			}
		}
	} else {
		rows := i.metrics[s.name]
		if len(rows) == 0 {
			return false, nil
		}
		wantKind := s.kind
		if wantKind == "histogram" && graphActivityExponential(s.name) {
			wantKind = exponentialHistogramKind
		}
		for _, row := range rows {
			if row.unit != s.unit || row.kind != wantKind {
				return false, fmt.Errorf("wrong unit or kind: got %q/%s, want %q/%s", row.unit, row.kind, s.unit, wantKind)
			}
			for _, k := range row.keys {
				keys[k] = true
			}
		}
	}
	// The upstream catalogue's attribute keys are a union by instrument or event, not a
	// list of mandatory fields on each record. This union must never be used for a query.
	var missingOptional bool
	for _, k := range s.keys {
		if keys[k] {
			continue
		}
		// At 752c2ae, teamsusage omits an empty Deleted Date and servicehealth
		// adds the original length only when a post exceeds the body cap. These
		// exact catalogue obligations stay pending, not covered, until emitted.
		if s.kind == "log" && (s.name == "m365.teams_device_usage" && k == "deleted_date" ||
			s.name == "m365.service_health_post" && k == "description_original_length" ||
			slices.Contains(officeCatalogueGaps[s.name], k) ||
			slices.Contains(voiceCatalogueGaps[s.name], k) ||
			slices.Contains(deviceCatalogueGaps[s.name], k) ||
			slices.Contains(entraCatalogueGaps[s.name], k)) {
			missingOptional = true
			continue
		}
		return false, fmt.Errorf("missing attribute %s", k)
	}
	return !missingOptional, nil
}

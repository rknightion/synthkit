// SPDX-License-Identifier: AGPL-3.0-only

package pyroscope

import pprofpb "github.com/rknightion/synthkit/internal/pyroscope/pprofpb"

// MaxSpanProfileIDs limits the number of span IDs selected per tick to bound the pprof string table.
const MaxSpanProfileIDs = 20

// SeriesLabel is a label on an SDK-push profile series.
type SeriesLabel struct{ Name, Value string }

// SDKModes returns the active profile failure modes for the caller's scope.
// The caller supplies an evaluator bound to the tick time and scope.
func SDKModes(evaluate func(mode string) float64) map[string]float64 {
	modes := map[string]float64{}
	for _, mode := range [...]string{"cpu_hotspot", "memory_leak", "lock_contention", "goroutine_leak"} {
		if intensity := evaluate(mode); intensity > 0 {
			modes[mode] = intensity
		}
	}
	return modes
}

// BuildSDK builds the profile and runtime labels for one SDK-push series.
// The scoped writer adds blueprint identity separately (see signals/profiles.md).
func (b *Builder) BuildSDK(pt ProfileType, load Load, spanIDs []string, env, version string) ([]SeriesLabel, *pprofpb.Profile) {
	labels := []SeriesLabel{
		{Name: "__name__", Value: pt.Name},
		{Name: "__profile_type__", Value: pt.Selector()},
		{Name: "service_name", Value: b.service},
	}
	if b.runtime == "python" {
		labels = append(labels, SeriesLabel{Name: "language", Value: "python"})
	}
	if env != "" {
		labels = append(labels, SeriesLabel{Name: "env", Value: env})
	}
	if b.runtime == "go" {
		labels = append(labels, SeriesLabel{Name: "version", Value: version}, SeriesLabel{Name: "pyroscope_spy", Value: "gospy"})
	}

	// Go's pprof goroutine labels are captured only by process_cpu.
	if len(spanIDs) > 0 && pt.Name == "process_cpu" {
		return labels, b.BuildWithSpans(pt, load, spanIDs)
	}
	return labels, b.Build(pt, load)
}

// SPDX-License-Identifier: AGPL-3.0-only

package pyroscope

import (
	"maps"
	"slices"
	"testing"
)

func TestBuildSDKLabels(t *testing.T) {
	// Runtime label order is preserved when the workloads pass the series to the sink.
	for _, tt := range []struct {
		runtime string
		env     string
		extra   []SeriesLabel
	}{
		{
			runtime: "go",
			env:     "staging",
			extra:   []SeriesLabel{{"env", "staging"}, {"version", "2.3.4"}, {"pyroscope_spy", "gospy"}},
		},
		{
			runtime: "python",
			env:     "staging",
			extra:   []SeriesLabel{{"language", "python"}, {"env", "staging"}},
		},
		{
			runtime: "jvm",
			env:     "staging",
			extra:   []SeriesLabel{{"env", "staging"}},
		},
		{runtime: "unknown"},
	} {
		t.Run(tt.runtime, func(t *testing.T) {
			want := []SeriesLabel{
				{"__name__", "process_cpu"},
				{"__profile_type__", "process_cpu:cpu:nanoseconds:cpu:nanoseconds"},
				{"service_name", "fixture-api"},
			}
			want = append(want, tt.extra...)
			b := NewBuilder(tt.runtime, "fixture-api")
			labels, _ := b.BuildSDK(ProcessCPU, Load{Factor: 1, Now: t0}, nil, tt.env, "2.3.4")
			if !slices.Equal(labels, want) {
				t.Errorf("SDK labels = %v, want %v", labels, want)
			}
		})
	}
}

func TestBuildSDKRoutesSpansToCPU(t *testing.T) {
	b := NewBuilder("go", "fixture-api")
	load := Load{Factor: 1, Now: t0}
	const spanID = "0123456789abcdef"
	for _, pt := range []ProfileType{ProcessCPU, ProcessCPUSamples} {
		_, profile := b.BuildSDK(pt, load, []string{spanID}, "", "2.3.4")
		if !someSampleHasStrLabel(profile, "span_id", spanID) {
			t.Errorf("%s missing span_id sample label", pt.Selector())
		}
	}
	_, memory := b.BuildSDK(MemoryAllocSpace, load, []string{spanID}, "", "2.3.4")
	if slices.Contains(memory.StringTable, "span_id") {
		t.Error("memory profile contains a span_id")
	}
	_, cpu := b.BuildSDK(ProcessCPU, load, nil, "", "2.3.4")
	if slices.Contains(cpu.StringTable, "span_id") {
		t.Error("CPU profile built without spans contains a span_id")
	}
}

func TestSDKModes(t *testing.T) {
	intensities := map[string]float64{
		"cpu_hotspot":     0.25,
		"memory_leak":     0.5,
		"lock_contention": 0.75,
		"goroutine_leak":  1,
		"other":           1,
	}
	evaluate := func(mode string) float64 { return intensities[mode] }
	want := map[string]float64{
		"cpu_hotspot":     0.25,
		"memory_leak":     0.5,
		"lock_contention": 0.75,
		"goroutine_leak":  1,
	}
	if got := SDKModes(evaluate); !maps.Equal(got, want) {
		t.Errorf("profile modes = %v, want %v", got, want)
	}
	intensities["memory_leak"] = 0
	intensities["lock_contention"] = -1
	delete(want, "memory_leak")
	delete(want, "lock_contention")
	if got := SDKModes(evaluate); !maps.Equal(got, want) {
		t.Errorf("profile modes with inactive incidents = %v, want %v", got, want)
	}
}

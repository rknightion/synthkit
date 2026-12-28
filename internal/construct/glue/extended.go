// SPDX-License-Identifier: AGPL-3.0-only

package glue

import (
	"math"

	"github.com/rknightion/synthkit/internal/cw"
)

// emitExtended models one observation per window. Values are operator assumptions
// (signals/cw.md, cw-glue). The capture establishes names and dimension keys only.
func (c *Construct) emitExtended(job string, read, heap, occupancy float64, succeeded int) {
	profile := func(typ, group string) map[string]string {
		labels := c.baseLabels(job, typ)
		labels["name"] = "global"
		if group != "" {
			labels["dimension_ObservabilityGroup"] = group
		}
		return labels
	}
	emit := func(base string, labels map[string]string, value float64) {
		cw.EmitStats(c.st, base, labels, cw.StatSet{
			Sum: value, Average: value, Minimum: value, Maximum: value, SampleCount: 1,
		})
	}

	// One executor handles the ALL S3 traffic and heap of the legacy model.
	executor := profile("gauge", "")
	emit("aws_glue_1_jvm_heap_used", executor, heap)
	emit("aws_glue_1_s3_filesystem_read_bytes", executor, read*0.6)
	emit("aws_glue_1_s3_filesystem_write_bytes", executor, read*0.25)
	// U12 establishes Count only. No duration conversion.
	emit("aws_glue_driver_aggregate_jvm_gctime", profile("count", ""), math.Round(read/1e8))

	resources := profile("gauge", "resource_utilization")
	for _, prefix := range []string{"aws_glue_driver_", "aws_glue_all_"} {
		emit(prefix+"disk_available_gb", resources, 36*occupancy)
		emit(prefix+"disk_used_gb", resources, 4*occupancy)
		emit(prefix+"memory_heap_available", resources, max(0, 8e9*occupancy-heap))
		emit(prefix+"memory_heap_used", resources, heap)
		emit(prefix+"memory_non_heap_used", resources, 0.5e9*occupancy)
		emit(prefix+"memory_total_used", resources, heap+0.5e9*occupancy)
	}

	// Model a filter retaining half the records, 100 bytes each, 10 MB per file.
	source := profile("gauge", "resource_utilization")
	source["dimension_Source"] = "ALL"
	emit("aws_glue_driver_bytes_read", source, read)
	emit("aws_glue_driver_files_read", source, math.Ceil(read/1e7))
	emit("aws_glue_driver_records_read", source, math.Round(read/100))
	sink := profile("gauge", "resource_utilization")
	sink["dimension_Sink"] = "ALL"
	emit("aws_glue_driver_bytes_written", sink, read/2)
	emit("aws_glue_driver_files_written", sink, math.Ceil(read/2e7))
	emit("aws_glue_driver_records_written", sink, math.Round(read/200))

	performance := profile("gauge", "job_performance")
	emit("aws_glue_driver_skewness_job", performance, 0.25*occupancy)
	emit("aws_glue_driver_skewness_stage", performance, 0.5*occupancy)
	emit("aws_glue_succeed_all", profile("count", "error"), float64(succeeded))
}

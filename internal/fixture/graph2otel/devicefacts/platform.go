// SPDX-License-Identifier: AGPL-3.0-only

package devicefacts

// CensusCohort is the synthetic endpoint's cohort number in [0, 100).
// Consumers may use the number for their own fixture variation.
type CensusCohort int

// CohortAt uses the zero-based ordinal in the full tenant census, not the
// position in a selected roster. Product IDs are not inputs to this partition.
func CohortAt(seed uint64, ordinal int) CensusCohort {
	return CensusCohort((37*ordinal + int(seed%100)) % 100)
}

// IsWindows distinguishes the fixture's Windows cohort from its macOS cohort.
// Each product projection owns its own wire values.
func (c CensusCohort) IsWindows() bool {
	return c%5 != 4
}

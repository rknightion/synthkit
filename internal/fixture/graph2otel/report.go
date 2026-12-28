// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"fmt"
)

// Each active report streams rows directly into one compressed member.
// No uncompressed table survives the poll. The largest supported tables
// have at most one row per user in the admitted (at most 50,000) census.
type reportArchive struct {
	buf  bytes.Buffer
	zip  *zip.Writer
	csv  *csv.Writer
	rows int
	err  error
}

// ReportRow writes the original ordered selection before projection. Polls
// without an exporter never allocate an archive. Row accounting stays with
// the source, including rows it cannot represent as a complete CSV.
func (t *Tick) ReportRow(columns []string, values ...string) {
	h := t.Polls.Offered()
	if h == nil {
		return
	}
	if h.report == nil {
		r := &reportArchive{}
		h.report = r
		r.zip = zip.NewWriter(&r.buf)
		// Match the single export.csv entry used by graph2otel's
		// internal/exportjob/exportjob_test.go. No clock metadata is added.
		entry, err := r.zip.Create("export.csv")
		if err != nil {
			r.err = err
			return
		}
		r.csv = csv.NewWriter(entry)
		r.err = r.csv.Write(columns)
	}
	r := h.report
	if r.err != nil {
		return
	}
	if len(values) != len(columns) {
		r.err = fmt.Errorf("graph2otel report: %d values for %d columns", len(values), len(columns))
		return
	}
	r.err = r.csv.Write(values)
	r.rows++
}

// ReportZIP finalises an in-memory download once. Partial reports, empty
// polls and collectors without a complete selection have no measured size.
func (h *Handoff) ReportZIP() ([]byte, error) {
	r := h.report
	if r == nil {
		return nil, nil
	}
	h.report = nil
	if r.err != nil {
		return nil, r.err
	}
	r.csv.Flush()
	if err := r.csv.Error(); err != nil {
		return nil, err
	}
	if err := r.zip.Close(); err != nil {
		return nil, err
	}
	if r.rows == 0 || r.rows != h.Rows {
		return nil, nil
	}
	return r.buf.Bytes(), nil
}

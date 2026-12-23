// SPDX-License-Identifier: AGPL-3.0-only

// Package gzipbody compresses buffered sink request bodies.
package gzipbody

import (
	"bytes"
	"compress/gzip"
)

// Encode compresses body with gzip at BestSpeed to limit CPU use during continuous pushes.
func Encode(body []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(body); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

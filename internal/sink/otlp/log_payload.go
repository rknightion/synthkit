// SPDX-License-Identifier: AGPL-3.0-only

package otlp

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"

	"github.com/rknightion/synthkit/internal/operationalerr"
	"github.com/rknightion/synthkit/internal/pushhook"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

const (
	maxLogPayloadBytes   = 32_000_000
	maxLogPayloadRecords = 3_000
)

var errLogGzipLimit = errors.New("gzip payload exceeds limit")

type logBlock struct {
	*logspb.ResourceLogs
	blueprint string
}

func (b logBlock) withRecords(records []*logspb.LogRecord) logBlock {
	return logBlock{&logspb.ResourceLogs{
		Resource:  b.Resource,
		ScopeLogs: []*logspb.ScopeLogs{{Scope: b.ScopeLogs[0].Scope, LogRecords: records}},
	}, b.blueprint}
}

// The request, ResourceLogs and ScopeLogs here use only one-byte LEN tags.
func logFieldSize(n int) int { return 1 + protowire.SizeBytes(n) }

type logPayload struct {
	blocks    []logBlock
	gzip      []byte
	items     int
	blueprint string
}

type logGzipBuffer struct {
	bytes.Buffer
	limit int
}

func (b *logGzipBuffer) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.Len() {
		return 0, errLogGzipLimit
	}
	return b.Buffer.Write(p)
}

type logPayloadPlan struct {
	parts       []logPayload
	limit, kept int
	raw         []byte
	wire        logGzipBuffer
	compressor  *gzip.Writer
}

func (s *LogsSink) writePayloads(ctx context.Context, resources []LogResource) (err error) {
	var failedSubmission bool
	defer func() {
		if err != nil && !failedSubmission && s.Observe != nil {
			s.Observe(ctx, pushhook.Event{Sink: s.eg.sinkName, IncompleteWrite: true, ErrorCode: operationalerr.CodeOf(err)})
		}
	}()
	limit := s.maxPayloadBytes
	p := logPayloadPlan{limit: limit, wire: logGzipBuffer{limit: limit}}
	var blocks []logBlock
	var size, records int
	stage := func() error {
		if err := p.stage(ctx, blocks); err != nil {
			return err
		}
		blocks, size, records = nil, 0, 0
		return nil
	}
	// Size each record once while packing. Each iteration changes only the record
	// fields' length and the enclosing LEN prefixes; no growing proto is remarshalled.
	for _, resource := range resources {
		if err := ctx.Err(); err != nil {
			return err
		}
		blueprint, _ := resource.Attrs["blueprint"].(string)
		b := logBlock{logResourceProto(resource), blueprint}
		resourceSize := logFieldSize(proto.Size(b.Resource))
		scopeSize := proto.Size(b.ScopeLogs[0])
		blockSize := func(recordFields int) int {
			return logFieldSize(resourceSize + logFieldSize(scopeSize+recordFields))
		}
		if blockSize(0) > limit {
			return fmt.Errorf("otlp logs: resource and scope exceed %d-byte decoded limit", limit)
		}
		if len(resource.Records) == 0 && blockSize(0) > limit-size {
			if err := stage(); err != nil {
				return err
			}
		}
		recordFields := 0
		for _, rec := range resource.Records {
			if err := ctx.Err(); err != nil {
				return err
			}
			wire := convertLogRecord(rec)
			n := logFieldSize(proto.Size(wire))
			if blockSize(n) > limit {
				return fmt.Errorf("otlp logs: single record with resource and scope exceeds %d-byte decoded limit", limit)
			}
			if records == maxLogPayloadRecords || blockSize(recordFields+n) > limit-size {
				if recordFields != 0 {
					blocks = append(blocks, b)
					b = b.withRecords(nil)
				}
				if err := stage(); err != nil {
					return err
				}
				recordFields = 0
			}
			b.ScopeLogs[0].LogRecords = append(b.ScopeLogs[0].LogRecords, wire)
			recordFields += n
			records++
		}
		blocks = append(blocks, b)
		size += blockSize(recordFields)
	}
	if err := stage(); err != nil {
		return err
	}

	// No POST until all groups, including the tail, have passed local admission.
	// The caller's original context and the existing gate still govern every attempt.
	for i, part := range p.parts {
		if err := ctx.Err(); err != nil {
			return err
		}
		wire := part.gzip
		if wire == nil {
			var err error
			wire, err = p.encode(part.blocks)
			if err != nil {
				return err
			}
			// Transfer the buffer: net/http may finish with a request body
			// asynchronously even after returning a response.
			p.wire.Buffer = bytes.Buffer{}
		}
		if submitted, err := s.eg.postGzip(ctx, wire, part.items, part.blueprint, s.Observe, true); err != nil {
			failedSubmission = submitted
			return err
		}
		p.parts[i] = logPayload{}
	}
	return nil
}

func (p *logPayloadPlan) stage(ctx context.Context, blocks []logBlock) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	wire, err := p.encode(blocks)
	if errors.Is(err, errLogGzipLimit) {
		// Gzip can expand protobuf. Bisect only the failing candidate; preserve
		// each complete block, or cut its contiguous records if it is alone.
		left, right := blocks[:len(blocks)/2], blocks[len(blocks)/2:]
		if len(blocks) == 1 {
			b := blocks[0]
			records := b.ScopeLogs[0].LogRecords
			if len(records) == 0 {
				return fmt.Errorf("otlp logs: resource and scope exceed %d-byte gzip limit", p.limit)
			}
			if len(records) == 1 {
				return fmt.Errorf("otlp logs: single record with resource and scope exceeds %d-byte gzip limit", p.limit)
			}
			i := len(records) / 2
			left, right = []logBlock{b.withRecords(records[:i])}, []logBlock{b.withRecords(records[i:])}
		}
		if err := p.stage(ctx, left); err != nil {
			return err
		}
		return p.stage(ctx, right)
	}
	if err != nil {
		return err
	}
	part := logPayload{blueprint: blocks[0].blueprint}
	for _, block := range blocks {
		part.items += len(block.ScopeLogs[0].LogRecords)
	}
	// Keep at most one payload limit's worth of compressed bytes across the
	// preflight. Beyond that, retain immutable pieces and re-encode them as sent.
	if len(wire) <= p.limit-p.kept {
		part.gzip = bytes.Clone(wire)
		p.kept += len(wire)
	} else {
		// Copy the slice so a small retained part does not keep sibling blocks alive.
		part.blocks = append([]logBlock(nil), blocks...)
	}
	p.parts = append(p.parts, part)
	return nil
}

func (p *logPayloadPlan) encode(blocks []logBlock) ([]byte, error) {
	// ExportLogsServiceRequest field 1 is repeated ResourceLogs. Size before
	// allocating scratch and never materialise the unsplit oversized envelope.
	size := 0
	for _, b := range blocks {
		size += logFieldSize(proto.Size(b.ResourceLogs))
	}
	if size > p.limit {
		return nil, fmt.Errorf("otlp logs: request exceeds %d-byte decoded limit", p.limit)
	}
	p.raw = p.raw[:0]
	if cap(p.raw) < size {
		p.raw = make([]byte, 0, size)
	}
	marshal := proto.MarshalOptions{UseCachedSize: true}
	for _, b := range blocks {
		p.raw = protowire.AppendTag(p.raw, 1, protowire.BytesType)
		p.raw = protowire.AppendVarint(p.raw, uint64(marshal.Size(b.ResourceLogs)))
		var err error
		p.raw, err = marshal.MarshalAppend(p.raw, b.ResourceLogs)
		if err != nil {
			return nil, fmt.Errorf("otlp logs: marshal ResourceLogs: %w", err)
		}
	}
	if len(p.raw) != size {
		return nil, errors.New("otlp logs: unexpected decoded payload size")
	}
	p.wire.Reset()
	if p.compressor == nil {
		var err error
		p.compressor, err = gzip.NewWriterLevel(&p.wire, gzip.BestSpeed)
		if err != nil {
			return nil, err
		}
	} else {
		p.compressor.Reset(&p.wire)
	}
	if _, err := p.compressor.Write(p.raw); err != nil {
		return nil, err
	}
	if err := p.compressor.Close(); err != nil {
		return nil, err
	}
	return p.wire.Bytes(), nil
}

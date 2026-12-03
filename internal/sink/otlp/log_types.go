// SPDX-License-Identifier: AGPL-3.0-only

// log_types.go is part of the frozen OTLP seam (single owner: the wiring pass), mirroring
// types.go for traces and metric_types.go for metrics. The logs sink implementation lives
// in logs.go.
//
// Native OTLP logs carry resource and record attributes, not Loki stream labels.
// The destination decides which resource attributes to promote to stream labels.
package otlp

import "time"

// Severity mirrors the OTLP SeverityNumber enum. The values are the OTLP wire numbers, not
// an ordinal: the spec assigns each level a 4-wide band (TRACE 1-4, DEBUG 5-8, INFO 9-12,
// WARN 13-16, ERROR 17-20, FATAL 21-24) and the band base is what a collector emits.
type Severity int32

const (
	SeverityUnspecified Severity = 0
	SeverityTrace       Severity = 1
	SeverityDebug       Severity = 5
	SeverityInfo        Severity = 9
	SeverityWarn        Severity = 13
	SeverityError       Severity = 17
	SeverityFatal       Severity = 21
)

// Text is the conventional SeverityText for a level, used when a LogRecord leaves
// SeverityText empty. An unrecognised value yields "" so the encoder omits the field
// rather than inventing a level name.
func (s Severity) Text() string {
	switch s {
	case SeverityTrace:
		return "TRACE"
	case SeverityDebug:
		return "DEBUG"
	case SeverityInfo:
		return "INFO"
	case SeverityWarn:
		return "WARN"
	case SeverityError:
		return "ERROR"
	case SeverityFatal:
		return "FATAL"
	default:
		return ""
	}
}

// LogRecord is one OTLP log record. EventName is the native OTLP event name (field
// 12); empty leaves it absent. Attrs are record attributes, distinct from the
// resource attributes on LogResource. ObservedTime zero means the encoder uses Time.
// TraceID/SpanID are optional hex strings from the request ledger (32 / 16 chars);
// empty means the record carries no trace correlation, which is the normal case for
// pod logs scraped off a container's stdout.
type LogRecord struct {
	Time         time.Time
	ObservedTime time.Time
	Severity     Severity
	SeverityText string // "" ⇒ derived from Severity via Text()
	Body         string
	// BodyMap preserves structured receiver bodies. Non-nil takes precedence over Body.
	BodyMap   map[string]any
	Attrs     map[string]any
	TraceID   string
	SpanID    string
	EventName string `json:",omitempty"`
}

// LogResource carries records that share the same resource attributes and scope.
// Emitters supply these groups, and each group becomes one ResourceLogs in the
// ExportLogsServiceRequest. An unnamed scope stays absent on the wire.
type LogResource struct {
	// CollectorProfile is internal inventory provenance; encoders never put it on the wire.
	CollectorProfile string `json:"-"`
	Attrs            map[string]any
	Scope            Scope
	Records          []LogRecord
}

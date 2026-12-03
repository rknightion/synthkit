// SPDX-License-Identifier: AGPL-3.0-only

package core

import (
	"context"
	"time"

	"github.com/rknightion/synthkit/internal/sink/otlp"
)

// NativeLogSchedule declares one guaranteed nonempty native log operation for
// this construct binding. NotBefore reads the producer's actual poll gate, on
// its goroutine only. Zero means the first eligible tick. Key never goes on wire.
type NativeLogSchedule struct {
	Key       string
	Period    time.Duration
	NotBefore func() time.Time
}

// IsZero reports whether this binding made no native log schedule declaration.
func (s NativeLogSchedule) IsZero() bool {
	return s.Key == "" && s.Period == 0 && s.NotBefore == nil
}

// NativeLogScheduler is optional. A zero schedule leaves legacy readiness intact.
type NativeLogScheduler interface {
	NativeLogSchedule() NativeLogSchedule
}

// ScheduledOTLPLogWriter optionally marks a whole native log write with the
// local schedule key. A mark is not a receipt or a claim about every collector.
type ScheduledOTLPLogWriter interface {
	WriteScheduled(context.Context, []otlp.LogResource, string) error
}

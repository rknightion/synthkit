// SPDX-License-Identifier: AGPL-3.0-only

package common

import (
	"context"
	"errors"
)

// Prepare is an optional per-tenant callback run once before the tick's family
// projectors. Only the composition root chooses whether to install one.
type Prepare func(context.Context, *Tick) error

// Prepared couples a single typed batch producer to independent family
// projectors. It belongs to one tenant and is only called by its serial tick.
type Prepared[T any] struct {
	build func(context.Context, *Tick) (T, error)
	tick  *Tick
	batch T
}

// NewPrepared creates a per-tenant bridge without invoking the producer.
func NewPrepared[T any](build func(context.Context, *Tick) (T, error)) *Prepared[T] {
	return &Prepared[T]{build: build}
}

// Prepare constructs one batch for this tick. A failed producer can't expose
// its partial batch or the previous tick's facts.
func (p *Prepared[T]) Prepare(ctx context.Context, tick *Tick) error {
	p.tick = nil
	var empty T
	p.batch = empty
	batch, err := p.build(ctx, tick)
	if err != nil {
		return err
	}
	p.tick, p.batch = tick, batch
	return nil
}

// Project binds a projector to the same batch as all other bound projectors.
// Projectors must treat the batch as read-only.
func (p *Prepared[T]) Project(project func(context.Context, *Tick, T) error) func(context.Context, *Tick) error {
	return func(ctx context.Context, tick *Tick) error {
		if p.tick == nil || p.tick != tick {
			return errors.New("graph2otel: projector called without the current prepared batch")
		}
		return project(ctx, tick, p.batch)
	}
}

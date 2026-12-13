// Package aggregation implements Veyra's pipeline-based aggregation
// engine, per docs/INDEXING_AND_AGGREGATION.md §9. Every stage is a Go
// type satisfying the small Stage interface below (Open wraps one
// query.DocumentSource with another), so adding a future stage means
// adding one new type, not modifying a monolithic executor — exactly
// the extensibility goal that document describes.
//
// Reusing query.DocumentSource as the inter-stage interface (rather
// than inventing a parallel "aggregation iterator" type) is the
// concrete form of "integrate aggregation with the query engine" this
// milestone's brief calls for: $match stages reuse query.Parse and
// query.Evaluate verbatim (the same filter grammar Find uses), and a
// pipeline's initial source can be an index scan exactly the way
// engine/collection already wires up Find — see
// engine/collection/aggregate.go.
package aggregation

import (
	"context"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
)

// Stage transforms one DocumentSource into another.
type Stage interface {
	Open(ctx context.Context, input query.DocumentSource) (query.DocumentSource, error)
}

// Pipeline is an ordered sequence of stages.
type Pipeline []Stage

// Execute runs pipeline over source, returning the final
// DocumentSource to pull results from.
func Execute(ctx context.Context, source query.DocumentSource, pipeline Pipeline, opts Options) (query.DocumentSource, error) {
	opts = opts.withDefaults()
	current := source
	for _, stage := range pipeline {
		next, err := stage.Open(ctx, current)
		if err != nil {
			return nil, err
		}
		current = next
	}
	return current, nil
}

// Options configures pipeline execution.
type Options struct {
	// MemoryBudget bounds how many bytes a buffering stage ($group,
	// $sort) will hold before failing with ErrMemoryLimitExceeded —
	// the same documented trade-off as the query engine's SortOp
	// (return a clear error instead of spilling to disk; spilling is
	// future work, docs/INDEXING_AND_AGGREGATION.md §9.5).
	MemoryBudget int64
}

const DefaultMemoryBudget = 64 * 1024 * 1024

func (o Options) withDefaults() Options {
	if o.MemoryBudget <= 0 {
		o.MemoryBudget = DefaultMemoryBudget
	}
	return o
}

// Collect drains source into a slice, closing it afterward.
func Collect(ctx context.Context, source query.DocumentSource) ([]document.Document, error) {
	defer source.Close()
	var out []document.Document
	for {
		d, ok, err := source.Next(ctx)
		if err != nil {
			return out, err
		}
		if !ok {
			return out, nil
		}
		out = append(out, d)
	}
}

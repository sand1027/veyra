package aggregation

import (
	"context"
	"fmt"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
)

// CountStage implements $count: consumes its entire input and
// produces exactly one output document {OutputField: <count>}.
// Per docs/INDEXING_AND_AGGREGATION.md §9.2, $count is pipeline-level
// sugar for $group + a count accumulator, but implemented directly
// here since it is simpler and does not need $group's full
// per-key-grouping machinery.
//
// The output document's "_id" is a freshly generated synthetic ID
// (document.NewID), since a count result has no natural document
// identity — consistent with $group's output documents needing *some*
// "_id" to satisfy engine/document's Document invariant.
type CountStage struct {
	OutputField string
}

// NewCountStage builds a CountStage from a $count spec, which must be
// the output field name as a plain string.
func NewCountStage(spec interface{}) (*CountStage, error) {
	field, ok := spec.(string)
	if !ok || field == "" {
		return nil, fmt.Errorf("%w: $count requires a non-empty output field name, got %v", ErrInvalidStage, spec)
	}
	return &CountStage{OutputField: field}, nil
}

func (s *CountStage) Open(ctx context.Context, input query.DocumentSource) (query.DocumentSource, error) {
	var count int64
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		_, ok, err := input.Next(ctx)
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		count++
	}

	obj, err := document.NewObject(
		document.Field{Key: "_id", Value: document.String(document.NewID().String())},
		document.Field{Key: s.OutputField, Value: document.Int64(count)},
	)
	if err != nil {
		return nil, err
	}
	d, err := document.FromObject(obj)
	if err != nil {
		return nil, err
	}
	return query.NewSliceSource([]document.Document{d}), nil
}

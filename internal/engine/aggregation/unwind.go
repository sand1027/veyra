package aggregation

import (
	"context"
	"fmt"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
)

// UnwindStage implements $unwind: expands an array field into one
// output document per element, copying every other field unchanged.
// A document whose field is missing, null, or not an array produces
// no output document — a documented convention choice (Mongo's
// default `$unwind` behavior without `preserveNullAndEmptyArrays`),
// not an error.
//
// Scope limitation: Field must be a top-level field name, not a
// dotted path — document.Object.With (used to substitute each
// element back into the document) only supports top-level field
// replacement, the same constraint already documented for
// engine/collection's Update type in Milestone 4.
type UnwindStage struct {
	Field string
}

// NewUnwindStage builds an UnwindStage from a $unwind spec, which must
// be a field reference string ("$tags").
func NewUnwindStage(spec interface{}) (*UnwindStage, error) {
	field, ok := fieldRefPath(spec)
	if !ok {
		return nil, fmt.Errorf("%w: $unwind requires a \"$field\" reference, got %v", ErrInvalidStage, spec)
	}
	return &UnwindStage{Field: field}, nil
}

func (s *UnwindStage) Open(ctx context.Context, input query.DocumentSource) (query.DocumentSource, error) {
	return &unwindSource{input: input, field: s.Field}, nil
}

type unwindSource struct {
	input   query.DocumentSource
	field   string
	pending []document.Document
	idx     int
}

func (s *unwindSource) Next(ctx context.Context) (document.Document, bool, error) {
	for {
		if s.idx < len(s.pending) {
			d := s.pending[s.idx]
			s.idx++
			return d, true, nil
		}

		if err := ctx.Err(); err != nil {
			return document.Document{}, false, err
		}
		d, ok, err := s.input.Next(ctx)
		if err != nil || !ok {
			return document.Document{}, ok, err
		}

		v, found := d.Get(s.field)
		if !found {
			continue
		}
		arr, isArray := v.AsArray()
		if !isArray {
			continue
		}

		s.pending = s.pending[:0]
		s.idx = 0
		for _, elem := range arr {
			obj, err := d.Object().With(s.field, elem)
			if err != nil {
				return document.Document{}, false, err
			}
			newDoc, err := document.FromObject(obj)
			if err != nil {
				return document.Document{}, false, err
			}
			s.pending = append(s.pending, newDoc)
		}
		if len(s.pending) == 0 {
			continue // an empty array unwinds to zero documents
		}
	}
}

func (s *unwindSource) Close() error { return s.input.Close() }

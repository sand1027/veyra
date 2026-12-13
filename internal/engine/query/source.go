// Package query implements Veyra's query processing pipeline: a
// structured filter grammar, parser, logical plan, planner, physical
// operators, executor, and EXPLAIN — see
// docs/QUERY_ENGINE_DESIGN.md. It operates over any DocumentSource,
// not directly over engine/storage or engine/collection, so the same
// engine can run against a plain collection scan today and an index
// scan once Milestone 6 adds one, without this package needing to
// know how either is implemented.
package query

import (
	"context"

	"veyra/internal/engine/document"
)

// DocumentSource yields documents one at a time in some defined order
// (a collection scan's order is "by _id ascending", matching
// engine/storage's key order — see engine/collection's scan source
// implementation). Next returns (doc, true, nil) for each document,
// then (zero, false, nil) once exhausted, or (zero, false, err) on
// failure.
type DocumentSource interface {
	Next(ctx context.Context) (document.Document, bool, error)
	// Close releases any resources (e.g. an open SSTable iterator).
	// Safe to call multiple times.
	Close() error
}

// SliceSource is a DocumentSource backed by an in-memory slice, used
// by tests and by any caller that already has documents materialized.
type SliceSource struct {
	docs []document.Document
	pos  int
}

// NewSliceSource wraps docs as a DocumentSource.
func NewSliceSource(docs []document.Document) *SliceSource {
	return &SliceSource{docs: docs}
}

func (s *SliceSource) Next(ctx context.Context) (document.Document, bool, error) {
	if err := ctx.Err(); err != nil {
		return document.Document{}, false, err
	}
	if s.pos >= len(s.docs) {
		return document.Document{}, false, nil
	}
	d := s.docs[s.pos]
	s.pos++
	return d, true, nil
}

func (s *SliceSource) Close() error { return nil }

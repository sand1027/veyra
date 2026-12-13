package query

import (
	"context"
	"fmt"
	"sort"

	"veyra/internal/engine/document"
)

// Operator is one node in a physical execution plan — a pull-based
// (Volcano-style) iterator, per docs/QUERY_ENGINE_DESIGN.md §7. Every
// operator checks ctx for cancellation on each Next call (§12).
type Operator interface {
	Next(ctx context.Context) (document.Document, bool, error)
	Close() error
}

// DefaultSortMemoryBudget bounds how many bytes SortOp will buffer
// before returning ErrMemoryLimitExceeded, per
// docs/QUERY_ENGINE_DESIGN.md §13. 64 MiB is a reasonable default for
// an in-process query; callers needing a different budget set it via
// ExecuteOptions.
const DefaultSortMemoryBudget = 64 * 1024 * 1024

// scanOp wraps a DocumentSource, optionally skipping documents with
// _id <= resumeAfterID (cursor-based pagination, see Query's doc
// comment), and counts documents examined for execution statistics.
type scanOp struct {
	src           DocumentSource
	resumeAfterID string
	passedResume  bool
	examined      *int
}

func (s *scanOp) Next(ctx context.Context) (document.Document, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return document.Document{}, false, err
		}
		d, ok, err := s.src.Next(ctx)
		if err != nil || !ok {
			return document.Document{}, ok, err
		}
		*s.examined++
		if !s.passedResume && s.resumeAfterID != "" {
			if d.ID() <= s.resumeAfterID {
				continue
			}
			s.passedResume = true
		}
		return d, true, nil
	}
}

func (s *scanOp) Close() error { return s.src.Close() }

// filterOp passes through only documents matching expr.
type filterOp struct {
	input Operator
	expr  Expr
}

func (f *filterOp) Next(ctx context.Context) (document.Document, bool, error) {
	for {
		if err := ctx.Err(); err != nil {
			return document.Document{}, false, err
		}
		d, ok, err := f.input.Next(ctx)
		if err != nil || !ok {
			return document.Document{}, ok, err
		}
		matched, err := Evaluate(d, f.expr)
		if err != nil {
			return document.Document{}, false, err
		}
		if matched {
			return d, true, nil
		}
	}
}

func (f *filterOp) Close() error { return f.input.Close() }

// sortOp buffers all input, sorts it, then serves from the buffer —
// there is no sort-pushdown yet (that needs an index, Milestone 6), so
// this is always a full in-memory sort, bounded by memBudget.
type sortOp struct {
	input     Operator
	keys      []SortKey
	memBudget int64

	buffered []document.Document
	pos      int
	started  bool
}

func (s *sortOp) Next(ctx context.Context) (document.Document, bool, error) {
	if !s.started {
		if err := s.fill(ctx); err != nil {
			return document.Document{}, false, err
		}
		s.started = true
	}
	if s.pos >= len(s.buffered) {
		return document.Document{}, false, nil
	}
	d := s.buffered[s.pos]
	s.pos++
	return d, true, nil
}

func (s *sortOp) fill(ctx context.Context) error {
	var usedBytes int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		d, ok, err := s.input.Next(ctx)
		if err != nil {
			return err
		}
		if !ok {
			break
		}
		encoded, encErr := document.MarshalDocument(d)
		if encErr == nil {
			usedBytes += int64(len(encoded))
		}
		if usedBytes > s.memBudget {
			return ErrMemoryLimitExceeded
		}
		s.buffered = append(s.buffered, d)
	}

	var sortErr error
	sort.SliceStable(s.buffered, func(i, j int) bool {
		less, err := lessByKeys(s.buffered[i], s.buffered[j], s.keys)
		if err != nil {
			sortErr = err
		}
		return less
	})
	return sortErr
}

func lessByKeys(a, b document.Document, keys []SortKey) (bool, error) {
	for _, k := range keys {
		av, aok := a.Get(k.Field)
		bv, bok := b.Get(k.Field)
		if !aok || !bok {
			// Missing-field documents sort first (ascending) /
			// last (descending) by convention — stable, documented
			// behavior rather than undefined.
			if aok != bok {
				if k.Descending {
					return bok, nil
				}
				return !aok, nil
			}
			continue
		}
		cmp, comparable := compareOrdered(av, bv)
		if !comparable {
			continue // incomparable types: treat as equal for this key, fall through to the next
		}
		if cmp == 0 {
			continue
		}
		if k.Descending {
			return cmp > 0, nil
		}
		return cmp < 0, nil
	}
	return false, nil
}

func (s *sortOp) Close() error { return s.input.Close() }

// skipOp discards the first n documents.
type skipOp struct {
	input Operator
	n     int
	count int
}

func (s *skipOp) Next(ctx context.Context) (document.Document, bool, error) {
	for s.count < s.n {
		if err := ctx.Err(); err != nil {
			return document.Document{}, false, err
		}
		_, ok, err := s.input.Next(ctx)
		if err != nil || !ok {
			return document.Document{}, ok, err
		}
		s.count++
	}
	return s.input.Next(ctx)
}

func (s *skipOp) Close() error { return s.input.Close() }

// limitOp stops after n documents.
type limitOp struct {
	input Operator
	n     int
	count int
}

func (l *limitOp) Next(ctx context.Context) (document.Document, bool, error) {
	if l.count >= l.n {
		return document.Document{}, false, nil
	}
	if err := ctx.Err(); err != nil {
		return document.Document{}, false, err
	}
	d, ok, err := l.input.Next(ctx)
	if err != nil || !ok {
		return document.Document{}, ok, err
	}
	l.count++
	return d, true, nil
}

func (l *limitOp) Close() error { return l.input.Close() }

// projectOp reshapes each document per proj, applied last (after
// filter/sort/skip/limit) so earlier stages always see full documents
// — projecting out a sort or filter field before those stages run
// would silently break them.
type projectOp struct {
	input Operator
	proj  *Projection
}

func (p *projectOp) Next(ctx context.Context) (document.Document, bool, error) {
	d, ok, err := p.input.Next(ctx)
	if err != nil || !ok {
		return document.Document{}, ok, err
	}
	if p.proj == nil {
		return d, true, nil
	}
	projected, err := applyProjection(d, *p.proj)
	if err != nil {
		return document.Document{}, false, fmt.Errorf("query: applying projection: %w", err)
	}
	return projected, true, nil
}

func (p *projectOp) Close() error { return p.input.Close() }

func applyProjection(d document.Document, proj Projection) (document.Document, error) {
	obj := d.Object()
	if proj.Include {
		fields := []document.Field{{Key: "_id", Value: document.String(d.ID())}}
		for _, f := range proj.Fields {
			if f == "_id" {
				continue
			}
			if v, ok := obj.Get(f); ok {
				fields = append(fields, document.Field{Key: f, Value: v})
			}
		}
		newObj, err := document.NewObject(fields...)
		if err != nil {
			return document.Document{}, err
		}
		return document.FromObject(newObj)
	}

	result := obj
	for _, f := range proj.Fields {
		if f == "_id" {
			continue // _id is always kept, even under an exclusion projection
		}
		result = result.Without(f)
	}
	return document.FromObject(result)
}

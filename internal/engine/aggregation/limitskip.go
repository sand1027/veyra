package aggregation

import (
	"context"

	"veyra/internal/engine/document"
	"veyra/internal/engine/query"
)

// SkipStage implements $skip.
type SkipStage struct{ N int }

func (s *SkipStage) Open(ctx context.Context, input query.DocumentSource) (query.DocumentSource, error) {
	if s.N < 0 {
		return nil, ErrNegativeArgument
	}
	return &skipSource{input: input, n: s.N}, nil
}

type skipSource struct {
	input query.DocumentSource
	n     int
	count int
}

func (s *skipSource) Next(ctx context.Context) (document.Document, bool, error) {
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

func (s *skipSource) Close() error { return s.input.Close() }

// LimitStage implements $limit.
type LimitStage struct{ N int }

func (s *LimitStage) Open(ctx context.Context, input query.DocumentSource) (query.DocumentSource, error) {
	if s.N < 0 {
		return nil, ErrNegativeArgument
	}
	return &limitSource{input: input, n: s.N}, nil
}

type limitSource struct {
	input query.DocumentSource
	n     int
	count int
}

func (s *limitSource) Next(ctx context.Context) (document.Document, bool, error) {
	if s.count >= s.n {
		return document.Document{}, false, nil
	}
	if err := ctx.Err(); err != nil {
		return document.Document{}, false, err
	}
	d, ok, err := s.input.Next(ctx)
	if err != nil || !ok {
		return document.Document{}, ok, err
	}
	s.count++
	return d, true, nil
}

func (s *limitSource) Close() error { return s.input.Close() }
